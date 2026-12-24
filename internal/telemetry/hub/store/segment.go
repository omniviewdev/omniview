package store

import (
	"bufio"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Signal names a store subdirectory.
type Signal string

// The three signals the store keeps.
const (
	SignalTraces  Signal = "traces"
	SignalMetrics Signal = "metrics"
	SignalLogs    Signal = "logs"
)

const (
	dayLayout = "2006-01-02"
	extOpen   = ".jsonl"
	extClosed = ".jsonl.gz"
	extTmp    = ".tmp"
	dirMode   = 0o700
	fileMode  = 0o600
	day       = 24 * time.Hour

	readBufSize = 64 << 10
)

func allSignals() []Signal { return []Signal{SignalTraces, SignalMetrics, SignalLogs} }

// segmentFile is one segment on disk.
type segmentFile struct {
	signal Signal
	path   string
	day    time.Time // UTC midnight
	seq    int
	gz     bool
	size   int64
}

func (s segmentFile) before(o segmentFile) bool {
	if !s.day.Equal(o.day) {
		return s.day.Before(o.day)
	}
	return s.seq < o.seq
}

func segmentBase(t time.Time, seq int) string {
	return fmt.Sprintf("%s.%03d", t.UTC().Format(dayLayout), seq)
}

// parseSegment parses YYYY-MM-DD.NNN.jsonl[.gz].
func parseSegment(name string) (time.Time, int, bool, bool) {
	gz := strings.HasSuffix(name, extClosed)
	base, ok := strings.CutSuffix(name, extOpen)
	if gz {
		base, ok = strings.CutSuffix(name, extClosed)
	}
	if !ok {
		return time.Time{}, 0, false, false
	}
	dayPart, seqPart, ok := strings.Cut(base, ".")
	if !ok {
		return time.Time{}, 0, false, false
	}
	d, err := time.Parse(dayLayout, dayPart)
	if err != nil {
		return time.Time{}, 0, false, false
	}
	seq, err := strconv.Atoi(seqPart)
	if err != nil || seq < 0 {
		return time.Time{}, 0, false, false
	}
	return d, seq, gz, true
}

// listSegments returns the segments of one signal, oldest first. When a
// segment exists both open and gzip'd (compression finished but the open file
// is not yet removed), only the gzip'd one is listed.
func listSegments(root string, sig Signal) ([]segmentFile, error) {
	dir := filepath.Join(root, string(sig))
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	type segKey struct {
		day time.Time
		seq int
	}
	closed := make(map[segKey]bool)
	var out []segmentFile
	for _, e := range entries {
		if !e.Type().IsRegular() {
			continue
		}
		d, seq, gz, ok := parseSegment(e.Name())
		if !ok {
			continue
		}
		var size int64
		if info, infoErr := e.Info(); infoErr == nil {
			size = info.Size()
		}
		if gz {
			closed[segKey{d, seq}] = true
		}
		out = append(out, segmentFile{signal: sig, path: filepath.Join(dir, e.Name()), day: d, seq: seq, gz: gz, size: size})
	}
	kept := out[:0]
	for _, s := range out {
		if !s.gz && closed[segKey{s.day, s.seq}] {
			continue
		}
		kept = append(kept, s)
	}
	sortSegments(kept)
	return kept, nil
}

func sortSegments(segs []segmentFile) {
	sort.Slice(segs, func(i, j int) bool { return segs[i].before(segs[j]) })
}

// openSegment is the segment a signal is currently appending to.
type openSegment struct {
	f      *os.File
	path   string
	day    time.Time
	opened time.Time
	size   int64
}

// createSegment creates the next segment of sig for the day of now.
func createSegment(root string, sig Signal, now time.Time) (*openSegment, error) {
	dir := filepath.Join(root, string(sig))
	if err := os.MkdirAll(dir, dirMode); err != nil {
		return nil, err
	}
	segs, err := listSegments(root, sig)
	if err != nil {
		return nil, err
	}
	d := now.UTC().Truncate(day)
	seq := 0
	for _, s := range segs {
		if s.day.Equal(d) && s.seq >= seq {
			seq = s.seq + 1
		}
	}
	for range 8 { // a racing name only happens if another process shares the dir
		path := filepath.Join(dir, segmentBase(d, seq)+extOpen)
		f, openErr := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL|os.O_APPEND, fileMode)
		if errors.Is(openErr, fs.ErrExist) {
			seq++
			continue
		}
		if openErr != nil {
			return nil, openErr
		}
		return &openSegment{f: f, path: path, day: d, opened: now, size: 0}, nil
	}
	return nil, fmt.Errorf("store: no free segment name in %s", dir)
}

// errStopped reports compression abandoned at shutdown.
var errStopped = errors.New("store: compression stopped")

// compressSegment gzips path to path.gz, keeping only complete lines (a torn
// last line from a crash is dropped), then removes path. It stops early when
// ctx is done, leaving path in place for the next Open. mu is held while the
// result replaces path, so a concurrent eviction of path is not undone.
func compressSegment(ctx context.Context, path string, mu *sync.Mutex) error {
	dst := path + ".gz"
	tmp := dst + extTmp
	err := gzipLines(ctx, path, tmp)
	if errors.Is(err, fs.ErrNotExist) {
		return nil // evicted before compression began
	}
	if err != nil {
		_ = os.Remove(tmp)
		return err
	}
	mu.Lock()
	defer mu.Unlock()
	if _, statErr := os.Stat(path); errors.Is(statErr, fs.ErrNotExist) {
		return os.Remove(tmp) // evicted while compressing
	}
	if renameErr := os.Rename(tmp, dst); renameErr != nil {
		return renameErr
	}
	return os.Remove(path)
}

func gzipLines(ctx context.Context, src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, fileMode)
	if err != nil {
		return err
	}
	zw := gzip.NewWriter(out)
	copyErr := copyLines(ctx, zw, in)
	closeErr := zw.Close()
	syncErr := out.Sync()
	return errors.Join(copyErr, closeErr, syncErr, out.Close())
}

func copyLines(ctx context.Context, w io.Writer, r io.Reader) error {
	br := bufio.NewReaderSize(r, readBufSize)
	for {
		if ctx.Err() != nil {
			return errStopped
		}
		line, readErr := readLine(br)
		if errors.Is(readErr, io.EOF) {
			return nil
		}
		if readErr != nil {
			return readErr
		}
		if _, writeErr := w.Write(line); writeErr != nil {
			return writeErr
		}
	}
}

// readLine returns the next complete line, newline included. It returns
// io.EOF when no complete line remains: a torn last line is dropped.
func readLine(br *bufio.Reader) ([]byte, error) {
	line, err := br.ReadSlice('\n')
	if errors.Is(err, bufio.ErrBufferFull) {
		line, err = readLongLine(br, line)
	}
	if err != nil {
		return nil, err
	}
	return line, nil
}

func readLongLine(r *bufio.Reader, first []byte) ([]byte, error) {
	buf := append([]byte(nil), first...)
	for {
		more, err := r.ReadSlice('\n')
		buf = append(buf, more...)
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		return buf, err
	}
}
