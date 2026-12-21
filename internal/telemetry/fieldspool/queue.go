// Package fieldspool delivers scrubbed OTLP batches from a private, single-owner
// directory. Only gzip payloads and scheduling metadata survive a restart.
package fieldspool

import (
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	maxBytes    = 50 << 20
	maxFiles    = 2000
	maxAge      = 7 * 24 * time.Hour
	maxAttempts = 10
	baseDelay   = 30 * time.Second
)

// Stats reports live occupancy and batch counts since New. Dropped includes
// evictions. Failed counts unsuccessful send attempts, not cancellations.
type Stats struct {
	Pending  int
	Bytes    int64
	Enqueued uint64
	Sent     uint64
	Retried  uint64
	Dropped  uint64
	Evicted  uint64
	Failed   uint64
}

type record struct {
	created  int64
	signal   string
	attempts int
	ready    int64
	size     int64
	finished bool
}

// Renaming a segment commits retry state without rewriting its payload or
// needing a second file. ReadDir orders the fixed-width timestamps oldest first.
func (r *record) name() string {
	return fmt.Sprintf("%019d.%s.%d.%d.gz", r.created, r.signal, r.attempts, r.ready)
}

func valid(signal string) bool {
	return signal == "traces" || signal == "metrics" || signal == "logs"
}

func parse(name string) *record {
	parts := strings.Split(name, ".")
	if len(parts) != 5 || !valid(parts[1]) {
		return nil
	}
	r := new(record)
	r.signal = parts[1]
	if _, err := fmt.Sscanf(name, "%d."+r.signal+".%d.%d.gz", &r.created, &r.attempts, &r.ready); err != nil ||
		r.created <= 0 || r.attempts < 0 || r.attempts >= maxAttempts || r.ready < 0 || r.name() != name {
		return nil
	}
	return r
}

type Queue struct {
	dir    string
	send   func(context.Context, string, []byte) (time.Duration, error)
	ctx    context.Context
	cancel context.CancelFunc
	wake   chan struct{}
	done   chan struct{}
	drain  chan chan struct{}

	mu      sync.Mutex
	records []*record
	stats   Stats
	writer  *gzip.Writer
}

// New starts delivery, including batches left by a prior run. send must honor
// cancellation. On failure return a negative delay to discard, zero for local
// backoff or a positive minimum retry delay. Never persist the sender's error.
func New(dir string, send func(context.Context, string, []byte) (time.Duration, error)) (*Queue, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	entries, readErr := os.ReadDir(dir)
	if readErr != nil {
		return nil, readErr
	}
	q := new(Queue)
	q.dir, q.send = dir, send
	q.wake, q.done, q.drain = make(chan struct{}, 1), make(chan struct{}), make(chan chan struct{})
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasPrefix(name, ".tmp-") && !strings.HasSuffix(name, ".gz") {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			return nil, err
		}
		r := parse(name)
		if r == nil || !info.Mode().IsRegular() || info.Size() == 0 || info.Size() > maxBytes {
			if removeErr := os.Remove(filepath.Join(dir, name)); removeErr != nil {
				return nil, removeErr
			}
			q.stats.Dropped++
			continue
		}
		r.size = info.Size()
		q.records = append(q.records, r)
		q.stats.Bytes += r.size
	}
	if err := q.trim(0, 0); err != nil {
		return nil, err
	}
	q.ctx, q.cancel = context.WithCancel(context.Background())
	go q.run()
	return q, nil
}

func (q *Queue) Stats() Stats {
	q.mu.Lock()
	defer q.mu.Unlock()
	s := q.stats
	s.Pending = len(q.records)
	return s
}

// Enqueue atomically publishes a gzip segment before returning. The single
// writer reuses its compression buffers and never retains the caller's bytes.
func (q *Queue) Enqueue(signal string, raw []byte) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.ctx.Err() != nil {
		return os.ErrClosed
	}
	if !valid(signal) {
		return errors.New("fieldspool: unknown signal")
	}
	if err := q.store(signal, raw); err != nil {
		q.stats.Dropped++
		return err
	}
	q.stats.Enqueued++
	select {
	case q.wake <- struct{}{}:
	default:
	}
	return nil
}

func (q *Queue) store(signal string, raw []byte) (err error) {
	f, err := os.CreateTemp(q.dir, ".tmp-")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = os.Remove(f.Name())
		}
	}()
	if q.writer == nil {
		q.writer, _ = gzip.NewWriterLevel(f, gzip.BestSpeed)
	} else {
		q.writer.Reset(f)
	}
	_, err = q.writer.Write(raw)
	if err == nil {
		err = q.writer.Close()
	}
	if err == nil {
		err = f.Sync()
	}
	info, statErr := f.Stat()
	if err = errors.Join(err, statErr, f.Close()); err != nil {
		return err
	}
	if info.Size() > maxBytes {
		return errors.New("fieldspool: segment exceeds spool capacity")
	}
	r := &record{created: time.Now().UnixNano(), signal: signal, size: info.Size(), attempts: 0, ready: 0, finished: false}
	if n := len(q.records); n > 0 {
		r.created = max(r.created, q.records[n-1].created+1)
	}
	if err = q.trim(1, r.size); err != nil {
		return err
	}
	if err = os.Rename(f.Name(), filepath.Join(q.dir, r.name())); err != nil {
		return err
	}
	q.records = append(q.records, r)
	q.stats.Bytes += r.size
	return nil
}

func (q *Queue) trim(files int, bytes int64) error {
	cutoff := time.Now().Add(-maxAge).UnixNano()
	for len(q.records) > 0 && (len(q.records)+files > maxFiles || q.stats.Bytes+bytes > maxBytes || q.records[0].created <= cutoff) {
		if err := q.remove(0); err != nil {
			return err
		}
		q.stats.Evicted++
		q.stats.Dropped++
	}
	return nil
}

func (q *Queue) remove(i int) error {
	r := q.records[i]
	if err := os.Remove(filepath.Join(q.dir, r.name())); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	q.stats.Bytes -= r.size
	if i == 0 {
		q.records[0] = nil
		q.records = q.records[1:]
	} else {
		q.records = slices.Delete(q.records, i, i+1)
	}
	return nil
}

// Drain waits for the worker to try all currently ready batches after producers
// have stopped. Do not wait through a retry delay or use this on revocation.
func (q *Queue) Drain(ctx context.Context) {
	ack := make(chan struct{})
	select {
	case q.drain <- ack:
	case <-ctx.Done():
		return
	case <-q.done:
		return
	}
	select {
	case <-ack:
	case <-ctx.Done():
	case <-q.done:
	}
}

func (q *Queue) run() {
	defer close(q.done)
	var draining chan struct{}
	for q.ctx.Err() == nil {
		delay := q.step()
		if delay <= 0 {
			continue
		}
		if draining != nil {
			close(draining)
			draining = nil
		}
		timer := time.NewTimer(delay)
		select {
		case <-q.ctx.Done():
		case <-q.wake:
		case draining = <-q.drain:
		case <-timer.C:
		}
		timer.Stop()
	}
}

// step leases the oldest ready record. Never hold mu across network I/O:
// enqueue can evict even the in-flight record to keep the caps hard.
func (q *Queue) step() time.Duration {
	q.mu.Lock()
	defer q.mu.Unlock()
	if err := q.trim(0, 0); err != nil {
		return baseDelay
	}
	now := time.Now()
	wait := maxAge
	for i, r := range q.records {
		if r.finished {
			if q.remove(i) != nil {
				return baseDelay
			}
			return 0
		}
		wait = min(wait, time.Unix(0, r.created).Add(maxAge).Sub(now))
		if delay := time.Unix(0, r.ready).Sub(now); delay > 0 {
			wait = min(wait, delay)
			continue
		}
		return q.deliver(r)
	}
	return wait
}

func (q *Queue) deliver(r *record) time.Duration {
	path := filepath.Join(q.dir, r.name())
	body, err := os.ReadFile(path)
	hint := time.Duration(-1)
	if err == nil {
		q.mu.Unlock()
		hint, err = q.send(q.ctx, r.signal, body)
		q.mu.Lock()
		switch {
		case err == nil:
			q.stats.Sent++
		case q.ctx.Err() != nil:
			return 0
		default:
			q.stats.Failed++
		}
	}
	i := slices.Index(q.records, r)
	if i < 0 {
		return 0 // Evicted while sending.
	}
	if err != nil && hint >= 0 && r.attempts+1 < maxAttempts {
		delay := max(hint, min(baseDelay<<r.attempts, time.Hour))
		next := *r
		next.attempts++
		next.ready = time.Now().Add(min(delay, maxAge)).UnixNano()
		if os.Rename(path, filepath.Join(q.dir, next.name())) == nil {
			*r = next
			q.stats.Retried++
			return 0
		}
	}
	if err != nil {
		q.stats.Dropped++
	}
	// A failed unlink must not turn a successful send into another attempt.
	r.finished = true
	if q.remove(i) != nil {
		return baseDelay
	}
	return 0
}

// Close joins the worker before optionally deleting the dedicated directory.
func (q *Queue) Close(purge bool) error {
	q.cancel()
	<-q.done
	q.mu.Lock()
	defer q.mu.Unlock()
	if purge {
		if err := Purge(q.dir); err != nil {
			return err
		}
		q.records = nil
		q.stats.Bytes = 0
	}
	return nil
}

// Purge deletes the dedicated spool without starting delivery.
func Purge(dir string) error { return os.RemoveAll(dir) }
