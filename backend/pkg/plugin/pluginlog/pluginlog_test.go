package pluginlog

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"go.opentelemetry.io/otel/attribute"
	otellog "go.opentelemetry.io/otel/log"
	sdklog "go.opentelemetry.io/otel/sdk/log"
)

// ---- Manager lifecycle ----

func TestNewManager_CreatesDirectory(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "nested", "logs")

	mgr, err := NewManager(dir, DefaultRotation())
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer mgr.Close()

	info, err := os.Stat(dir)
	if err != nil {
		t.Fatalf("log dir not created: %v", err)
	}
	if !info.IsDir() {
		t.Fatal("expected directory")
	}
}

func TestNewManager_InvalidPath(t *testing.T) {
	_, err := NewManager("/dev/null/impossible", DefaultRotation())
	if err == nil {
		t.Fatal("expected error for invalid path")
	}
}

func TestClose_FlushesData(t *testing.T) {
	dir := t.TempDir()
	mgr, err := NewManager(dir, DefaultRotation())
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}

	s := mgr.Stream("closable")
	fmt.Fprintln(s, "before close")

	if err = mgr.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	data, err := os.ReadFile(filepath.Join(dir, "plugin.closable.log"))
	if err != nil {
		t.Fatalf("read after close: %v", err)
	}
	if !strings.Contains(string(data), "before close") {
		t.Fatalf("content missing: got %q", data)
	}
}

// ---- Stream: file persistence ----

func TestStream_CreatesLogFile(t *testing.T) {
	dir := t.TempDir()
	mgr, err := NewManager(dir, DefaultRotation())
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer mgr.Close()

	s := mgr.Stream("kubernetes")
	fmt.Fprintln(s, "hello from k8s plugin")

	logPath := filepath.Join(dir, "plugin.kubernetes.log")
	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("log file not created: %v", err)
	}
	if !strings.Contains(string(data), "hello from k8s plugin") {
		t.Fatalf("log content: got %q", data)
	}
}

func TestStream_ReturnsSameInstance(t *testing.T) {
	dir := t.TempDir()
	mgr, err := NewManager(dir, DefaultRotation())
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer mgr.Close()

	s1 := mgr.Stream("test")
	s2 := mgr.Stream("test")
	if s1 != s2 {
		t.Fatal("expected same stream for same pluginID")
	}
}

func TestStream_IsolatesPlugins(t *testing.T) {
	dir := t.TempDir()
	mgr, err := NewManager(dir, DefaultRotation())
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer mgr.Close()

	fmt.Fprintln(mgr.Stream("alpha"), "alpha line")
	fmt.Fprintln(mgr.Stream("beta"), "beta line")

	dataA, _ := os.ReadFile(filepath.Join(dir, "plugin.alpha.log"))
	dataB, _ := os.ReadFile(filepath.Join(dir, "plugin.beta.log"))

	if !strings.Contains(string(dataA), "alpha line") {
		t.Fatalf("alpha log: got %q", dataA)
	}
	if !strings.Contains(string(dataB), "beta line") {
		t.Fatalf("beta log: got %q", dataB)
	}
	// Verify no cross-contamination.
	if strings.Contains(string(dataA), "beta") {
		t.Fatal("alpha log contains beta data")
	}
}

// ---- Stream: ring buffer ----

func TestGetLogs_ReturnsBufferedEntries(t *testing.T) {
	dir := t.TempDir()
	mgr, err := NewManager(dir, DefaultRotation())
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer mgr.Close()

	s := mgr.Stream("buf-test")
	for i := range 10 {
		fmt.Fprintf(s, "line %d\n", i)
	}

	entries := mgr.GetLogs("buf-test", 0)
	if len(entries) != 10 {
		t.Fatalf("expected 10 entries, got %d", len(entries))
	}
	// Verify chronological order.
	if !strings.Contains(entries[0].Message, "line 0") {
		t.Fatalf("first entry: got %q", entries[0].Message)
	}
	if !strings.Contains(entries[9].Message, "line 9") {
		t.Fatalf("last entry: got %q", entries[9].Message)
	}
}

func TestGetLogs_CountLimitsResults(t *testing.T) {
	dir := t.TempDir()
	mgr, err := NewManager(dir, DefaultRotation())
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer mgr.Close()

	s := mgr.Stream("count-test")
	for i := range 20 {
		fmt.Fprintf(s, "line %d\n", i)
	}

	last5 := mgr.GetLogs("count-test", 5)
	if len(last5) != 5 {
		t.Fatalf("expected 5 entries, got %d", len(last5))
	}
	// Should be the 5 most recent.
	if !strings.Contains(last5[0].Message, "line 15") {
		t.Fatalf("first of last-5: got %q", last5[0].Message)
	}
}

func TestGetLogs_UnknownPlugin_ReturnsNil(t *testing.T) {
	dir := t.TempDir()
	mgr, err := NewManager(dir, DefaultRotation())
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer mgr.Close()

	entries := mgr.GetLogs("nonexistent", 10)
	if entries != nil {
		t.Fatalf("expected nil, got %v", entries)
	}
}

// ---- Stream: hclog line parsing ----

func TestParseLine_HclogFormat(t *testing.T) {
	line := `2024-01-15T10:30:00.000Z [DEBUG] kubernetes: cache synced for pods`
	entry := parseLine("kubernetes", line)

	if entry.Timestamp != "2024-01-15T10:30:00.000Z" {
		t.Fatalf("Timestamp: got %q", entry.Timestamp)
	}
	if entry.Level != "debug" {
		t.Fatalf("Level: got %q", entry.Level)
	}
	if entry.Message != "kubernetes: cache synced for pods" {
		t.Fatalf("Message: got %q", entry.Message)
	}
	if entry.PluginID != "kubernetes" {
		t.Fatalf("PluginID: got %q", entry.PluginID)
	}
	if entry.Source != "plugin" {
		t.Fatalf("Source: got %q", entry.Source)
	}
}

func TestParseLine_PlainText(t *testing.T) {
	line := "some unstructured log line"
	entry := parseLine("test", line)

	if entry.Level != "info" {
		t.Fatalf("Level: got %q, want info", entry.Level)
	}
	if entry.Message != line {
		t.Fatalf("Message: got %q", entry.Message)
	}
	if entry.Timestamp == "" {
		t.Fatal("Timestamp should be set")
	}
}

func TestParseLine_ErrorLevel(t *testing.T) {
	line := `2024-01-15T10:30:00.000Z [ERROR] kubernetes: connection refused`
	entry := parseLine("k8s", line)

	if entry.Level != "error" {
		t.Fatalf("Level: got %q, want error", entry.Level)
	}
}

// ---- Ring buffer ----

func TestRingBuffer_Overflow(t *testing.T) {
	rb := newRingBuffer(3)
	for i := range 5 {
		rb.Push(LogEntry{Message: fmt.Sprintf("msg-%d", i)})
	}

	entries := rb.Entries()
	if len(entries) != 3 {
		t.Fatalf("expected 3 entries, got %d", len(entries))
	}
	// Should have the 3 most recent.
	if entries[0].Message != "msg-2" {
		t.Fatalf("oldest: got %q", entries[0].Message)
	}
	if entries[2].Message != "msg-4" {
		t.Fatalf("newest: got %q", entries[2].Message)
	}
}

func TestRingBuffer_Last(t *testing.T) {
	rb := newRingBuffer(10)
	for i := range 7 {
		rb.Push(LogEntry{Message: fmt.Sprintf("msg-%d", i)})
	}

	last3 := rb.Last(3)
	if len(last3) != 3 {
		t.Fatalf("expected 3, got %d", len(last3))
	}
	if last3[0].Message != "msg-4" {
		t.Fatalf("got %q", last3[0].Message)
	}
	if last3[2].Message != "msg-6" {
		t.Fatalf("got %q", last3[2].Message)
	}
}

func TestRingBuffer_LastMoreThanCount(t *testing.T) {
	rb := newRingBuffer(10)
	rb.Push(LogEntry{Message: "only"})

	last5 := rb.Last(5)
	if len(last5) != 1 {
		t.Fatalf("expected 1, got %d", len(last5))
	}
}

func TestRingBuffer_Clear(t *testing.T) {
	rb := newRingBuffer(5)
	rb.Push(LogEntry{Message: "a"})
	rb.Push(LogEntry{Message: "b"})
	rb.Clear()

	if len(rb.Entries()) != 0 {
		t.Fatal("expected empty after clear")
	}
}

// ---- Concurrency ----

func TestStream_ConcurrentWrites(t *testing.T) {
	dir := t.TempDir()
	mgr, err := NewManager(dir, DefaultRotation())
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer mgr.Close()

	var shipped atomic.Int32
	mgr.OnRemote(func(_ LogEntry) { shipped.Add(1) })

	s := mgr.Stream("concurrent")
	var wg sync.WaitGroup
	for i := range 100 {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			fmt.Fprintf(s, "goroutine %d\n", n)
		}(i)
	}
	wg.Wait()

	entries := mgr.GetLogs("concurrent", 0)
	if len(entries) != 100 {
		t.Fatalf("expected 100 buffered entries, got %d", len(entries))
	}
	if shipped.Load() != 100 {
		t.Fatalf("expected 100 shipped entries, got %d", shipped.Load())
	}
}

// ---- DefaultRotation ----

func TestDefaultRotation(t *testing.T) {
	opts := DefaultRotation()
	if opts.MaxSizeMB <= 0 || opts.MaxBackups <= 0 || opts.MaxAgeDays <= 0 {
		t.Fatal("default rotation options should have positive values")
	}
}

type remoteCapture struct {
	records []sdklog.Record
}

func (*remoteCapture) Enabled(context.Context, sdklog.EnabledParameters) bool { return true }
func (c *remoteCapture) OnEmit(_ context.Context, record *sdklog.Record) error {
	c.records = append(c.records, record.Clone())
	return nil
}
func (*remoteCapture) Shutdown(context.Context) error   { return nil }
func (*remoteCapture) ForceFlush(context.Context) error { return nil }

func TestRemoteShippingFollowsRuntimeSettings(t *testing.T) {
	mgr, err := NewManager(t.TempDir(), DefaultRotation())
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()
	capture := &remoteCapture{}
	provider := sdklog.NewLoggerProvider(sdklog.WithProcessor(capture))
	defer func() {
		if shutdownErr := provider.Shutdown(context.Background()); shutdownErr != nil {
			t.Errorf("shutdown log provider: %v", shutdownErr)
		}
	}()
	enabled, level := true, "warn"
	mgr.OnRemote(RemoteSink(provider.Logger("plugin-test"), func() (bool, string) {
		return enabled, level
	}))
	stream := mgr.Stream("alpha")
	fmt.Fprintln(stream, "2024-01-15T10:30:00.000Z [INFO] ignored")
	fmt.Fprintln(stream, "2024-01-15T10:30:00.000Z [ERROR] remote error")
	if len(capture.records) != 1 {
		t.Fatalf("remote records = %d", len(capture.records))
	}
	record := capture.records[0]
	if record.Severity() != otellog.SeverityError || record.Body().AsString() != "remote error" {
		t.Fatalf("unexpected remote record: severity=%v body=%v", record.Severity(), record.Body())
	}
	wantTime, _ := time.Parse(time.RFC3339Nano, "2024-01-15T10:30:00.000Z")
	if !record.Timestamp().Equal(wantTime) {
		t.Fatalf("timestamp = %v", record.Timestamp())
	}
	attrs := map[string]string{}
	record.WalkAttributes(func(kv attribute.KeyValue) bool {
		attrs[string(kv.Key)] = kv.Value.AsString()
		return true
	})
	if attrs["plugin.id"] != "alpha" || attrs["log.source"] != "plugin" {
		t.Fatalf("attributes = %v", attrs)
	}
	level = "debug"
	fmt.Fprintln(stream, "2024-01-15T10:30:00.000Z [DEBUG] now shipped")
	enabled = false
	fmt.Fprintln(stream, "2024-01-15T10:30:00.000Z [ERROR] disabled")
	enabled, level = true, "error"
	fmt.Fprintln(stream, "2024-01-15T10:30:00.000Z [WARN] below new level")
	fmt.Fprintln(mgr.Stream("beta"), "2024-01-15T10:30:00.000Z [FATAL] fatal error")
	if len(capture.records) != 3 {
		t.Fatalf("remote records = %d", len(capture.records))
	}
	if capture.records[1].Severity() != otellog.SeverityDebug || capture.records[2].Severity() != otellog.SeverityFatal {
		t.Fatalf("unexpected severities: %v, %v", capture.records[1].Severity(), capture.records[2].Severity())
	}
}

func TestRemoteShippingBoundsOversizedLines(t *testing.T) {
	mgr, err := NewManager(t.TempDir(), DefaultRotation())
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()
	var entries []LogEntry
	mgr.OnRemote(func(entry LogEntry) { entries = append(entries, entry) })
	fmt.Fprint(mgr.Stream("alpha"), strings.Repeat("x", 128*1024)+"\n2024-01-15T10:30:00.000Z [WARN] after oversized\n")
	if len(entries) != 1 || entries[0].Message != "after oversized" || entries[0].Level != "warn" {
		t.Fatalf("unexpected shipped entries: %+v", entries)
	}
}

const (
	testTraceID = "0af7651916cd43dd8448eb211c80319c"
	testSpanID  = "b7ad6b7169203331"
)

func TestParseLineJSON(t *testing.T) {
	line := `{"@level":"warn","@message":"cache stale","@module":"alpha.plugin","@timestamp":"2024-01-15T10:30:00.000000Z","age":12,"name":"a b","trace_id":"` + testTraceID + `","span_id":"` + testSpanID + `"}`
	e := parseLine("alpha", line)
	if e.Level != "warn" || e.Timestamp != "2024-01-15T10:30:00.000000Z" || e.TraceID != testTraceID || e.SpanID != testSpanID {
		t.Fatalf("unexpected entry: %+v", e)
	}
	if want := `alpha.plugin: cache stale age=12 name="a b"`; e.Message != want {
		t.Fatalf("message = %q, want %q", e.Message, want)
	}
}

func TestParseLineTextStillParsed(t *testing.T) {
	e := parseLine("alpha", "2024-01-15T10:30:00.000Z [WARN] alpha: old sdk")
	if e.Level != "warn" || e.Message != "alpha: old sdk" || e.TraceID != "" {
		t.Fatalf("unexpected entry: %+v", e)
	}
}

func TestParseLineMalformedOrForeignJSONFallsBackToText(t *testing.T) {
	for _, line := range []string{`{"@level":"warn","@message":"cut`, `{"foo":"bar"}`} {
		e := parseLine("alpha", line)
		if e.Level != "info" || e.Message != line {
			t.Errorf("%q: unexpected entry %+v", line, e)
		}
	}
}

func TestJSONFieldsAreRedactedLikeText(t *testing.T) {
	mgr, err := NewManager(t.TempDir(), DefaultRotation())
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()
	var shipped []LogEntry
	mgr.OnRemote(func(e LogEntry) { shipped = append(shipped, e) })
	line := `{"@level":"error","@message":"call failed","password":"hunter2","header":"Authorization: Bearer abc123def456ghi789"}` + "\n"
	if _, werr := mgr.Stream("alpha").Write([]byte(line)); werr != nil {
		t.Fatal(werr)
	}
	if len(shipped) != 1 || shipped[0].Level != "error" {
		t.Fatalf("shipped = %+v", shipped)
	}
	requireNoLeak(t, "shipped message", shipped[0].Message)
}

func TestRemoteSinkSetsTraceAndSpanID(t *testing.T) {
	mgr, err := NewManager(t.TempDir(), DefaultRotation())
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()
	capture := &remoteCapture{}
	provider := sdklog.NewLoggerProvider(sdklog.WithProcessor(capture))
	defer func() { _ = provider.Shutdown(context.Background()) }()
	mgr.OnRemote(RemoteSink(provider.Logger("plugin-test"), func() (bool, string) { return true, "debug" }))
	stream := mgr.Stream("alpha")
	fmt.Fprintln(stream, `{"@level":"warn","@message":"traced","trace_id":"`+testTraceID+`","span_id":"`+testSpanID+`"}`)
	fmt.Fprintln(stream, `{"@level":"warn","@message":"bad ids","trace_id":"zz","span_id":"`+testSpanID+`"}`)
	fmt.Fprintln(stream, `{"@level":"warn","@message":"plain"}`)
	if len(capture.records) != 3 {
		t.Fatalf("records = %d", len(capture.records))
	}
	if got := capture.records[0]; got.Severity() != otellog.SeverityWarn || got.TraceID().String() != testTraceID || got.SpanID().String() != testSpanID {
		t.Fatalf("traced record: severity=%v trace=%s span=%s", got.Severity(), got.TraceID(), got.SpanID())
	}
	for _, i := range []int{1, 2} {
		if capture.records[i].TraceID().IsValid() || capture.records[i].SpanID().IsValid() {
			t.Fatalf("record %d has ids it must not have", i)
		}
	}
}
