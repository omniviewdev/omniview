package fieldspool

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"
)

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestRestartHonorsHintAndDeliversStoredGzip(t *testing.T) {
	dir := t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		raw := []byte{10, 2, 10, 0}
		q, err := New(dir, func(context.Context, string, []byte) (time.Duration, error) {
			return 2 * time.Hour, errors.New("retry")
		})
		check(t, err)
		check(t, q.Enqueue("metrics", raw))
		synctest.Wait()
		check(t, q.Close(false))
		entries, err := os.ReadDir(dir)
		check(t, err)
		if len(entries) != 1 {
			t.Fatalf("unexpected spool files: %v", entries)
		}
		stored, err := os.ReadFile(filepath.Join(dir, entries[0].Name()))
		check(t, err)
		zr, err := gzip.NewReader(bytes.NewReader(stored))
		check(t, err)
		got, err := io.ReadAll(zr)
		check(t, err)
		check(t, zr.Close())
		if !bytes.Equal(got, raw) {
			t.Fatalf("payload changed: %x", got)
		}
		q, err = New(dir, func(_ context.Context, signal string, body []byte) (time.Duration, error) {
			if signal != "metrics" || !bytes.Equal(body, stored) {
				t.Errorf("unexpected delivery: %s %x", signal, body)
			}
			return 0, nil
		})
		check(t, err)
		defer func() { check(t, q.Close(false)) }()
		time.Sleep(2*time.Hour - time.Second)
		synctest.Wait()
		if s := q.Stats(); s.Pending != 1 || s.Sent != 0 {
			t.Fatalf("ignored server delay: %+v", s)
		}
		time.Sleep(time.Second)
		synctest.Wait()
		if s := q.Stats(); s.Pending != 0 || s.Bytes != 0 || s.Sent != 1 {
			t.Fatalf("missing acknowledgement: %+v", s)
		}
	})
}

func TestPoisonDoesNotBlockReadyBatches(t *testing.T) {
	dir := t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		q, err := New(dir, func(_ context.Context, signal string, _ []byte) (time.Duration, error) {
			switch signal {
			case "logs":
				return -1, errors.New("rejected")
			case "metrics":
				return 0, nil
			default:
				return 0, errors.New("offline")
			}
		})
		check(t, err)
		defer func() { check(t, q.Close(false)) }()
		for _, signal := range []string{"traces", "logs", "metrics"} {
			check(t, q.Enqueue(signal, []byte{10, 0}))
		}
		synctest.Wait()
		if s := q.Stats(); s.Pending != 1 || s.Dropped != 1 || s.Sent != 1 || s.Retried != 1 {
			t.Fatalf("unexpected first pass: %+v", s)
		}
		for i, delay := range []int{30, 60, 120, 240, 480, 960, 1920, 3600, 3600} {
			time.Sleep(time.Duration(delay) * time.Second)
			synctest.Wait()
			if s := q.Stats(); s.Failed != uint64(i+3) {
				t.Fatalf("after delay %ds: %+v", delay, s)
			}
		}
		if s := q.Stats(); s.Pending != 0 || s.Dropped != 2 || s.Retried != 9 {
			t.Fatalf("poison not discarded: %+v", s)
		}
	})
}

func TestCloseCancelsAndPurges(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "spool")
	started := make(chan struct{})
	q, err := New(dir, func(ctx context.Context, _ string, _ []byte) (time.Duration, error) {
		close(started)
		<-ctx.Done()
		return 0, ctx.Err()
	})
	check(t, err)
	check(t, q.Enqueue("logs", []byte{10, 0}))
	<-started
	check(t, q.Enqueue("traces", []byte{10, 0}))
	check(t, q.Close(true))
	if !errors.Is(q.Enqueue("metrics", nil), os.ErrClosed) {
		t.Fatal("accepted batch after close")
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("spool not purged: %v", err)
	}
	check(t, Purge(dir))
}

func TestExpiresWhileWaitingForRetry(t *testing.T) {
	dir := t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		q, err := New(dir, func(context.Context, string, []byte) (time.Duration, error) {
			return 8 * 24 * time.Hour, errors.New("unavailable")
		})
		check(t, err)
		defer func() { check(t, q.Close(false)) }()
		check(t, q.Enqueue("logs", []byte{10, 0}))
		time.Sleep(7 * 24 * time.Hour)
		synctest.Wait()
		if s := q.Stats(); s.Pending != 0 || s.Evicted != 1 || s.Failed != 1 {
			t.Fatalf("expired batch not evicted: %+v", s)
		}
	})
}

func TestCapacityDropsOldestFirst(t *testing.T) {
	for _, tc := range []struct {
		name  string
		count int
		size  int64
	}{
		{"files", 2001, 1},
		{"bytes", 3, 25 << 20},
	} {
		t.Run(tc.name, func(t *testing.T) {
			q := &Queue{dir: t.TempDir()}
			start := time.Now().Add(-time.Hour).UnixNano()
			for i := range tc.count {
				q.records = append(q.records, &record{created: start + int64(i), signal: "logs", size: tc.size})
				q.stats.Bytes += tc.size
			}
			oldest := filepath.Join(q.dir, q.records[0].name())
			check(t, os.WriteFile(oldest, []byte{1}, 0o600))
			check(t, q.trim(0, 0))
			if _, err := os.Stat(oldest); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("oldest not removed: %v", err)
			}
			if s := q.Stats(); s.Pending != tc.count-1 || s.Evicted != 1 || s.Bytes != int64(tc.count-1)*tc.size {
				t.Fatalf("wrong retention: %+v", s)
			}
		})
	}
}
