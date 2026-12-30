package sent

import (
	"bufio"
	"compress/gzip"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Query selects ledger lines. The zero Query selects all of them.
type Query struct {
	// Since keeps lines accepted at or after this time. Zero keeps all.
	Since time.Time
	// Signal keeps one signal: SignalTraces, SignalMetrics, SignalLogs or SignalCrash. Empty keeps all.
	Signal string
}

// ValidSignal reports whether s names a signal of the ledger.
func ValidSignal(s string) bool {
	return s == SignalTraces || s == SignalMetrics || s == SignalLogs || s == SignalCrash
}

// Scan calls fn for each matching line of the ledger in dir, oldest first. raw is the line without its newline and is only valid
// during the call. A missing directory holds no lines. A day file that ends in a torn write (a crash during an append) gives the
// lines before the tear. Scan stops at the first error fn returns.
func Scan(dir string, q Query, fn func(e Entry, raw []byte) error) error {
	since := ""
	if !q.Since.IsZero() {
		since = q.Since.UTC().Format(dayLayout)
	}
	for _, f := range listFiles(dir) {
		if since != "" && f.day < since {
			continue
		}
		if err := scanFile(filepath.Join(dir, f.name), q, fn); err != nil {
			return err
		}
	}
	return nil
}

func scanFile(path string, q Query, fn func(Entry, []byte) error) error {
	file, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	defer file.Close()
	zr, err := gzip.NewReader(file)
	if err != nil {
		return nil // an empty or torn first member
	}
	br := bufio.NewReader(zr)
	for {
		line, rerr := br.ReadBytes('\n')
		if len(line) > 0 && line[len(line)-1] == '\n' {
			raw := line[:len(line)-1]
			var e Entry
			if json.Unmarshal(raw, &e) == nil && matches(e, q) {
				if cerr := fn(e, raw); cerr != nil {
					return cerr
				}
			}
		}
		if rerr != nil {
			// io.EOF ends the file; a gzip error is a torn tail, which loses only the line being written.
			return nil
		}
	}
}

func matches(e Entry, q Query) bool {
	return (q.Signal == "" || e.Signal == q.Signal) && (q.Since.IsZero() || !e.Time.Before(q.Since))
}

// Read returns the newest limit matching entries, oldest first. A limit of zero or less returns them all.
func Read(dir string, q Query, limit int) ([]Entry, error) {
	var out []Entry
	err := Scan(dir, q, func(e Entry, _ []byte) error {
		e.Body = append(json.RawMessage(nil), e.Body...)
		out = append(out, e)
		if limit > 0 && len(out) > limit {
			out = out[1:]
		}
		return nil
	})
	return out, err
}

// ParseSince reads a start time: an RFC 3339 time, or a span back from now in Go's duration syntax with a day unit added ("90m",
// "36h", "7d").
func ParseSince(v string, now time.Time) (time.Time, error) {
	if t, err := time.Parse(time.RFC3339Nano, v); err == nil {
		return t, nil
	}
	if days, ok := strings.CutSuffix(v, "d"); ok {
		n, err := strconv.Atoi(days)
		if err != nil || n < 0 {
			return time.Time{}, errors.New("since must be an RFC 3339 time or a span such as 90m, 36h or 7d")
		}
		return now.AddDate(0, 0, -n), nil
	}
	d, err := time.ParseDuration(v)
	if err != nil || d < 0 {
		return time.Time{}, errors.New("since must be an RFC 3339 time or a span such as 90m, 36h or 7d")
	}
	return now.Add(-d), nil
}

// WriteJSONL writes each matching entry of the ledger in dir to w, one JSON object per line, oldest first.
func WriteJSONL(w io.Writer, dir string, q Query) error {
	return Scan(dir, q, func(_ Entry, raw []byte) error {
		if _, err := w.Write(raw); err != nil {
			return err
		}
		_, err := w.Write([]byte{'\n'})
		return err
	})
}
