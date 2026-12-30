package store

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/sdk/instrumentation"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
	collogpb "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	colmetricpb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	coltracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
	metricspb "go.opentelemetry.io/proto/otlp/metrics/v1"
	resourcepb "go.opentelemetry.io/proto/otlp/resource/v1"
)

// fakeClock is a settable clock. When gated, the next Now call blocks until
// release, which lets a test hold the writer goroutine mid-write.
type fakeClock struct {
	ns      atomic.Int64
	mu      sync.Mutex
	gate    chan struct{} // closed to release
	blocked chan struct{} // closed when a call is held
}

func newClock(t time.Time) *fakeClock {
	c := &fakeClock{}
	c.ns.Store(t.UnixNano())
	return c
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	gate, blocked := c.gate, c.blocked
	c.gate, c.blocked = nil, nil
	c.mu.Unlock()
	if gate != nil {
		close(blocked)
		<-gate
	}
	return time.Unix(0, c.ns.Load()).UTC()
}

func (c *fakeClock) Advance(d time.Duration) { c.ns.Add(int64(d)) }

// hold makes the next Now call block; it returns a channel closed once a call
// is held, and a release func.
func (c *fakeClock) hold() (<-chan struct{}, func()) {
	gate, blocked := make(chan struct{}), make(chan struct{})
	c.mu.Lock()
	c.gate, c.blocked = gate, blocked
	c.mu.Unlock()
	var once sync.Once
	return blocked, func() { once.Do(func() { close(gate) }) }
}

var t0 = time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC) //nolint:gochecknoglobals // Test epoch.

func openTest(t *testing.T, dir string, clock *fakeClock, mod func(*Options)) *Store {
	t.Helper()
	opts := Options{Dir: dir, Now: clock.Now, OnError: func(err error) { t.Logf("store error: %v", err) }}
	if mod != nil {
		mod(&opts)
	}
	s, err := Open(opts)
	require.NoError(t, err)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = s.Close(ctx)
	})
	return s
}

func flush(t *testing.T, s *Store) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	require.NoError(t, s.Flush(ctx))
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func files(t *testing.T, dir string, sig Signal) []string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(dir, string(sig)))
	require.NoError(t, err)
	var out []string
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), extTmp) {
			out = append(out, e.Name())
		}
	}
	return out
}

func countSuffix(names []string, suffix string) int {
	n := 0
	for _, name := range names {
		if strings.HasSuffix(name, suffix) {
			n++
		}
	}
	return n
}

func dirBytes(t *testing.T, dir string) int64 {
	t.Helper()
	var total int64
	require.NoError(t, filepath.Walk(dir, func(_ string, info os.FileInfo, err error) error {
		if errors.Is(err, fs.ErrNotExist) {
			return nil // removed by the compressor or retention meanwhile
		}
		if err == nil && info.Mode().IsRegular() {
			total += info.Size()
		}
		return err
	}))
	return total
}

func testResource() *resource.Resource {
	return resource.NewSchemaless(attribute.String("service.name", "omniview"), attribute.String("service.version", "1.2.3"))
}

var idSeq atomic.Uint64 //nolint:gochecknoglobals // Unique ids across tests.

func newSpanContext(traceID trace.TraceID) trace.SpanContext {
	n := idSeq.Add(1)
	var sid trace.SpanID
	for i := range sid {
		sid[i] = byte(n >> (8 * i))
	}
	sid[7] |= 0x80
	return trace.NewSpanContext(trace.SpanContextConfig{TraceID: traceID, SpanID: sid, TraceFlags: trace.FlagsSampled})
}

func newTraceID() trace.TraceID {
	n := idSeq.Add(1)
	var tid trace.TraceID
	for i := range 8 {
		tid[i] = byte(n >> (8 * i))
	}
	tid[15] = 0xab
	return tid
}

type spanSpec struct {
	name   string
	trace  trace.TraceID
	parent trace.SpanContext
	start  time.Time
	dur    time.Duration
	err    bool
	attrs  []attribute.KeyValue
}

func stub(sp spanSpec) sdktrace.ReadOnlySpan {
	if !sp.trace.IsValid() {
		sp.trace = newTraceID()
	}
	st := sdktrace.Status{Code: codes.Unset}
	if sp.err {
		st = sdktrace.Status{Code: codes.Error, Description: "boom"}
	}
	return tracetest.SpanStub{
		Name:                 sp.name,
		SpanContext:          newSpanContext(sp.trace),
		Parent:               sp.parent,
		SpanKind:             trace.SpanKindInternal,
		StartTime:            sp.start,
		EndTime:              sp.start.Add(sp.dur),
		Attributes:           sp.attrs,
		Status:               st,
		Resource:             testResource(),
		InstrumentationScope: instrumentation.Scope{Name: "test", Version: "v1"},
	}.Snapshot()
}

func traceReq(specs ...spanSpec) *coltracepb.ExportTraceServiceRequest {
	spans := make([]sdktrace.ReadOnlySpan, 0, len(specs))
	for _, sp := range specs {
		spans = append(spans, stub(sp))
	}
	return SpansToOTLP(spans)
}

func protoResource() *resourcepb.Resource {
	return &resourcepb.Resource{Attributes: []*commonpb.KeyValue{{Key: "service.name", Value: str("omniview")}}}
}

func str(s string) *commonpb.AnyValue {
	return &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: s}}
}

func nanosOf(t time.Time) uint64 { return uint64(t.UnixNano()) }

func metricsReq(at time.Time) *colmetricpb.ExportMetricsServiceRequest {
	ts := nanosOf(at)
	return &colmetricpb.ExportMetricsServiceRequest{ResourceMetrics: []*metricspb.ResourceMetrics{{
		Resource: protoResource(),
		ScopeMetrics: []*metricspb.ScopeMetrics{{
			Scope: &commonpb.InstrumentationScope{Name: "test"},
			Metrics: []*metricspb.Metric{
				{Name: "omniview.requests", Unit: "1", Data: &metricspb.Metric_Sum{Sum: &metricspb.Sum{
					AggregationTemporality: metricspb.AggregationTemporality_AGGREGATION_TEMPORALITY_DELTA,
					IsMonotonic:            true,
					DataPoints: []*metricspb.NumberDataPoint{{
						StartTimeUnixNano: ts - uint64(time.Minute), TimeUnixNano: ts,
						Value: &metricspb.NumberDataPoint_AsInt{AsInt: 7},
					}},
				}}},
				{Name: "omniview.latency", Unit: "ms", Data: &metricspb.Metric_Histogram{Histogram: &metricspb.Histogram{
					AggregationTemporality: metricspb.AggregationTemporality_AGGREGATION_TEMPORALITY_DELTA,
					DataPoints: []*metricspb.HistogramDataPoint{{
						StartTimeUnixNano: ts - uint64(time.Minute), TimeUnixNano: ts,
						Count: 3, Sum: ptr(12.5), BucketCounts: []uint64{1, 2, 0}, ExplicitBounds: []float64{5, 10},
						Exemplars: []*metricspb.Exemplar{{TimeUnixNano: ts, Value: &metricspb.Exemplar_AsDouble{AsDouble: 9}, TraceId: []byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16}}},
					}},
				}}},
			},
		}},
	}}}
}

func ptr[T any](v T) *T { return &v }

func logsReq(at time.Time, sev logspb.SeverityNumber, event string, traceID []byte) *collogpb.ExportLogsServiceRequest {
	lr := &logspb.LogRecord{
		TimeUnixNano:   nanosOf(at),
		SeverityNumber: sev,
		SeverityText:   sev.String(),
		Body:           str("hello " + event),
		EventName:      event,
		TraceId:        traceID,
		Attributes:     []*commonpb.KeyValue{{Key: "component", Value: str("test")}},
	}
	return &collogpb.ExportLogsServiceRequest{ResourceLogs: []*logspb.ResourceLogs{{
		Resource:  protoResource(),
		ScopeLogs: []*logspb.ScopeLogs{{Scope: &commonpb.InstrumentationScope{Name: "test"}, LogRecords: []*logspb.LogRecord{lr}}},
	}}}
}
