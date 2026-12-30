package store

import (
	"context"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/attribute"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
	coltracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/protobuf/proto"
)

func TestRoundTripTraces(t *testing.T) {
	dir := t.TempDir()
	clock := newClock(t0)
	s := openTest(t, dir, clock, nil)
	ctx := context.Background()

	tid := newTraceID()
	root := stub(spanSpec{name: "app.startup", trace: tid, start: t0.Add(-2 * time.Second), dur: 1500 * time.Millisecond,
		attrs: []attribute.KeyValue{attribute.String("k", "v"), attribute.Int64Slice("ns", []int64{1, 2}), attribute.Bool("b", true)}})
	child := stub(spanSpec{name: "plugin.load", trace: tid, parent: root.SpanContext(), start: t0.Add(-time.Second), dur: 300 * time.Millisecond, err: true})
	other := stub(spanSpec{name: "app.startup", start: t0.Add(-time.Second), dur: 10 * time.Millisecond})
	require.NoError(t, s.SpanExporter().ExportSpans(ctx, []sdktrace.ReadOnlySpan{root, child, other}))
	flush(t, s)

	// One line holds one resource with one scope.
	req := readOnlyLine(t, dir, SignalTraces)
	require.Len(t, req.GetResourceSpans(), 1)
	require.Len(t, req.GetResourceSpans()[0].GetScopeSpans(), 1)

	// Summary queries come from the recent index; full ones from files.
	for _, full := range []bool{false, true} {
		got, err := s.Spans(ctx, SpanQuery{Since: t0.Add(-time.Minute), Name: "app.startup", Full: full})
		require.NoError(t, err)
		require.Len(t, got, 2)
		assert.Equal(t, "omniview", got[0].Service)
		assert.True(t, got[0].Start.After(got[1].Start) || got[0].Start.Equal(got[1].Start), "newest first")
		assert.Equal(t, full, got[0].Span != nil)
	}
	errs, err := s.Spans(ctx, SpanQuery{Since: t0.Add(-time.Minute), ErrorsOnly: true, MinDuration: 100 * time.Millisecond})
	require.NoError(t, err)
	require.Len(t, errs, 1)
	assert.Equal(t, "plugin.load", errs[0].Name)
	assert.Equal(t, StatusError, errs[0].Status)

	spans, err := s.Trace(ctx, hex.EncodeToString(tid[:]))
	require.NoError(t, err)
	require.Len(t, spans, 2)
	assert.Equal(t, "app.startup", spans[0].Name)
	assert.Equal(t, spans[0].SpanID, spans[1].ParentSpanID)
	assert.Equal(t, 1500*time.Millisecond, spans[0].Duration)
	sp := spans[0].Span
	assert.Equal(t, tid[:], sp.GetTraceId())
	assert.Equal(t, tracepb.Span_SPAN_KIND_INTERNAL, sp.GetKind())
	assert.Len(t, sp.GetAttributes(), 3)
	assert.Equal(t, "boom", spans[1].Span.GetStatus().GetMessage())

	// The regrouped request encodes back to the same spans.
	regrouped := ToTraceRequest(spans)
	require.Len(t, regrouped.GetResourceSpans(), 1)
	assert.Len(t, regrouped.GetResourceSpans()[0].GetScopeSpans()[0].GetSpans(), 2)
}

func TestRoundTripMetricsAndLogs(t *testing.T) {
	dir := t.TempDir()
	clock := newClock(t0)
	s := openTest(t, dir, clock, nil)
	ctx := context.Background()

	s.WriteMetrics(metricsReq(t0.Add(-2 * time.Minute)))
	s.WriteMetrics(metricsReq(t0.Add(-time.Minute)))
	tid := []byte{0xde, 0xad, 0xbe, 0xef, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12}
	s.WriteLogs(logsReq(t0.Add(-3*time.Second), logspb.SeverityNumber_SEVERITY_NUMBER_INFO, "app.ready", nil))
	s.WriteLogs(logsReq(t0.Add(-2*time.Second), logspb.SeverityNumber_SEVERITY_NUMBER_WARN, "plugin.crashed", tid))
	s.WriteLogs(logsReq(t0.Add(-time.Second), logspb.SeverityNumber_SEVERITY_NUMBER_ERROR, "", nil))
	flush(t, s)

	ms, err := s.Metrics(ctx, MetricQuery{Since: t0.Add(-90 * time.Second), Name: "omniview.latency"})
	require.NoError(t, err)
	require.Len(t, ms, 1)
	h := ms[0].Metric.GetHistogram()
	require.Len(t, h.GetDataPoints(), 1)
	assert.Equal(t, []uint64{1, 2, 0}, h.GetDataPoints()[0].GetBucketCounts())
	assert.Len(t, h.GetDataPoints()[0].GetExemplars()[0].GetTraceId(), 16)
	all, err := s.Metrics(ctx, MetricQuery{})
	require.NoError(t, err)
	assert.Len(t, all, 4)

	logs, err := s.Logs(ctx, LogQuery{MinSeverity: logspb.SeverityNumber_SEVERITY_NUMBER_WARN})
	require.NoError(t, err)
	require.Len(t, logs, 2)
	assert.Equal(t, logspb.SeverityNumber_SEVERITY_NUMBER_ERROR, logs[0].Record.GetSeverityNumber(), "newest first")
	byTrace, err := s.Logs(ctx, LogQuery{TraceID: hex.EncodeToString(tid)})
	require.NoError(t, err)
	require.Len(t, byTrace, 1)
	assert.Equal(t, "hello plugin.crashed", byTrace[0].Record.GetBody().GetStringValue())
	byEvent, err := s.Logs(ctx, LogQuery{Event: "app.ready", Since: t0.Add(-time.Minute)})
	require.NoError(t, err)
	require.Len(t, byEvent, 1)
	events, err := s.Logs(ctx, LogQuery{EventsOnly: true})
	require.NoError(t, err)
	require.Len(t, events, 2, "the record with no event name is left out")
	limited, err := s.Logs(ctx, LogQuery{Limit: 1})
	require.NoError(t, err)
	assert.Len(t, limited, 1)
}

func TestOTLPJSONUsesHexIDsAndNumericEnums(t *testing.T) {
	req := traceReq(spanSpec{name: "x", start: t0, dur: time.Millisecond, err: true})
	line, err := MarshalOTLPJSON(req)
	require.NoError(t, err)
	tid := req.GetResourceSpans()[0].GetScopeSpans()[0].GetSpans()[0].GetTraceId()
	assert.Contains(t, string(line), hex.EncodeToString(tid))
	assert.NotContains(t, string(line), "STATUS_CODE_ERROR")
	back := new(coltracepb.ExportTraceServiceRequest)
	require.NoError(t, UnmarshalOTLPJSON(line, back))
	assert.True(t, proto.Equal(req, back))
}

func TestGzipOnRotationAndSizeRotation(t *testing.T) {
	dir := t.TempDir()
	clock := newClock(t0)
	s := openTest(t, dir, clock, func(o *Options) { o.SegmentMaxBytes = 2 << 10 })
	for i := range 40 {
		s.WriteTraces(traceReq(spanSpec{name: "tick", start: t0.Add(time.Duration(i) * time.Millisecond), dur: time.Millisecond}))
	}
	flush(t, s)
	waitFor(t, "closed segments to be gzip'd", func() bool {
		names := files(t, dir, SignalTraces)
		return countSuffix(names, extOpen) == 1 && countSuffix(names, extClosed) >= 3
	})
	for _, name := range files(t, dir, SignalTraces) {
		info, err := os.Stat(filepath.Join(dir, string(SignalTraces), name))
		require.NoError(t, err)
		assert.Equal(t, os.FileMode(fileMode), info.Mode().Perm(), name)
		if _, _, gz, ok := parseSegment(name); ok && !gz {
			assert.LessOrEqual(t, info.Size(), int64(2<<10))
		}
	}
	got, err := s.Reader().Spans(context.Background(), SpanQuery{Name: "tick", Limit: MaxLimit})
	require.NoError(t, err)
	assert.Len(t, got, 40)
	st := s.Stats()
	assert.Equal(t, uint64(40), st.Written)
	assert.GreaterOrEqual(t, st.Compressed, uint64(3))
}

func TestRotationByTimeAndDay(t *testing.T) {
	dir := t.TempDir()
	start := time.Date(2026, 12, 1, 23, 40, 0, 0, time.UTC)
	clock := newClock(start)
	s := openTest(t, dir, clock, func(o *Options) { o.CheckInterval = 5 * time.Millisecond })
	write := func() {
		s.WriteLogs(logsReq(clock.Now(), logspb.SeverityNumber_SEVERITY_NUMBER_WARN, "e", nil))
		flush(t, s)
	}
	write()
	clock.Advance(5 * time.Minute)
	write() // same segment
	assert.Equal(t, []string{"2026-12-01.000.jsonl"}, files(t, dir, SignalLogs))

	clock.Advance(11 * time.Minute) // 16 min after open: rotates by age
	write()
	clock.Advance(10 * time.Minute) // past midnight: rotates by day
	write()
	waitFor(t, "rotation", func() bool {
		names := files(t, dir, SignalLogs)
		return len(names) == 3 && countSuffix(names, extClosed) == 2
	})
	assert.Equal(t, []string{"2026-12-01.000.jsonl.gz", "2026-12-01.001.jsonl.gz", "2026-12-02.000.jsonl"}, files(t, dir, SignalLogs))

	// An idle writer rotates on its own check too.
	clock.Advance(20 * time.Minute)
	waitFor(t, "idle rotation", func() bool { return countSuffix(files(t, dir, SignalLogs), extOpen) == 0 })
	logs, err := s.Logs(context.Background(), LogQuery{})
	require.NoError(t, err)
	assert.Len(t, logs, 4)
}

func TestRetentionByAge(t *testing.T) {
	dir := t.TempDir()
	clock := newClock(t0)
	s := openTest(t, dir, clock, nil)
	writeAll := func() {
		now := clock.Now()
		s.WriteTraces(traceReq(spanSpec{name: "a", start: now, dur: time.Millisecond}))
		s.WriteLogs(logsReq(now, logspb.SeverityNumber_SEVERITY_NUMBER_WARN, "e", nil))
		s.WriteMetrics(metricsReq(now))
		flush(t, s)
	}
	writeAll()
	clock.Advance(16 * 24 * time.Hour)
	writeAll() // rotates day-0 segments and applies retention
	waitFor(t, "day-0 traces and logs to expire", func() bool {
		return len(files(t, dir, SignalTraces)) == 1 && len(files(t, dir, SignalLogs)) == 1
	})
	waitFor(t, "metrics compressed, all kept", func() bool {
		return assert.ObjectsAreEqual([]string{"2026-12-01.000.jsonl.gz", "2026-12-17.000.jsonl"}, files(t, dir, SignalMetrics))
	})

	clock.Advance(15 * 24 * time.Hour)
	writeAll()
	waitFor(t, "day-0 metrics to expire", func() bool { return len(files(t, dir, SignalMetrics)) == 2 })
	for _, sig := range allSignals() {
		for _, name := range files(t, dir, sig) {
			assert.NotContains(t, name, "2026-12-01", sig)
		}
	}
	assert.Positive(t, s.Stats().Evicted)
}

// Retention lists a segment, and the compressor replaces it before it is removed.
func TestASegmentCompressedAfterItWasListedIsEvicted(t *testing.T) {
	dir := t.TempDir()
	clock := newClock(t0)
	s := openTest(t, dir, clock, nil)
	path := filepath.Join(dir, string(SignalLogs), "2026-11-01.000.jsonl")
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	require.NoError(t, os.WriteFile(path, []byte("{}\n"), 0o600))
	listed, err := listSegments(dir, SignalLogs)
	require.NoError(t, err)
	require.Len(t, listed, 1)

	require.NoError(t, compressSegment(context.Background(), path, &s.fsMu))
	require.Equal(t, []string{"2026-11-01.000.jsonl.gz"}, files(t, dir, SignalLogs))

	assert.Equal(t, listed[0].size, s.evict(listed[0]))
	assert.Empty(t, files(t, dir, SignalLogs))
}

func TestByteCapOverFourteenBusyDays(t *testing.T) {
	if testing.Short() {
		t.Skip("simulates 14 days")
	}
	dir := t.TempDir()
	clock := newClock(t0)
	const maxBytes, segBytes = 128 << 10, 32 << 10
	s := openTest(t, dir, clock, func(o *Options) {
		o.MaxBytes = maxBytes
		o.SegmentMaxBytes = segBytes
	})
	for range 14 * 24 { // one simulated hour per step
		now := clock.Now()
		for i := range 4 {
			s.WriteTraces(traceReq(
				spanSpec{name: "busy", start: now.Add(time.Duration(i) * time.Second), dur: time.Millisecond},
				spanSpec{name: "busy", start: now.Add(time.Duration(i) * time.Second), dur: 2 * time.Millisecond, err: true},
			))
			s.WriteLogs(logsReq(now, logspb.SeverityNumber_SEVERITY_NUMBER_WARN, "busy", nil))
		}
		s.WriteMetrics(metricsReq(now))
		flush(t, s)
		// Open segments are never evicted, and a closed one may still be
		// uncompressed when counted.
		require.LessOrEqual(t, dirBytes(t, dir), int64(maxBytes+4*segBytes))
		clock.Advance(time.Hour)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	require.NoError(t, s.Close(ctx))
	assert.LessOrEqual(t, dirBytes(t, dir), int64(maxBytes+3*segBytes))

	// Raw segments go first: the oldest metric segment outlives the oldest trace one.
	traces, err := listSegments(dir, SignalTraces)
	require.NoError(t, err)
	metrics, err := listSegments(dir, SignalMetrics)
	require.NoError(t, err)
	require.NotEmpty(t, traces)
	require.NotEmpty(t, metrics)
	assert.True(t, metrics[0].before(traces[0]), "metrics evicted after raw segments")
	assert.Positive(t, s.Stats().Evicted)
}

func TestFailedMetricWriteCountsPointsAndRecovers(t *testing.T) {
	dir := t.TempDir()
	s := openTest(t, dir, newClock(t0), nil)
	path := filepath.Join(dir, string(SignalMetrics))
	require.NoError(t, os.Remove(path))
	require.NoError(t, os.WriteFile(path, nil, 0600))
	s.WriteMetrics(metricsMsg(3))
	flush(t, s)
	st := s.Stats()
	require.Equal(t, uint64(1), st.Dropped[DropWrite])
	require.Equal(t, uint64(3), st.DroppedPoints[DropWrite])
	require.NoError(t, os.Remove(path))
	require.NoError(t, os.Mkdir(path, 0700))
	s.WriteMetrics(metricsMsg(1))
	flush(t, s)
	st = s.Stats()
	require.Equal(t, uint64(1), st.Written)
	require.Equal(t, uint64(3), st.DroppedPoints[DropWrite])
}

func TestQueueOverflowDropsOldest(t *testing.T) {
	dir := t.TempDir()
	clock := newClock(t0)
	s := openTest(t, dir, clock, func(o *Options) { o.QueueSize = 4 })
	blocked, release := clock.hold()
	defer release()
	s.WriteLogs(logsReq(t0, logspb.SeverityNumber_SEVERITY_NUMBER_WARN, "first", nil))
	<-blocked // the writer holds the first record
	s.WriteMetrics(metricsMsg(5))
	for range 6 {
		s.WriteLogs(logsReq(t0, logspb.SeverityNumber_SEVERITY_NUMBER_WARN, "later", nil))
	}
	st := s.Stats()
	assert.Equal(t, uint64(3), st.Dropped[DropQueueFull])
	assert.Equal(t, uint64(5), st.DroppedPoints[DropQueueFull])
	assert.Equal(t, st.QueueCapacity, st.Queued)
	assert.Equal(t, 4, st.Queued)
	release()
	flush(t, s)
	assert.Equal(t, uint64(5), s.Stats().Written)
}

func TestCloseRespectsDeadline(t *testing.T) {
	dir := t.TempDir()
	clock := newClock(t0)
	s := openTest(t, dir, clock, nil)
	blocked, release := clock.hold()
	s.WriteLogs(logsReq(t0, logspb.SeverityNumber_SEVERITY_NUMBER_WARN, "first", nil))
	<-blocked
	for range 10 {
		s.WriteLogs(logsReq(t0, logspb.SeverityNumber_SEVERITY_NUMBER_WARN, "later", nil))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	began := time.Now()
	err := s.Close(ctx)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	assert.Less(t, time.Since(began), time.Second)

	s.WriteLogs(logsReq(t0, logspb.SeverityNumber_SEVERITY_NUMBER_WARN, "after", nil))
	release()
	<-s.writerDone
	st := s.Stats()
	assert.Equal(t, uint64(1), st.Written)
	assert.Equal(t, uint64(10), st.Dropped[DropShutdown])
	assert.Equal(t, uint64(1), st.Dropped[DropClosed])
	// The last segment is left uncompressed for the next Open.
	assert.Equal(t, []string{"2026-12-01.000.jsonl"}, files(t, dir, SignalLogs))
}

func TestReopenCompressesLeftoverSegments(t *testing.T) {
	dir := t.TempDir()
	clock := newClock(t0)
	s := openTest(t, dir, clock, nil)
	s.WriteTraces(traceReq(spanSpec{name: "before", start: t0, dur: time.Millisecond}))
	flush(t, s)
	require.NoError(t, s.Close(context.Background()))
	require.Equal(t, []string{"2026-12-01.000.jsonl"}, files(t, dir, SignalTraces))

	// Simulate a crash mid-write: a torn tail and a stale temp file.
	seg := filepath.Join(dir, string(SignalTraces), "2026-12-01.000.jsonl")
	f, err := os.OpenFile(seg, os.O_APPEND|os.O_WRONLY, 0)
	require.NoError(t, err)
	_, err = f.WriteString(`{"resourceSpans":[{"resource":`)
	require.NoError(t, err)
	require.NoError(t, f.Close())
	require.NoError(t, os.WriteFile(seg+".gz"+extTmp, []byte("junk"), fileMode))

	got, err := NewReader(dir).Spans(context.Background(), SpanQuery{})
	require.NoError(t, err)
	require.Len(t, got, 1, "torn last line skipped")

	s2 := openTest(t, dir, clock, nil)
	waitFor(t, "leftover segment gzip'd", func() bool {
		return assert.ObjectsAreEqual([]string{"2026-12-01.000.jsonl.gz"}, files(t, dir, SignalTraces))
	})
	s2.WriteTraces(traceReq(spanSpec{name: "after", start: t0, dur: time.Millisecond}))
	flush(t, s2)
	assert.Equal(t, []string{"2026-12-01.000.jsonl.gz", "2026-12-01.001.jsonl"}, files(t, dir, SignalTraces))
	got, err = s2.Spans(context.Background(), SpanQuery{})
	require.NoError(t, err)
	assert.Len(t, got, 2)
}

func TestRecentIndexAnswersWithoutFiles(t *testing.T) {
	dir := t.TempDir()
	clock := newClock(t0)
	s := openTest(t, dir, clock, nil)
	clock.Advance(2 * time.Minute)
	s.WriteTraces(traceReq(spanSpec{name: "fast", start: clock.Now(), dur: time.Millisecond}))
	flush(t, s)
	require.NoError(t, os.RemoveAll(filepath.Join(dir, string(SignalTraces))))

	since := t0.Add(time.Minute)
	got, err := s.Spans(context.Background(), SpanQuery{Since: since})
	require.NoError(t, err)
	assert.Len(t, got, 1, "from the index")
	got, err = s.Spans(context.Background(), SpanQuery{Since: t0.Add(-time.Minute)})
	require.NoError(t, err)
	assert.Empty(t, got, "before the index's coverage: read from files")

	clock.Advance(16 * time.Minute)
	got, err = s.Spans(context.Background(), SpanQuery{Since: since})
	require.NoError(t, err)
	assert.Empty(t, got, "the index forgot it; files were removed")
}

func TestSpanConversion(t *testing.T) {
	tid := newTraceID()
	remote := trace.NewSpanContext(trace.SpanContextConfig{TraceID: tid, SpanID: trace.SpanID{1}, Remote: true})
	sp := stub(spanSpec{name: "conv", trace: tid, parent: remote, start: t0, dur: time.Second, attrs: []attribute.KeyValue{
		attribute.String("s", "x"), attribute.Int("i", 3), attribute.Float64("f", 1.5), attribute.StringSlice("ss", []string{"a"}),
	}})
	req := SpansToOTLP([]sdktrace.ReadOnlySpan{sp})
	got := req.GetResourceSpans()[0].GetScopeSpans()[0].GetSpans()[0]
	assert.Equal(t, uint32(flagHasIsRemote|flagIsRemote|1), got.GetFlags())
	assert.Equal(t, []byte{1, 0, 0, 0, 0, 0, 0, 0}, got.GetParentSpanId())
	assert.Equal(t, uint64(time.Second), got.GetEndTimeUnixNano()-got.GetStartTimeUnixNano())
	assert.Equal(t, "a", got.GetAttributes()[3].GetValue().GetArrayValue().GetValues()[0].GetStringValue())
	assert.Equal(t, "test", req.GetResourceSpans()[0].GetScopeSpans()[0].GetScope().GetName())
}

func readOnlyLine(t *testing.T, dir string, sig Signal) *coltracepb.ExportTraceServiceRequest {
	t.Helper()
	var lines [][]byte
	segs, err := listSegments(dir, sig)
	require.NoError(t, err)
	for _, seg := range segs {
		require.NoError(t, scanFile(context.Background(), seg, func(l []byte) bool {
			lines = append(lines, append([]byte(nil), l...))
			return false
		}))
	}
	require.Len(t, lines, 1)
	req := new(coltracepb.ExportTraceServiceRequest)
	require.NoError(t, unmarshalOTLP(lines[0], req))
	return req
}
