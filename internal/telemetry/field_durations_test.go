package telemetry

import (
	"context"
	"encoding/hex"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	"go.opentelemetry.io/otel/trace"
	colmetricpb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	metricspb "go.opentelemetry.io/proto/otlp/metrics/v1"
	"google.golang.org/protobuf/proto"

	keys "github.com/omniviewdev/omniview/telemetry/gen/go/telemetrykeys"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/privacy"
)

func TestFieldOperationDeltas(t *testing.T) {
	t.Cleanup(resetGlobalOTel)
	ctx := t.Context()
	bodies := make(chan []byte, 16)
	server := fieldReceiver(new(atomic.Int32), bodies)
	t.Cleanup(server.Close)
	cfg := DefaultConfig(false)
	s := New(cfg, "1.2.3", "abc", "2026-12-21", false, t.TempDir())
	s.SetFieldGateway(server.URL)
	s.SetHubDir(t.TempDir())
	require.NoError(t, s.Init(ctx))
	t.Cleanup(func() { require.NoError(t, s.Shutdown(context.Background())) })
	receiver, err := s.StartPluginReceiver("kubernetes")
	require.NoError(t, err)
	t.Cleanup(receiver.Close)
	tracer := otel.Tracer("field-test")
	_, before := tracer.Start(ctx, keys.SpanBindingHandle)
	cfg.UserLevel = privacy.LevelAll
	require.NoError(t, s.ApplyConfig(ctx, cfg))
	before.End()
	post := func(name string) {
		req := pluginTraceRequest("kubernetes")
		span := req.GetResourceSpans()[0].GetScopeSpans()[0].GetSpans()[0]
		span.Name = name
		span.StartTimeUnixNano = uint64(time.Now().UnixNano())
		span.EndTimeUnixNano = span.GetStartTimeUnixNano() + 1000
		raw, marshalErr := proto.Marshal(req)
		require.NoError(t, marshalErr)
		require.Equal(t, http.StatusOK, postTraces(t, receiver, receiver.Token, "", raw))
	}
	post("private-operation")
	post(keys.SpanKubernetesConnectionRequest)
	post("omniview.resource.v2.ResourceProvider/Call")
	BeginOperation(WithPlugin(ctx, "kubernetes"), "plugin", "load").End(nil)
	for round := range 2 {
		for range 4 {
			_, span := tracer.Start(ctx, keys.SpanBindingHandle, trace.WithTimestamp(time.Now()))
			span.End()
		}
		require.NoError(t, s.field.reader.ForceFlush(ctx))
		var req colmetricpb.ExportMetricsServiceRequest
		select {
		case body := <-bodies:
			require.NoError(t, proto.Unmarshal(body, &req))
		case <-time.After(3 * time.Second):
			t.Fatal("field metric batch missing")
		}
		require.NotContains(t, req.String(), "private-operation")
		got := map[string]uint64{}
		load := false
		for _, rs := range req.GetResourceMetrics() {
			for _, scope := range rs.GetScopeMetrics() {
				for _, m := range scope.GetMetrics() {
					load = checkFieldMetric(t, m, got) || load
				}
			}
		}
		want := map[string]uint64{keys.SpanBindingHandle: 4}
		if round == 0 {
			want[keys.SpanKubernetesConnectionRequest] = 1
			want[keys.SpanResourceV2ResourceProviderServerCall] = 1
		}
		require.Equal(t, want, got)
		require.Equal(t, round == 0, load)
	}
}

func checkFieldMetric(t *testing.T, m *metricspb.Metric, got map[string]uint64) bool {
	t.Helper()
	switch m.GetName() {
	case keys.MetricSpanDuration:
		h := m.GetExponentialHistogram()
		require.Equal(t, metricspb.AggregationTemporality_AGGREGATION_TEMPORALITY_DELTA, h.GetAggregationTemporality())
		for _, p := range h.GetDataPoints() {
			attrs := p.GetAttributes()
			require.Len(t, attrs, 1)
			require.Equal(t, "omniview.span.operation", attrs[0].GetKey())
			for _, ex := range p.GetExemplars() {
				require.Len(t, ex.GetTraceId(), 16)
				require.Len(t, ex.GetSpanId(), 8)
				require.NotEqual(t, make([]byte, 16), ex.GetTraceId())
				require.NotEqual(t, make([]byte, 8), ex.GetSpanId())
				require.Len(t, ex.GetFilteredAttributes(), 1)
				require.Equal(t, "traceID", ex.GetFilteredAttributes()[0].GetKey())
				require.Equal(t, hex.EncodeToString(ex.GetTraceId()), ex.GetFilteredAttributes()[0].GetValue().GetStringValue())
			}
			got[attrs[0].GetValue().GetStringValue()] += p.GetCount()
		}
	case "omniview.plugin.load_duration":
		for _, p := range m.GetHistogram().GetDataPoints() {
			for _, a := range p.GetAttributes() {
				if a.GetKey() == "plugin" && a.GetValue().GetStringValue() == "kubernetes" {
					return true
				}
			}
		}
	}
	return false
}

func TestFieldDurationExemplarsOnlySampled(t *testing.T) {
	d, err := newFieldDurations()
	require.NoError(t, err)
	op := d.operations[keys.SpanBindingHandle]
	tid := trace.TraceID{1, 2, 3}
	sid := trace.SpanID{4, 5}
	record := func(flags trace.TraceFlags, v float64) {
		sc := trace.NewSpanContext(trace.SpanContextConfig{TraceID: tid, SpanID: sid, TraceFlags: flags})
		d.histogram.Record(trace.ContextWithSpanContext(t.Context(), sc), v, op)
	}
	record(0, 1)
	var rm metricdata.ResourceMetrics
	require.NoError(t, d.reader.Collect(t.Context(), &rm))
	h, ok := rm.ScopeMetrics[0].Metrics[0].Data.(metricdata.ExponentialHistogram[float64])
	require.True(t, ok)
	require.Empty(t, h.DataPoints[0].Exemplars)
	record(trace.FlagsSampled, 2)
	require.NoError(t, d.reader.Collect(t.Context(), &rm))
	h, ok = rm.ScopeMetrics[0].Metrics[0].Data.(metricdata.ExponentialHistogram[float64])
	require.True(t, ok)
	require.Len(t, h.DataPoints[0].Exemplars, 1)
	require.Equal(t, tid[:], h.DataPoints[0].Exemplars[0].TraceID)
	require.Equal(t, sid[:], h.DataPoints[0].Exemplars[0].SpanID)
}
