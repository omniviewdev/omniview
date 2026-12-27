// Package pluginlog manages per-plugin log capture with file persistence,
// in-memory ring buffering, and callback-based real-time streaming.
//
// Each plugin process's stderr is captured by hashicorp/go-plugin and
// forwarded via hclog. This package provides an [io.Writer] per plugin
// that redacts credential-shaped text from every line and then simultaneously:
//   - Persists log lines to a rotated file (e.g., plugin.kubernetes.log)
//   - Buffers recent entries in a ring buffer for fast historical access
//   - Invokes an optional callback for real-time UI streaming
//
// The Manager exposes Wails-bindable methods ([GetLogs], [ListStreams])
// so the Omniview UI can display plugin logs in a log viewer panel.
//
// Example:
//
//	mgr, _ := pluginlog.NewManager("/path/to/logs", pluginlog.DefaultRotation())
//	defer mgr.Close()
//
//	w := mgr.Stream("kubernetes")   // io.Writer for hclog
//	mgr.OnEmit(func(e LogEntry) { ... })  // real-time callback
//
//	// Later, from Wails binding:
//	entries := mgr.GetLogs("kubernetes", 100)
package pluginlog

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"go.opentelemetry.io/otel/attribute"
	otellog "go.opentelemetry.io/otel/log"
	oteltrace "go.opentelemetry.io/otel/trace"
	"gopkg.in/natefinch/lumberjack.v2"

	"github.com/omniviewdev/omniview/internal/devdiag"
)

// RotationOptions configures log file rotation parameters.
type RotationOptions struct {
	MaxSizeMB  int  // maximum size in MB before rotation
	MaxBackups int  // number of old log files to keep
	MaxAgeDays int  // max days to retain old log files
	Compress   bool // compress rotated files with gzip
}

const (
	// 20 MiB x 3 per plugin, inside the 500 MiB / 14 d cap the janitor holds on logs/.
	defaultMaxSizeMB  = 20
	defaultMaxBackups = 3
	defaultMaxAgeDays = 14
)

// DefaultRotation returns rotation settings suitable for plugin logs.
func DefaultRotation() RotationOptions {
	return RotationOptions{
		MaxSizeMB:  defaultMaxSizeMB,
		MaxBackups: defaultMaxBackups,
		MaxAgeDays: defaultMaxAgeDays,
		Compress:   true,
	}
}

// DefaultBufferSize is the default ring buffer capacity per plugin.
const DefaultBufferSize = 5000

// LogEntry represents a single log line from a plugin process.
// Field names and JSON tags intentionally match devserver.LogEntry
// for frontend consistency.
type LogEntry struct {
	Timestamp string `json:"timestamp"`
	PluginID  string `json:"pluginID"`
	Source    string `json:"source"` // "plugin" (from hclog) — extensible
	Level     string `json:"level"`  // "trace" | "debug" | "info" | "warn" | "error"
	Message   string `json:"message"`

	// TraceID and SpanID are the hex ids a plugin on a JSON-logging SDK wrote
	// for the span its log context held. They are for the shipping sink only and
	// are not part of the UI event.
	TraceID string `json:"-"`
	SpanID  string `json:"-"`
}

// EmitFunc is called for each log entry. Implementations must be safe for
// concurrent calls from multiple plugin streams.
type EmitFunc func(entry LogEntry)

// Manager manages per-plugin log streams with persistence, buffering,
// and optional real-time emission. It is safe for concurrent use.
//
// Emission is subscription-gated: the emit callback only fires for plugins
// that have been explicitly subscribed via [Subscribe]. This prevents
// unnecessary serialization and transport overhead on the Wails event bus
// when no UI consumer is listening.
//
// Wails-bindable methods: GetLogs, ListStreams, SearchLogs, Subscribe, Unsubscribe.
type Manager struct {
	dir        string
	opts       RotationOptions
	bufferSize int

	mu      sync.Mutex
	streams map[string]*Stream

	emitMu sync.RWMutex
	emit   EmitFunc
	remote EmitFunc

	subMu         sync.RWMutex
	subscriptions map[string]int // pluginID → subscriber ref count
}

// NewManager creates a Manager that stores plugin log files in dir.
// The directory is created if it does not exist.
func NewManager(dir string, opts RotationOptions) (*Manager, error) {
	if err := os.MkdirAll(dir, 0755); err != nil {
		return nil, fmt.Errorf("pluginlog: create log directory: %w", err)
	}
	return &Manager{
		dir:           dir,
		opts:          opts,
		bufferSize:    DefaultBufferSize,
		mu:            sync.Mutex{},
		streams:       make(map[string]*Stream),
		emitMu:        sync.RWMutex{},
		emit:          nil,
		remote:        nil,
		subMu:         sync.RWMutex{},
		subscriptions: make(map[string]int),
	}, nil
}

// OnEmit registers a callback invoked for every log entry across all
// plugin streams. Only one callback is active at a time; subsequent calls
// replace the previous one. Pass nil to disable emission.
//
// This is the integration point for Wails event emission — the caller
// wraps runtime.EventsEmit in the callback to keep this package free
// of Wails dependencies.
func (m *Manager) OnEmit(fn EmitFunc) {
	m.emitMu.Lock()
	m.emit = fn
	m.emitMu.Unlock()
}

// OnRemote registers an independent sink for every parsed plugin log entry.
// Unlike OnEmit, this callback does not depend on UI subscriptions.
func (m *Manager) OnRemote(fn EmitFunc) {
	m.emitMu.Lock()
	m.remote = fn
	m.emitMu.Unlock()
}

// RemoteSink sends plugin records directly to the host's bounded OTel log
// pipeline. The configuration callback is consulted on each entry so changes
// to the master switch, shipping switch, and level take effect at runtime.
func RemoteSink(logger otellog.Logger, config func() (enabled bool, level string)) EmitFunc {
	return func(entry LogEntry) {
		enabled, level := config()
		if !enabled || logger == nil {
			return
		}
		severity := logSeverity(entry.Level)
		filterSeverity := severity
		if filterSeverity == otellog.SeverityTrace {
			filterSeverity = otellog.SeverityDebug
		}
		if filterSeverity < logSeverity(level) {
			return
		}
		var record otellog.Record
		if timestamp, err := time.Parse(time.RFC3339Nano, entry.Timestamp); err == nil {
			record.SetTimestamp(timestamp)
		}
		record.SetSeverity(severity)
		record.SetSeverityText(strings.ToUpper(entry.Level))
		record.SetBody(attribute.StringValue(entry.Message))
		record.AddAttributes(attribute.String("plugin.id", entry.PluginID), attribute.String("log.source", "plugin"))
		logger.Emit(entryContext(entry), record)
	}
}

// entryContext carries the plugin's trace and span ids to the log SDK, which
// copies them to the record. An entry without a valid pair gets a plain context.
func entryContext(entry LogEntry) context.Context {
	ctx := context.Background()
	if entry.TraceID == "" || entry.SpanID == "" {
		return ctx
	}
	traceID, err := oteltrace.TraceIDFromHex(entry.TraceID)
	if err != nil {
		return ctx
	}
	spanID, err := oteltrace.SpanIDFromHex(entry.SpanID)
	if err != nil {
		return ctx
	}
	return oteltrace.ContextWithSpanContext(ctx, oteltrace.NewSpanContext(oteltrace.SpanContextConfig{
		TraceID:    traceID,
		SpanID:     spanID,
		TraceFlags: 0,
		TraceState: oteltrace.TraceState{},
		Remote:     true,
	}))
}

func logSeverity(level string) otellog.Severity {
	switch strings.ToLower(level) {
	case "trace":
		return otellog.SeverityTrace
	case "debug":
		return otellog.SeverityDebug
	case "warn", "warning":
		return otellog.SeverityWarn
	case "error":
		return otellog.SeverityError
	case "fatal":
		return otellog.SeverityFatal
	default:
		return otellog.SeverityInfo
	}
}

// Subscribe registers interest in real-time log emission for a plugin.
// The emit callback will only fire for plugins with at least one subscriber.
// Multiple calls increment a reference count — each must be paired with
// [Unsubscribe]. Returns the current subscriber count for the plugin.
//
// This method is designed to be Wails-bound so the frontend can opt in
// to real-time log streaming when the user opens a log viewer.
func (m *Manager) Subscribe(pluginID string) int {
	m.subMu.Lock()
	defer m.subMu.Unlock()
	m.subscriptions[pluginID]++
	return m.subscriptions[pluginID]
}

// Unsubscribe decrements the subscriber count for a plugin. When the count
// reaches zero, real-time emission stops for that plugin. Returns the
// remaining subscriber count (0 means no more emission).
//
// This method is designed to be Wails-bound so the frontend can opt out
// when the user closes the log viewer.
func (m *Manager) Unsubscribe(pluginID string) int {
	m.subMu.Lock()
	defer m.subMu.Unlock()
	if m.subscriptions[pluginID] > 0 {
		m.subscriptions[pluginID]--
	}
	count := m.subscriptions[pluginID]
	if count == 0 {
		delete(m.subscriptions, pluginID)
	}
	return count
}

// isSubscribed reports whether the given plugin has any active subscribers.
func (m *Manager) isSubscribed(pluginID string) bool {
	m.subMu.RLock()
	defer m.subMu.RUnlock()
	return m.subscriptions[pluginID] > 0
}

// Stream returns the Stream for the named plugin, creating it
// on first call. The returned stream implements io.Writer for use as an
// hclog Output target.
func (m *Manager) Stream(pluginID string) *Stream {
	m.mu.Lock()
	defer m.mu.Unlock()

	if s, ok := m.streams[pluginID]; ok {
		return s
	}

	lj := &lumberjack.Logger{
		Filename:   filepath.Join(m.dir, fmt.Sprintf("plugin.%s.log", pluginID)),
		MaxSize:    m.opts.MaxSizeMB,
		MaxBackups: m.opts.MaxBackups,
		MaxAge:     m.opts.MaxAgeDays,
		Compress:   m.opts.Compress,
		LocalTime:  false,
	}

	s := &Stream{
		pluginID: pluginID,
		file:     lj,
		buffer:   newRingBuffer(m.bufferSize),
		mgr:      m,
		mu:       sync.Mutex{},
	}
	m.streams[pluginID] = s
	return s
}

// GetLogs returns recent log entries for a plugin. If count <= 0, all
// buffered entries are returned. Entries are in chronological order
// (oldest first).
//
// This method is designed to be Wails-bound for UI hydration.
func (m *Manager) GetLogs(pluginID string, count int) []LogEntry {
	m.mu.Lock()
	s, ok := m.streams[pluginID]
	m.mu.Unlock()
	if !ok {
		return nil
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if count <= 0 {
		return s.buffer.Entries()
	}
	return s.buffer.Last(count)
}

// ListStreams returns the plugin IDs of all active log streams, sorted
// alphabetically.
//
// This method is designed to be Wails-bound for UI discovery.
func (m *Manager) ListStreams() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	ids := make([]string, 0, len(m.streams))
	for id := range m.streams {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// SearchLogs returns buffered log entries for a plugin whose message
// matches the given regex pattern. Returns an error if the pattern is
// invalid.
//
// This method is designed to be Wails-bound for UI search.
func (m *Manager) SearchLogs(pluginID, pattern string) ([]LogEntry, error) {
	re, err := regexp.Compile(pattern)
	if err != nil {
		return nil, fmt.Errorf("pluginlog: invalid pattern: %w", err)
	}

	m.mu.Lock()
	s, ok := m.streams[pluginID]
	m.mu.Unlock()
	if !ok {
		return nil, nil
	}

	s.mu.Lock()
	all := s.buffer.Entries()
	s.mu.Unlock()

	var matches []LogEntry
	for _, e := range all {
		if re.MatchString(e.Message) {
			matches = append(matches, e)
		}
	}
	return matches, nil
}

// LogDir returns the directory where plugin log files are stored.
func (m *Manager) LogDir() string {
	return m.dir
}

// Close closes all managed log streams, flushing any buffered data.
// After Close, the Manager should not be used.
func (m *Manager) Close() error {
	m.mu.Lock()
	defer m.mu.Unlock()

	var firstErr error
	for id, s := range m.streams {
		if err := s.file.Close(); err != nil && firstErr == nil {
			firstErr = fmt.Errorf("pluginlog: close stream for %q: %w", id, err)
		}
	}
	m.streams = nil
	return firstErr
}

// Stream captures log output for a single plugin process.
// It implements [io.Writer] so it can be used as the hclog Output target.
//
// Each write is simultaneously persisted to a rotated log file, parsed
// into a [LogEntry], buffered in a ring buffer, and optionally emitted
// via the Manager's callback.
type Stream struct {
	pluginID string
	file     *lumberjack.Logger
	buffer   *ringBuffer
	mgr      *Manager

	mu sync.Mutex
}

// Write implements [io.Writer]. It receives hclog-formatted output, redacts it,
// persists it to file, and processes each line into the ring buffer.
//
// What a plugin writes to its stderr is text the host did not author: an upstream
// error that echoes a request header, a debug line that prints a configuration.
// Every line goes through devdiag.Redact before any of the four places it ends up in
// sees it: the file, the ring buffer (which the UI reads with GetLogs and SearchLogs),
// the live event and the shipping sink. A credential that is redacted here is not
// shown in the log viewer, not found by a search, and not sent to a collector. The
// redaction is by pattern; text with no recognisable shape is not found.
//
// hclog output may contain multiple lines per Write call, so we split
// on newlines and process each independently.
func (s *Stream) Write(p []byte) (int, error) {
	clean := devdiag.RedactLines(p)

	// Always persist to file.
	n, err := s.file.Write(clean)
	n = reportedCount(p, n, err)

	// Skip oversized lines without losing later lines in the same write.
	for len(clean) > 0 {
		line, rest, _ := bytes.Cut(clean, []byte{'\n'})
		clean = rest
		line = bytes.TrimSuffix(line, []byte{'\r'})
		if len(line) == 0 || len(line) >= 64*1024 {
			continue
		}

		entry := parseLine(s.pluginID, string(line))

		s.mu.Lock()
		s.buffer.Push(entry)
		s.mu.Unlock()

		s.mgr.emitMu.RLock()
		remote := s.mgr.remote
		s.mgr.emitMu.RUnlock()
		if remote != nil {
			remote(entry)
		}

		// Only emit to the frontend if this plugin has active subscribers.
		if s.mgr.isSubscribed(s.pluginID) {
			s.mgr.emitMu.RLock()
			fn := s.mgr.emit
			s.mgr.emitMu.RUnlock()
			if fn != nil {
				fn(entry)
			}
		}
	}

	return n, err
}

// RedactingWriter returns a writer that redacts each line written to it, as Stream
// does for the lines it keeps, and writes the result to w. It is for the copies of a
// plugin's output that do not go through a Stream and are kept all the same: the host's
// stdout, which a terminal keeps, and the systemd journal for an application started
// from a Linux desktop, and the log of the development supervisor. Write reports
// len(p) written when w wrote what it was given, redaction having changed the length.
func RedactingWriter(w io.Writer) io.Writer {
	return redactingWriter{w: w}
}

type redactingWriter struct{ w io.Writer }

func (r redactingWriter) Write(p []byte) (int, error) {
	n, err := r.w.Write(devdiag.RedactLines(p))
	return reportedCount(p, n, err), err
}

// reportedCount is the count a Write of p to a writer that was given the redacted
// text should report: len(p) when the text was written, since the caller handed over p
// and a writer that reports another count makes io.MultiWriter fail with a short write,
// and what was written, at most len(p), when it was not.
func reportedCount(p []byte, written int, err error) int {
	if err == nil {
		return len(p)
	}
	return min(written, len(p))
}

// hclog output format (text):  "2024-01-15T10:30:00.000Z [DEBUG] plugin-name: message here"
// hclog output format (json):  {"@level":"debug","@message":"...","@module":"...","@timestamp":"...", ...fields}
// The host asks its plugins for JSON (OMNIVIEW_PLUGIN_LOG_FORMAT) and writes its own
// go-plugin logger as JSON. A plugin on an older SDK, and a line that is not JSON, is text.
var hclogLineRe = regexp.MustCompile(
	`^(\d{4}-\d{2}-\d{2}T[\d:.Z+-]+)\s+\[(\w+)]\s+(.*)$`,
)

// parseLine extracts structured fields from an hclog-formatted line, JSON or text.
// Falls back to treating the entire line as the message if parsing fails.
func parseLine(pluginID, line string) LogEntry {
	if entry, ok := ParseJSONLine(pluginID, line); ok {
		return entry
	}

	entry := LogEntry{
		Timestamp: time.Now().Format(time.RFC3339),
		PluginID:  pluginID,
		Source:    "plugin",
		Level:     "info",
		Message:   line,
		TraceID:   "",
		SpanID:    "",
	}

	if m := hclogLineRe.FindStringSubmatch(line); m != nil {
		entry.Timestamp = m[1]
		entry.Level = strings.ToLower(m[2])
		entry.Message = m[3]
	}

	return entry
}

// jsonReservedKeys are the keys of an hclog JSON line that are not fields:
// they become the entry's own columns or are dropped.
func isReservedJSONKey(key string) bool {
	switch key {
	case "@level", "@message", "@module", "@timestamp", "@caller", "timestamp", "trace_id", "span_id":
		return true
	}
	return false
}

// ParseJSONLine reads one hclog JSON line of a plugin's log. It reports false when the line is not a JSON
// object with an hclog level or message, so that the caller reads it as text.
func ParseJSONLine(pluginID, line string) (LogEntry, bool) {
	if !strings.HasPrefix(line, "{") {
		return LogEntry{Timestamp: "", PluginID: "", Source: "", Level: "", Message: "", TraceID: "", SpanID: ""}, false
	}
	var raw map[string]any
	dec := json.NewDecoder(strings.NewReader(line))
	dec.UseNumber()
	if err := dec.Decode(&raw); err != nil {
		return LogEntry{Timestamp: "", PluginID: "", Source: "", Level: "", Message: "", TraceID: "", SpanID: ""}, false
	}
	level, hasLevel := raw["@level"].(string)
	message, hasMessage := raw["@message"].(string)
	if !hasLevel && !hasMessage {
		return LogEntry{Timestamp: "", PluginID: "", Source: "", Level: "", Message: "", TraceID: "", SpanID: ""}, false
	}

	entry := LogEntry{
		Timestamp: time.Now().Format(time.RFC3339),
		PluginID:  pluginID,
		Source:    "plugin",
		Level:     jsonLevel(level),
		Message:   message,
		TraceID:   "",
		SpanID:    "",
	}
	// "timestamp" is the plugin's own time, which go-plugin passes on; "@timestamp" is the host's.
	for _, key := range []string{"timestamp", "@timestamp"} {
		if ts, ok := raw[key].(string); ok {
			if _, err := time.Parse(time.RFC3339Nano, ts); err == nil {
				entry.Timestamp = ts
				break
			}
		}
	}
	entry.TraceID, _ = raw["trace_id"].(string)
	entry.SpanID, _ = raw["span_id"].(string)

	var text strings.Builder
	if module, ok := raw["@module"].(string); ok && module != "" {
		text.WriteString(module)
		text.WriteString(": ")
	}
	text.WriteString(message)
	keys := make([]string, 0, len(raw))
	for key := range raw {
		if !isReservedJSONKey(key) {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	for _, key := range keys {
		text.WriteByte(' ')
		text.WriteString(key)
		text.WriteByte('=')
		text.WriteString(fieldText(raw[key]))
	}
	entry.Message = text.String()
	return entry, true
}

// jsonLevel maps an hclog level name to one of the five the UI knows.
func jsonLevel(level string) string {
	switch l := strings.ToLower(level); l {
	case "trace", "debug", "info", "warn", "error":
		return l
	case "warning":
		return "warn"
	default:
		return "info"
	}
}

// fieldText renders a field value as hclog's text format does: quoted only when it holds a space or a quote.
func fieldText(v any) string {
	var s string
	switch t := v.(type) {
	case string:
		s = t
	case json.Number:
		return t.String()
	case nil, bool, []any, map[string]any:
		b, err := json.Marshal(t)
		if err != nil {
			return strconv.Quote(fmt.Sprint(t))
		}
		return string(b)
	default:
		s = fmt.Sprint(t)
	}
	if s == "" || strings.ContainsAny(s, " \t\r\n\"=") {
		return strconv.Quote(s)
	}
	return s
}

// ringBuffer is a fixed-size circular buffer for LogEntry values.
type ringBuffer struct {
	entries []LogEntry
	head    int
	count   int
	cap     int
}

func newRingBuffer(capacity int) *ringBuffer {
	return &ringBuffer{
		entries: make([]LogEntry, capacity),
		head:    0,
		count:   0,
		cap:     capacity,
	}
}

// Push adds an entry, overwriting the oldest if full.
func (rb *ringBuffer) Push(entry LogEntry) {
	idx := (rb.head + rb.count) % rb.cap
	rb.entries[idx] = entry
	if rb.count == rb.cap {
		rb.head = (rb.head + 1) % rb.cap
	} else {
		rb.count++
	}
}

// Entries returns all entries in chronological order (oldest first).
func (rb *ringBuffer) Entries() []LogEntry {
	result := make([]LogEntry, rb.count)
	for i := range rb.count {
		result[i] = rb.entries[(rb.head+i)%rb.cap]
	}
	return result
}

// Last returns the most recent n entries in chronological order.
func (rb *ringBuffer) Last(n int) []LogEntry {
	if n > rb.count {
		n = rb.count
	}
	result := make([]LogEntry, n)
	start := rb.count - n
	for i := range n {
		result[i] = rb.entries[(rb.head+start+i)%rb.cap]
	}
	return result
}

// Clear resets the buffer.
func (rb *ringBuffer) Clear() {
	rb.head = 0
	rb.count = 0
}

// Compile-time interface check.
var _ io.Writer = (*Stream)(nil)
