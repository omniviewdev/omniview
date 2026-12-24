package hub

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
	collogpb "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"

	"github.com/omniviewdev/omniview/internal/telemetry/hub/store"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/privacy"
)

// pageSpan is a finished span from outside the hub's tracer, as IngestSpans receives it.
func pageSpan(f *fixture, name string, tid trace.TraceID, sid, parent trace.SpanID, d time.Duration, fail bool) sdktrace.ReadOnlySpan {
	start := f.clock.Now()
	stub := tracetest.SpanStub{
		Name:        name,
		SpanContext: trace.NewSpanContext(trace.SpanContextConfig{TraceID: tid, SpanID: sid}),
		StartTime:   start,
		EndTime:     start.Add(d),
	}
	if parent.IsValid() {
		stub.Parent = trace.NewSpanContext(trace.SpanContextConfig{TraceID: tid, SpanID: parent})
	}
	if fail {
		stub.Status.Code = codes.Error
	}
	return stub.Snapshot()
}

func TestIngestSpansSamplesRootsAndKeepsErrors(t *testing.T) {
	f := newFixture(t, privacy.LevelLocal, func(o *Options) { o.StoreRate = 1 })
	sampledTrace := trace.TraceID{1}
	f.h.IngestSpans([]sdktrace.ReadOnlySpan{
		pageSpan(f, "binding.call", sampledTrace, trace.SpanID{2}, trace.SpanID{1}, time.Millisecond, false),
		pageSpan(f, "ui.interaction", sampledTrace, trace.SpanID{1}, trace.SpanID{}, 2*time.Millisecond, false),
	})
	// The same root name again inside one second is over the rate: its trace is unsampled and
	// reaches the store only because a child failed.
	failedTrace := trace.TraceID{2}
	f.h.IngestSpans([]sdktrace.ReadOnlySpan{
		pageSpan(f, "binding.call", failedTrace, trace.SpanID{4}, trace.SpanID{3}, time.Millisecond, true),
		pageSpan(f, "ui.interaction", failedTrace, trace.SpanID{3}, trace.SpanID{}, 2*time.Millisecond, false),
	})
	quietTrace := trace.TraceID{3}
	f.h.IngestSpans([]sdktrace.ReadOnlySpan{
		pageSpan(f, "ui.interaction", quietTrace, trace.SpanID{5}, trace.SpanID{}, time.Millisecond, false),
	})

	byTrace := map[string]int{}
	for _, s := range f.storedSpans(t) {
		byTrace[s.TraceID]++
	}
	require.Equal(t, map[string]int{sampledTrace.String(): 2, failedTrace.String(): 2}, byTrace,
		"a sampled root carries its children; an unsampled trace is kept whole when it fails")
	f.clock.Advance(time.Minute)
	require.NoError(t, f.h.Flush(context.Background()))
	require.Equal(t, uint64(5), aggregateCount(t, f.h.Store()), "every ingested span is aggregated")
}

func TestLocalPluginLinks(t *testing.T) {
	f := newFixture(t, privacy.LevelLocal, nil)
	_, client := f.tr.Start(t.Context(), "client", trace.WithSpanKind(trace.SpanKindClient))
	parent := client.SpanContext()
	client.End()
	require.True(t, parent.IsSampled())
	server := func(id byte, p trace.SpanID) sdktrace.ReadOnlySpan {
		stub := tracetest.SpanStubFromReadOnlySpan(pageSpan(f, "server", parent.TraceID(), trace.SpanID{id}, p, time.Millisecond, false))
		stub.SpanKind = trace.SpanKindServer
		return stub.Snapshot()
	}
	f.clock.Advance(31 * time.Second)
	f.h.IngestSpans([]sdktrace.ReadOnlySpan{
		pageSpan(f, "child", parent.TraceID(), trace.SpanID{2}, trace.SpanID{1}, time.Millisecond, false),
		server(1, parent.SpanID()), server(3, trace.SpanID{9}),
	})
	f.clock.Advance(time.Minute)
	f.h.IngestSpans([]sdktrace.ReadOnlySpan{server(4, parent.SpanID())})
	require.Len(t, f.storedSpans(t), 3, "only the sampled client, its server and child")
	require.Empty(t, f.upload.GetSpans())
}

func TestIngestAtLevelOffCountsDrops(t *testing.T) {
	f := newFixture(t, privacy.LevelOff, nil)
	f.h.IngestSpans([]sdktrace.ReadOnlySpan{pageSpan(f, "ui.interaction", trace.TraceID{1}, trace.SpanID{1}, trace.SpanID{}, time.Millisecond, true)})
	f.h.RecordLogs(&collogpb.ExportLogsServiceRequest{ResourceLogs: []*logspb.ResourceLogs{}}, 2)
	f.h.CountDropped(DropFrontendQueue, 3)
	f.h.CountRejected("undeclared", 4)

	st := f.h.Status()
	require.Equal(t, uint64(3), st.Dropped[DropLevelOff])
	require.Equal(t, uint64(3), st.Dropped[DropFrontendQueue])
	require.Equal(t, map[string]uint64{"undeclared": 4}, st.Rejected)
	require.Empty(t, f.storedSpans(t))
	logs, err := f.h.Store().Logs(context.Background(), store.LogQuery{})
	require.NoError(t, err)
	require.Empty(t, logs)
}

// recorder counts the spans it sees, by name.
type recorder struct {
	mu    sync.Mutex
	names []string
}

func (*recorder) OnStart(context.Context, sdktrace.ReadWriteSpan) {}
func (r *recorder) OnEnd(s sdktrace.ReadOnlySpan) {
	r.mu.Lock()
	r.names = append(r.names, s.Name())
	r.mu.Unlock()
}
func (*recorder) Shutdown(context.Context) error   { return nil }
func (*recorder) ForceFlush(context.Context) error { return nil }

// The observer sees the host's own spans and the ones that come from outside, whatever the store's rate decided.
func TestObserverSeesHostAndIngestedSpans(t *testing.T) {
	rec := &recorder{}
	f := newFixture(t, privacy.LevelLocal, func(o *Options) { o.StoreRate = 1; o.Observer = rec })
	_, span := f.h.TracerProvider().Tracer("t").Start(context.Background(), "host.op")
	span.End()
	for i := range 3 { // over the root rate: unsampled, still seen
		f.h.IngestSpans([]sdktrace.ReadOnlySpan{
			pageSpan(f, "page.op", trace.TraceID{byte(i + 1)}, trace.SpanID{byte(i + 1)}, trace.SpanID{}, time.Millisecond, false),
		})
	}
	rec.mu.Lock()
	defer rec.mu.Unlock()
	require.ElementsMatch(t, []string{"host.op", "page.op", "page.op", "page.op"}, rec.names)
}
