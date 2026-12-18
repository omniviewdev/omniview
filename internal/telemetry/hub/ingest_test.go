package hub

import (
	"context"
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
