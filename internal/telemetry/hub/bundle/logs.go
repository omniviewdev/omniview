package bundle

import (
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

	"github.com/omniviewdev/omniview/backend/pkg/plugin/pluginlog"
	"github.com/omniviewdev/omniview/internal/devdiag"
)

// Limits of the logs item: how much of the end of each file is read, and how many records one
// file may add.
const (
	logTailBytes      = 4 << 20
	logRecordsPerFile = 5000
	// rotatedStamp is what lumberjack puts after "<stem>-" in the name of a rotated copy.
	rotatedStamp = "2006-01-02T15-04-05.000"
)

const nanosPerSecond = 1e9

// logSource is one log the item includes: the live file and its rotated copies.
type logSource struct {
	stem string // file name without extension: omniview, ui, plugin.<id>
	out  string // name of the file in the bundle, without directory and extension
	// plugin names the plugin of a plugin's log, whose lines are hclog's: JSON, or text from a plugin of an older SDK. It is
	// empty for a log of the host.
	plugin string
}

// logs collects the host logs and the log of the selected plugin, newest records within the
// window and at info level or above, from <state>/logs.
//
//nolint:exhaustruct // OTLP and SDK structs are built field by field; unset fields keep their zero value
func (c *collector) logs(ctx context.Context) (*Item, error) {
	since := c.since(WindowRecent)
	sources := []logSource{{stem: "omniview", out: "host", plugin: ""}, {stem: "ui", out: "ui", plugin: ""}}
	if p := c.opts.Report.Plugin; p != "" {
		sources = append(sources, logSource{stem: "plugin." + p, out: "plugin." + safeName(p), plugin: p})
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
		// The pattern also takes the logs of a plugin whose id begins with this one's and a hyphen.
		stamp := strings.TrimSuffix(strings.TrimPrefix(filepath.Base(p), src.stem+"-"), ".log")
		if _, err := time.Parse(rotatedStamp, stamp); err != nil {
			continue
		}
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

// logEntry is one record of a log that the window and the level take, not yet redacted: a line of the host, or a record
// of a plugin.
type logEntry struct {
	line   []byte
	record *hclogRecord
}

func (c *collector) readLog(src logSource, since time.Time) (File, error) {
	file := File{Name: "logs/" + src.out + ".jsonl"}
	var (
		entries []logEntry
		errs    []error
	)
	for _, path := range c.logCandidates(src, since) {
		tail, err := readTail(path, logTailBytes)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if src.plugin == "" {
			entries = c.zapEntries(entries, tail, since)
		} else {
			entries = hclogEntries(entries, tail, since)
		}
	}
	// The cut comes first: redacting is what costs, and it is done for what the bundle holds alone.
	if len(entries) > logRecordsPerFile {
		entries = entries[len(entries)-logRecordsPerFile:]
	}
	var buf bytes.Buffer
	for _, e := range entries {
		var (
			line []byte
			ok   bool
		)
		if e.record != nil {
			line, ok = c.hclogLine(e.record)
		} else {
			// An earlier release redacted the line by the rules of then.
			line, ok = c.redact.Line([]byte(devdiag.Redact(string(e.line))))
		}
		if ok {
			buf.Write(line)
			buf.WriteByte('\n')
			file.Records++
		}
	}
	file.Data = buf.Bytes()
	return file, errors.Join(errs...)
}

// zapEntries adds the lines of a host log that the bundle takes.
func (c *collector) zapEntries(entries []logEntry, tail []byte, since time.Time) []logEntry {
	for raw := range bytes.SplitSeq(tail, []byte{'\n'}) {
		if c.zapTaken(raw, since) {
			entries = append(entries, logEntry{line: raw, record: nil})
		}
	}
	return entries
}

// hclogEntries adds the records of a plugin's log that the bundle takes. A line that is no record continues the one
// before it.
func hclogEntries(entries []logEntry, tail []byte, since time.Time) []logEntry {
	var pending *hclogRecord
	flush := func() {
		if pending != nil && levelOf(pending.level) >= 1 && !pending.ts.Before(since) {
			entries = append(entries, logEntry{line: nil, record: pending})
		}
		pending = nil
	}
	for raw := range bytes.SplitSeq(tail, []byte{'\n'}) {
		raw = bytes.TrimSuffix(raw, []byte{'\r'})
		rec, ok := parseHclogJSON(raw)
		if !ok {
			rec, ok = parseHclog(raw)
		}
		switch {
		case ok:
			flush()
			pending = &rec
		case pending != nil && len(bytes.TrimSpace(raw)) > 0:
			pending.msg += "\n" + string(raw)
		}
	}
	flush()
	return entries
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

// zapTaken says whether the bundle takes a line of a host log: a JSON object with level and ts, at info level or above and
// not older than since.
func (c *collector) zapTaken(raw []byte, since time.Time) bool {
	var head struct {
		Level string          `json:"level"`
		TS    json.RawMessage `json:"ts"`
	}
	if json.Unmarshal(raw, &head) != nil || levelOf(head.Level) < 1 {
		return false
	}
	t, ok := parseZapTime(head.TS)
	return ok && !t.Before(since) && !t.After(c.now.Add(time.Hour))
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

// hclogRecord is one plugin log record. written is its line where that is JSON, and msg then holds only the lines that
// continue it.
type hclogRecord struct {
	ts      time.Time
	level   string
	msg     string
	written string
}

// parseHclogJSON reads the time and the level of a line as hclog writes JSON.
func parseHclogJSON(raw []byte) (hclogRecord, bool) {
	var none hclogRecord
	entry, ok := pluginlog.ParseJSONLine("", string(raw))
	if !ok {
		return none, false
	}
	at, err := time.Parse(time.RFC3339Nano, entry.Timestamp)
	if err != nil {
		return none, false
	}
	return hclogRecord{ts: at.UTC(), level: entry.Level, msg: "", written: string(raw)}, true
}

// said is what a record says. A line of JSON is redacted as it is written, where the redactor reads what its escapes stand
// for, and then read: a file written before the log was redacted so is redacted here.
func (r *hclogRecord) said() string {
	if r.written == "" {
		return r.msg
	}
	clean := devdiag.Redact(r.written)
	if entry, ok := pluginlog.ParseJSONLine("", clean); ok {
		return entry.Message + r.msg
	}
	return clean + r.msg // a redaction that left no document is kept as it is
}

// hclogRE is the text format, "<time> [LEVEL] message".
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
	return hclogRecord{ts: t.UTC(), level: strings.ToLower(string(m[2])), msg: string(m[3]), written: ""}, true
}

func (c *collector) hclogLine(r *hclogRecord) ([]byte, bool) {
	line, err := marshal(map[string]any{
		// The redactor of the host's logs reads what is not seen and follows the lines of a message; the scrubber knows the
		// person and the machine.
		"ts": r.ts.Format(time.RFC3339Nano), "level": r.level, "msg": c.redact.String(devdiag.RedactLines(r.said())),
	}, false)
	return bytes.TrimRight(line, "\n"), err == nil
}
