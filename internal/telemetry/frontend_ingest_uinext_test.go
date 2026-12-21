package telemetry

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"

	"github.com/omniviewdev/omniview/internal/telemetry/hub/store"
	"github.com/omniviewdev/omniview/telemetry/gen/go/telemetrykeys"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/privacy"
)

// The records ui-next's telemetry (ui-next/telemetry) sends, in the shapes its batcher writes them: the registry declares
// each name and key, so the host takes all of them, with no record refused and no attribute dropped.
func TestIngestFrontendAcceptsTheUINextPageRecords(t *testing.T) {
	svc, _ := startHubService(t, Config{UserLevel: privacy.LevelLocal})
	binding := NewTelemetryBinding(svc)
	end := nowMs()

	bounds := telemetrykeys.MetricBindingDurationBuckets
	buckets := make([]float64, len(bounds)+1)
	buckets[2], buckets[5] = 3, 1
	duration := map[string]any{
		"kind": "metric", "name": telemetrykeys.MetricBindingDuration, "instrument": "histogram",
		"attrs":   map[string]any{string(telemetrykeys.AttrOpDomain): "resource", string(telemetrykeys.AttrOutcome): "success"},
		"startMs": end - 5000, "endMs": end, "count": 4, "sum": 52.5, "min": 3.5, "max": 40, "bounds": bounds, "buckets": buckets,
	}
	failure := map[string]any{
		"kind": "metric", "name": telemetrykeys.MetricUIQueryFailure, "instrument": "counter",
		"attrs":   map[string]any{string(telemetrykeys.AttrErrorType): "not_found", string(telemetrykeys.AttrQueryCategory): "resource"},
		"startMs": end - 5000, "endMs": end, "count": 1, "sum": 1,
	}
	uiError := map[string]any{
		"kind": "event", "name": telemetrykeys.EventUIError, "atMs": end, "traceId": testTraceID, "spanId": testSpanID,
		"attrs": map[string]any{
			string(telemetrykeys.AttrUIErrorType):      "type_error",
			string(telemetrykeys.AttrErrorSource):      "root_boundary",
			string(telemetrykeys.AttrUISurface):        "resource_list",
			string(telemetrykeys.AttrPluginIDSnake):    "kubernetes",
			string(telemetrykeys.AttrErrorFingerprint): "0f1e2d3c4b5a6978",
			string(telemetrykeys.AttrErrorMessage):     "cannot read <path>",
		},
		"local": map[string]any{
			string(telemetrykeys.AttrErrorRawMessage):     "cannot read /home/someone/secret.yaml",
			string(telemetrykeys.AttrErrorRawStack):       "TypeError: cannot read\n    at Pods (omniview-plugin://kubernetes/pods.js:1:2)",
			string(telemetrykeys.AttrErrorComponentStack): "\n    at Pods\n    at PlacementBoundary",
		},
	}
	call := spanRecord(telemetrykeys.SpanBindingCall, map[string]any{
		string(telemetrykeys.AttrOpDomain):         "resource",
		string(telemetrykeys.AttrOpName):           "_resource_servicewrapper.Get",
		string(telemetrykeys.AttrOutcome):          "success",
		string(telemetrykeys.AttrSamplingReason):   "head",
		string(telemetrykeys.AttrTracePropagation): "request-scope.root",
	})

	require.NoError(t, binding.IngestFrontend(envelope(t, 0, duration, failure, uiError, call)))
	h := svc.Hub()
	require.NoError(t, h.Flush(context.Background()))
	assert.Empty(t, h.Status().Rejected, "every record and every attribute is declared")

	spans := storedTrace(t, h, testTraceID)
	require.Len(t, spans, 1)
	assert.Equal(t, "_resource_servicewrapper.Get", storedAttrs(spans[0])[string(telemetrykeys.AttrOpName)])

	logs, err := h.Store().Logs(context.Background(), store.LogQuery{Event: telemetrykeys.EventUIError, Service: "omniview.frontend"})
	require.NoError(t, err)
	require.Len(t, logs, 1)
	attrs := map[string]string{}
	for _, kv := range logs[0].Record.GetAttributes() {
		attrs[kv.GetKey()] = kv.GetValue().GetStringValue()
	}
	assert.Equal(t, "root_boundary", attrs[string(telemetrykeys.AttrErrorSource)])
	assert.Equal(t, "cannot read /home/someone/secret.yaml", attrs[string(telemetrykeys.AttrErrorRawMessage)],
		"a local field reaches the local store")

	for _, name := range []string{telemetrykeys.MetricBindingDuration, telemetrykeys.MetricUIQueryFailure} {
		points, metricsErr := h.Store().Metrics(context.Background(), store.MetricQuery{Name: name})
		require.NoError(t, metricsErr)
		assert.Len(t, points, 1, name)
	}
}

func TestIngestFrontendFrameRefreshClass(t *testing.T) {
	svc, _ := startHubService(t, Config{UserLevel: privacy.LevelLocal})
	binding := NewTelemetryBinding(svc)
	end := nowMs()
	key := string(telemetrykeys.AttrDisplayRefreshClass)
	bounds := telemetrykeys.MetricUIFrameDurationBuckets
	buckets := make([]float64, len(bounds)+1)
	buckets[0] = 1
	classes := []string{"r60", "r90-120", "r144+", "unknown"}
	for _, class := range append(classes, "144Hz") {
		attrs := map[string]any{key: class, string(telemetrykeys.AttrUIMeasureSource): "raf"}
		require.NoError(t, binding.IngestFrontend(envelope(t, 0, map[string]any{
			"kind": "metric", "name": telemetrykeys.MetricUIFrameDuration, "instrument": "histogram",
			"attrs": attrs, "startMs": end - 5000, "endMs": end, "count": 1, "sum": 7, "min": 7, "max": 7,
			"bounds": bounds, "buckets": buckets,
		}, map[string]any{
			"kind": "metric", "name": telemetrykeys.MetricUILongFrameCount, "instrument": "counter",
			"attrs": attrs, "startMs": end - 5000, "endMs": end, "count": 1, "sum": 1,
		})))
	}
	h := svc.Hub()
	require.NoError(t, h.Flush(context.Background()))
	assert.Equal(t, map[string]uint64{rejectEnum: 2}, h.Status().Rejected)
	for _, name := range []string{telemetrykeys.MetricUIFrameDuration, telemetrykeys.MetricUILongFrameCount} {
		points, err := h.Store().Metrics(context.Background(), store.MetricQuery{Name: name})
		require.NoError(t, err)
		var got []string
		collect := func(attrs []*commonpb.KeyValue) {
			for _, kv := range attrs {
				if kv.GetKey() == key {
					got = append(got, kv.GetValue().GetStringValue())
				}
			}
		}
		for _, p := range points {
			for _, dp := range p.Metric.GetHistogram().GetDataPoints() {
				collect(dp.GetAttributes())
			}
			for _, dp := range p.Metric.GetSum().GetDataPoints() {
				collect(dp.GetAttributes())
			}
		}
		assert.ElementsMatch(t, classes, got, name)
	}
}

// A histogram point's exemplar (the page keeps the slowest observation that has a kept trace, one per series per flush)
// reaches the store as an OTel exemplar of the point. One that is not well formed is dropped and the point stays.
func TestIngestFrontendKeepsTheHistogramExemplar(t *testing.T) {
	svc, _ := startHubService(t, Config{UserLevel: privacy.LevelLocal})
	binding := NewTelemetryBinding(svc)
	end := nowMs()
	bounds := telemetrykeys.MetricBindingDurationBuckets
	buckets := make([]float64, len(bounds)+1)
	buckets[2] = 1
	point := func(domain string, exemplar any) map[string]any {
		return map[string]any{
			"kind": "metric", "name": telemetrykeys.MetricBindingDuration, "instrument": "histogram",
			"attrs":   map[string]any{string(telemetrykeys.AttrOpDomain): domain, string(telemetrykeys.AttrOutcome): "success"},
			"startMs": end - 5000, "endMs": end, "count": 1, "sum": 4, "min": 4, "max": 4, "bounds": bounds, "buckets": buckets,
			"exemplar": exemplar,
		}
	}
	good := map[string]any{"traceId": testTraceID, "spanId": testSpanID, "value": 4, "atMs": end - 1000}
	badID := map[string]any{"traceId": "not hex", "spanId": testSpanID, "value": 4, "atMs": end - 1000}
	outside := map[string]any{"traceId": testTraceID, "spanId": testSpanID, "value": 4, "atMs": end + 3600_000}
	wrongTypes := map[string]any{"traceId": 7, "spanId": testSpanID, "value": "bad", "atMs": "x"}
	noValue := map[string]any{"traceId": testTraceID, "spanId": testSpanID, "atMs": end - 1000}
	nullValue := map[string]any{"traceId": testTraceID, "spanId": testSpanID, "value": nil, "atMs": end - 1000}
	zero := map[string]any{"traceId": testTraceID, "spanId": testSpanID, "value": 0, "atMs": end - 1000}
	require.NoError(t, binding.IngestFrontend(envelope(t, 0,
		point("resource", good), point("plugin", badID), point("exec", outside), point("settings", wrongTypes),
		point("logs", noValue), point("metric", nullValue), point("graph", zero))))
	h := svc.Hub()
	require.NoError(t, h.Flush(context.Background()))
	assert.Empty(t, h.Status().Rejected, "a bad exemplar does not refuse its point")

	results, err := h.Store().Metrics(context.Background(), store.MetricQuery{Name: telemetrykeys.MetricBindingDuration})
	require.NoError(t, err)
	exemplars := map[string]int{}
	for _, res := range results {
		for _, dp := range res.Metric.GetHistogram().GetDataPoints() {
			domain := ""
			for _, kv := range dp.GetAttributes() {
				if kv.GetKey() == string(telemetrykeys.AttrOpDomain) {
					domain = kv.GetValue().GetStringValue()
				}
			}
			exemplars[domain] = len(dp.GetExemplars())
			for _, ex := range dp.GetExemplars() {
				assert.Len(t, ex.GetTraceId(), 16)
				assert.Len(t, ex.GetSpanId(), 8)
				want := 4.0
				if domain == "graph" {
					want = 0 // an explicit zero is a value
				}
				assert.InDelta(t, want, ex.GetAsDouble(), 0)
			}
		}
	}
	assert.Equal(t, map[string]int{"resource": 1, "plugin": 0, "exec": 0, "settings": 0, "logs": 0, "metric": 0, "graph": 1}, exemplars)
}
