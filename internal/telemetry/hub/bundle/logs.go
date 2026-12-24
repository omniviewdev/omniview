package bundle

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Limits of the logs item: how much of the end of each file is read, and how many records one
// file may add.
const (
	logTailBytes      = 4 << 20
	logRecordsPerFile = 5000
	logLineMaxBytes   = 4 << 20
)

const nanosPerSecond = 1e9

// logSource is one log the item includes: the live file and its rotated copies.
type logSource struct {
	stem string // file name without extension: omniview, ui, plugin.<id>
	out  string // name of the file in the bundle, without directory and extension
	text bool   // hclog text lines (plugins) instead of JSON lines
}

// logs collects the host logs and the log of the selected plugin, newest records within the
// window and at info level or above, from <state>/logs.
//
//nolint:exhaustruct // OTLP and SDK structs are built field by field; unset fields keep their zero value
func (c *collector) logs(ctx context.Context) (*Item, error) {
	since := c.since(WindowRecent)
	sources := []logSource{{stem: "omniview", out: "host"}, {stem: "ui", out: "ui"}}
	if p := c.opts.Report.Plugin; p != "" {
		sources = append(sources, logSource{stem: "plugin." + p, out: "plugin." + safeName(p), text: true})
	}
	it := &Item{Title: "Logs, host and selected plugin, Info and above", Since: since}
	var errs []error
	for _, src := range sources {
		if err := ctx.Err(); err != nil {
			return it, err
		}
		file, err := c.readLog(src, since)
		if err != nil {
			errs = append(errs, err)
		}
		if file.Records > 0 {
			it.Files = append(it.Files, file)
		}
	}
	if len(it.Files) == 0 && len(errs) == 0 {
		it.Note = "no log records in the window"
	}
	return it, errors.Join(errs...)
}

// logCandidates returns the files of one log, oldest first: rotated copies that changed inside
// the window, then the live file. Compressed copies are skipped.
func (c *collector) logCandidates(src logSource, since time.Time) []string {
	dir := filepath.Join(c.root, "logs")
	var out []string
	rotated, _ := filepath.Glob(filepath.Join(dir, escapeGlob(src.stem)+"-*.log"))
	sort.Strings(rotated)
	for _, p := range rotated {
		if fi, err := os.Stat(p); err == nil && !fi.ModTime().Before(since) {
			out = append(out, p)
		}
	}
	live := filepath.Join(dir, src.stem+".log")
	if _, err := os.Stat(live); err == nil {
		out = append(out, live)
	}
	return out
}

func escapeGlob(s string) string {
	return strings.NewReplacer(`\`, `\\`, `*`, `\*`, `?`, `\?`, `[`, `\[`).Replace(s)
}

//nolint:exhaustruct,gocognit // OTLP and SDK structs are built field by field; unset fields keep their zero value
func (c *collector) readLog(src logSource, since time.Time) (File, error) {
	file := File{Name: "logs/" + src.out + ".jsonl"}
	var (
		lines [][]byte
		errs  []error
	)
	for _, path := range c.logCandidates(src, since) {
		tail, err := readTail(path, logTailBytes)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		sc := bufio.NewScanner(bytes.NewReader(tail))
		sc.Buffer(make([]byte, 0, scanInitBytes), logLineMaxBytes)
		var pending *hclogRecord
		flush := func() {
			if pending == nil {
				return
			}
			if line, ok := c.hclogLine(pending, since); ok {
				lines = append(lines, line)
			}
			pending = nil
		}
		for sc.Scan() {
			raw := sc.Bytes()
			if src.text {
				if rec, ok := parseHclog(raw); ok {
					flush()
					pending = &rec
				} else if pending != nil && len(bytes.TrimSpace(raw)) > 0 {
					pending.msg += "\n" + string(raw)
				}
				continue
			}
			if line, ok := c.zapLine(raw, since); ok {
				lines = append(lines, line)
			}
		}
		flush()
		if err = sc.Err(); err != nil {
			errs = append(errs, err)
		}
	}
	if len(lines) > logRecordsPerFile {
		lines = lines[len(lines)-logRecordsPerFile:]
	}
	var buf bytes.Buffer
	for _, l := range lines {
		buf.Write(l)
		buf.WriteByte('\n')
	}
	file.Data, file.Records = buf.Bytes(), len(lines)
	return file, errors.Join(errs...)
}

// readTail returns the last max bytes of the file, starting at a line start.
func readTail(path string, limit int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	cut := false
	if fi.Size() > limit {
		if _, err = f.Seek(fi.Size()-limit, io.SeekStart); err != nil {
			return nil, err
		}
		cut = true
	}
	data, err := io.ReadAll(io.LimitReader(f, limit))
	if err != nil {
		return nil, err
	}
	if cut {
		if i := bytes.IndexByte(data, '\n'); i >= 0 {
			data = data[i+1:]
		} else {
			data = nil
		}
	}
	return data, nil
}

// zapLine redacts one line of a host log, which is a JSON object with level and ts, and keeps it
// when it is at info level or above and not older than since.
func (c *collector) zapLine(raw []byte, since time.Time) ([]byte, bool) {
	var head struct {
		Level string          `json:"level"`
		TS    json.RawMessage `json:"ts"`
	}
	if json.Unmarshal(raw, &head) != nil || levelOf(head.Level) < 1 {
		return nil, false
	}
	t, ok := parseZapTime(head.TS)
	if !ok || t.Before(since) || t.After(c.now.Add(time.Hour)) {
		return nil, false
	}
	return c.redact.Line(raw)
}

// parseZapTime reads a zap timestamp: seconds since the epoch, or an RFC 3339 string.
func parseZapTime(raw json.RawMessage) (time.Time, bool) {
	var secs float64
	if json.Unmarshal(raw, &secs) == nil {
		return time.Unix(0, int64(secs*nanosPerSecond)).UTC(), true
	}
	var s string
	if json.Unmarshal(raw, &s) != nil {
		return time.Time{}, false
	}
	t, err := time.Parse(time.RFC3339Nano, s)
	return t.UTC(), err == nil
}

// hclogRecord is one plugin log record: the plugin host's text format, "<time> [LEVEL] message".
type hclogRecord struct {
	ts    time.Time
	level string
	msg   string
}

var hclogRE = regexp.MustCompile(`^(\d{4}-\d\d-\d\dT[0-9:.]+(?:Z|[+-]\d\d:\d\d)) \[([A-Za-z]+)\]\s?(.*)$`)

//nolint:exhaustruct // OTLP and SDK structs are built field by field; unset fields keep their zero value
func parseHclog(raw []byte) (hclogRecord, bool) {
	m := hclogRE.FindSubmatch(raw)
	if m == nil {
		return hclogRecord{}, false
	}
	t, err := time.Parse(time.RFC3339Nano, string(m[1]))
	if err != nil {
		return hclogRecord{}, false
	}
	return hclogRecord{ts: t.UTC(), level: strings.ToLower(string(m[2])), msg: string(m[3])}, true
}

func (c *collector) hclogLine(r *hclogRecord, since time.Time) ([]byte, bool) {
	if levelOf(r.level) < 1 || r.ts.Before(since) {
		return nil, false
	}
	line, err := marshal(map[string]any{
		"ts": r.ts.Format(time.RFC3339Nano), "level": r.level, "msg": c.redact.String(r.msg),
	}, false)
	return bytes.TrimRight(line, "\n"), err == nil
}
