package sent

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func newClock(day string) *clock {
	t, _ := time.Parse(time.RFC3339, day+"T10:00:00Z")
	return &clock{t: t}
}

func names(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	for _, f := range listFiles(dir) {
		out = append(out, f.name)
	}
	return out
}

func TestAppendReadBackAndDayRoll(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sent")
	c := newClock("2026-12-01")
	l := New(dir, WithClock(c.now))
	require.NoError(t, l.Append(SignalTraces, c.t, []byte(`{"resourceSpans":[]}`)))
	require.NoError(t, l.Append(SignalLogs, c.t.Add(time.Second), []byte(`{"resourceLogs":[]}`)))
	c.t = c.t.Add(24 * time.Hour)
	require.NoError(t, l.Append(SignalMetrics, c.t, []byte(`{"resourceMetrics":[]}`)))

	require.Equal(t, []string{"2026-12-01.jsonl.gz", "2026-12-02.jsonl.gz"}, names(t, dir))
	all, err := Read(dir, Query{}, 0)
	require.NoError(t, err)
	require.Len(t, all, 3)
	require.Equal(t, []string{SignalTraces, SignalLogs, SignalMetrics}, []string{all[0].Signal, all[1].Signal, all[2].Signal})
	require.JSONEq(t, `{"resourceLogs":[]}`, string(all[1].Body))

	logs, err := Read(dir, Query{Signal: SignalLogs}, 0)
	require.NoError(t, err)
	require.Len(t, logs, 1)

	since, err := Read(dir, Query{Since: c.t}, 0)
	require.NoError(t, err)
	require.Len(t, since, 1)

	newest, err := Read(dir, Query{}, 2)
	require.NoError(t, err)
	require.Equal(t, []string{SignalLogs, SignalMetrics}, []string{newest[0].Signal, newest[1].Signal})

	missing, err := Read(filepath.Join(dir, "none"), Query{}, 0)
	require.NoError(t, err)
	require.Empty(t, missing)
}

func TestAppendKeepsEachMemberReadable(t *testing.T) {
	dir := t.TempDir()
	c := newClock("2026-12-01")
	l := New(dir, WithClock(c.now))
	for i := 0; i < 3; i++ {
		require.NoError(t, l.Append(SignalTraces, c.t, []byte(`{}`)))
	}
	path := filepath.Join(dir, "2026-12-01.jsonl.gz")
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	zr, err := gzip.NewReader(bytes.NewReader(raw))
	require.NoError(t, err)
	var plain bytes.Buffer
	_, err = plain.ReadFrom(zr)
	require.NoError(t, err)
	require.Equal(t, 3, strings.Count(plain.String(), "\n"))

	// A crash in the middle of an append loses only that line.
	require.NoError(t, os.WriteFile(path, raw[:len(raw)-12], 0o600))
	got, err := Read(dir, Query{}, 0)
	require.NoError(t, err)
	require.Len(t, got, 2)
}

func TestByteCapRemovesTheOldestDaysThenDrops(t *testing.T) {
	dir := t.TempDir()
	c := newClock("2026-12-01")
	body, _ := json.Marshal(map[string]string{"pad": strings.Repeat("x", 600)})
	probe := New(t.TempDir(), WithClock(c.now))
	require.NoError(t, probe.Append(SignalTraces, c.t, body))
	member := probe.total
	require.Positive(t, member)

	l := New(dir, WithClock(c.now), WithMaxBytes(member*2+member/2))
	for day := 0; day < 4; day++ {
		require.NoError(t, l.Append(SignalTraces, c.t, body))
		c.t = c.t.Add(24 * time.Hour)
	}
	// Room for two members: the two newest days stay.
	require.Equal(t, []string{"2026-12-03.jsonl.gz", "2026-12-04.jsonl.gz"}, names(t, dir))

	// Another payload on the last day makes room by removing the older day.
	c.t = c.t.Add(-24 * time.Hour)
	require.NoError(t, l.Append(SignalTraces, c.t, body))
	require.Equal(t, []string{"2026-12-04.jsonl.gz"}, names(t, dir))

	// Today's own file is never removed to make room: a payload that does not fit beside it is dropped.
	tight := New(t.TempDir(), WithClock(c.now), WithMaxBytes(member+member/2))
	require.NoError(t, tight.Append(SignalTraces, c.t, body))
	require.ErrorIs(t, tight.Append(SignalTraces, c.t, body), ErrFull)
	got, err := Read(tight.Dir(), Query{}, 0)
	require.NoError(t, err)
	require.Len(t, got, 1)
}

func TestDayRollRemovesFilesOlderThanThirtyDays(t *testing.T) {
	dir := t.TempDir()
	c := newClock("2026-12-01")
	l := New(dir, WithClock(c.now))
	require.NoError(t, l.Append(SignalTraces, c.t, []byte(`{}`)))
	c.t = c.t.AddDate(0, 0, 29)
	require.NoError(t, l.Append(SignalTraces, c.t, []byte(`{}`)))
	require.Len(t, names(t, dir), 2)
	c.t = c.t.AddDate(0, 0, 2) // 2026-12-01 is now 31 days old
	require.NoError(t, l.Append(SignalTraces, c.t, []byte(`{}`)))
	require.NotContains(t, names(t, dir), "2026-12-01.jsonl.gz")
	require.Len(t, names(t, dir), 2)
}

func TestParseSince(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	for in, want := range map[string]time.Time{
		"7d":                   now.AddDate(0, 0, -7),
		"36h":                  now.Add(-36 * time.Hour),
		"90m":                  now.Add(-90 * time.Minute),
		"2026-12-01T00:00:00Z": time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC),
	} {
		got, err := ParseSince(in, now)
		require.NoError(t, err, in)
		require.True(t, want.Equal(got), in)
	}
	for _, bad := range []string{"yesterday", "-1d", "xd", "-5m"} {
		_, err := ParseSince(bad, now)
		require.Error(t, err, bad)
	}
}
