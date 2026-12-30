// Package sent keeps the sent ledger (plan 01 §2.9): a local copy of every payload the upload endpoint accepted, so a person can
// read exactly what left the machine.
//
// The ledger lives in <state>/telemetry/sent as one file per UTC day, YYYY-MM-DD.jsonl.gz. Each line is one JSON object: the signal
// (traces, metrics, logs or crash), the time the endpoint accepted the payload, and the request body as OTLP/JSON. The ledger mirrors the
// bytes that went on the wire: it decodes what the exporter sent, never what the code handed the exporter before the upload policy
// ran, so a key the policy removed is not in it.
//
// Each append is one gzip member written with one append-mode write. Members concatenate into a valid gzip stream, so a reader needs
// no close step, a crash loses at most the line being written, and an append costs one small compression, not a rewrite of the
// day. Exports already run on the exporters' own goroutines, so the append runs there, under a mutex, with no goroutine of its own
// to stop or flush.
package sent

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Signals a ledger line can hold.
const (
	SignalTraces  = "traces"
	SignalMetrics = "metrics"
	SignalLogs    = "logs"
	// SignalCrash is a crash summary sent to the ingest gateway.
	SignalCrash = "crash"
)

// Budgets of the ledger: plan 01 §2.9. The janitor holds the directory to the same numbers.
const (
	DefaultMaxBytes = 20 << 20
	MaxAge          = 30 * 24 * time.Hour
)

const (
	dayLayout = "2006-01-02"
	fileExt   = ".jsonl.gz"
	dirMode   = 0o700
	fileMode  = 0o600
)

// ErrFull: the payload would put the ledger over its byte cap even with every older day removed, so it was not written.
var ErrFull = errors.New("sent ledger: payload does not fit the byte cap")

// Entry is one line of the ledger.
type Entry struct {
	Signal string          `json:"signal"`
	Time   time.Time       `json:"time"`
	Body   json.RawMessage `json:"body"`
}

// Ledger appends payloads to the day files of one directory. It is safe for concurrent use.
type Ledger struct {
	dir      string
	maxBytes int64
	now      func() time.Time

	mu    sync.Mutex
	day   string // the day of the file the last append wrote, "" before the first
	total int64  // bytes of every ledger file in dir, as last counted plus what this ledger wrote since
}

// Option changes a Ledger.
type Option func(*Ledger)

// WithMaxBytes sets the byte cap of the directory (DefaultMaxBytes).
func WithMaxBytes(n int64) Option { return func(l *Ledger) { l.maxBytes = n } }

// WithClock sets the clock that names the day files (time.Now).
func WithClock(now func() time.Time) Option { return func(l *Ledger) { l.now = now } }

// New returns a ledger that writes under dir, which it makes on the first append.
func New(dir string, opts ...Option) *Ledger {
	l := &Ledger{ //nolint:exhaustruct // the mutex and the counters start at zero
		dir: dir, maxBytes: DefaultMaxBytes, now: time.Now}
	for _, o := range opts {
		o(l)
	}
	return l
}

// Dir is the directory the ledger writes.
func (l *Ledger) Dir() string { return l.dir }

// Append writes one accepted payload: body is the request body as JSON. It removes the days older than MaxAge when the day rolls,
// and the oldest days first when the byte cap needs room. A payload that cannot fit alone is dropped with ErrFull; the ledger never
// blocks the upload on it.
func (l *Ledger) Append(signal string, at time.Time, body []byte) error {
	member, err := encode(Entry{Signal: signal, Time: at.UTC(), Body: body})
	if err != nil {
		return err
	}
	now := l.now().UTC()
	today := now.Format(dayLayout)

	l.mu.Lock()
	defer l.mu.Unlock()
	if err = os.MkdirAll(l.dir, dirMode); err != nil {
		return fmt.Errorf("sent ledger: %w", err)
	}
	if l.day != today {
		l.removeOlderThan(now.Add(-MaxAge))
		l.total = l.count()
		l.day = today
	}
	size := int64(len(member))
	if l.total+size > l.maxBytes {
		// The janitor may have removed files since the last count: count again before dropping a day.
		l.total = l.count()
		l.makeRoom(size, today)
		if l.total+size > l.maxBytes {
			return ErrFull
		}
	}
	f, err := os.OpenFile(filepath.Join(l.dir, today+fileExt), os.O_WRONLY|os.O_APPEND|os.O_CREATE, fileMode)
	if err != nil {
		return fmt.Errorf("sent ledger: %w", err)
	}
	n, err := f.Write(member)
	l.total += int64(n)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return fmt.Errorf("sent ledger: %w", err)
	}
	return nil
}

func encode(e Entry) ([]byte, error) {
	line, err := json.Marshal(e)
	if err != nil {
		return nil, fmt.Errorf("sent ledger: %w", err)
	}
	line = append(line, '\n')
	var buf bytes.Buffer
	zw, _ := gzip.NewWriterLevel(&buf, gzip.BestSpeed)
	if _, err = zw.Write(line); err == nil {
		err = zw.Close()
	}
	if err != nil {
		return nil, fmt.Errorf("sent ledger: %w", err)
	}
	return buf.Bytes(), nil
}

// files lists the ledger's day files, oldest first, with their sizes.
func (l *Ledger) files() []fileInfo {
	return listFiles(l.dir)
}

type fileInfo struct {
	name string
	day  string
	size int64
}

func listFiles(dir string) []fileInfo {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []fileInfo
	for _, e := range entries {
		day, ok := strings.CutSuffix(e.Name(), fileExt)
		if !ok || e.IsDir() || !validDay(day) {
			continue
		}
		info, ierr := e.Info()
		if ierr != nil || !info.Mode().IsRegular() {
			continue
		}
		out = append(out, fileInfo{name: e.Name(), day: day, size: info.Size()})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].day < out[j].day })
	return out
}

func validDay(s string) bool {
	_, err := time.Parse(dayLayout, s)
	return err == nil
}

func (l *Ledger) count() int64 {
	var total int64
	for _, f := range l.files() {
		total += f.size
	}
	return total
}

func (l *Ledger) removeOlderThan(cutoff time.Time) {
	limit := cutoff.Format(dayLayout)
	for _, f := range l.files() {
		if f.day < limit {
			_ = os.Remove(filepath.Join(l.dir, f.name))
		}
	}
}

// makeRoom removes the oldest days, never today's, until size more bytes fit.
func (l *Ledger) makeRoom(size int64, today string) {
	for _, f := range l.files() {
		if l.total+size <= l.maxBytes || f.day >= today {
			return
		}
		if err := os.Remove(filepath.Join(l.dir, f.name)); err == nil || errors.Is(err, fs.ErrNotExist) {
			l.total -= f.size
		}
	}
}
