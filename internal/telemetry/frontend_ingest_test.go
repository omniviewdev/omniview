package telemetry

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"

	"github.com/omniviewdev/omniview/internal/telemetry/hub"
	"github.com/omniviewdev/omniview/internal/telemetry/hub/store"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/privacy"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/registry"
)

const (
	testTraceID = "0123456789abcdef0123456789abcdef"
	testSpanID  = "0123456789abcdef"
)

func uploadingConfig() Config {
	return Config{UserLevel: privacy.LevelAll, Traces: true, OTLPEndpoint: "localhost:4318"}
}

// envelope wraps records in a version 1 envelope, as the page's batcher sends them.
func envelope(t *testing.T, dropped int, records ...map[string]any) string {
	t.Helper()
	if records == nil {
		records = []map[string]any{}
	}
	b, err := json.Marshal(map[string]any{"v": 1, "seq": 1, "sentAtMs": nowMs(), "dropped": dropped, "records": records})
	require.NoError(t, err)
	return string(b)
}

func nowMs() float64 { return float64(time.Now().UnixMicro()) / 1000 }

func spanRecord(name string, attrs map[string]any) map[string]any {
	end := nowMs()
	return map[string]any{
		"kind": "span", "name": name, "traceId": testTraceID, "spanId": testSpanID,
		"startMs": end - 12.5, "endMs": end, "status": "ok", "attrs": attrs,
	}
}

func with(r map[string]any, kv ...any) map[string]any {
	out := make(map[string]any, len(r)+len(kv)/2)
	for k, v := range r {
		out[k] = v
	}
	for i := 0; i < len(kv); i += 2 {
		key, _ := kv[i].(string)
		out[key] = kv[i+1]
	}
	return out
}

func storedTrace(t *testing.T, h *hub.Hub, traceID string) []store.SpanResult {
	t.Helper()
	require.NoError(t, h.Flush(context.Background()))
	spans, err := h.Store().Trace(context.Background(), traceID)
	require.NoError(t, err)
	return spans
}

func storedAttrs(r store.SpanResult) map[string]string {
	out := map[string]string{}
	for _, kv := range r.Span.GetAttributes() {
		v := kv.GetValue()
		if _, ok := v.GetValue().(*commonpb.AnyValue_StringValue); ok {
			out[kv.GetKey()] = v.GetStringValue()
		} else {
			out[kv.GetKey()] = fmt.Sprint(v.GetValue())
		}
	}
	return out
}

func TestIngestFrontendSourceLimit(t *testing.T) {
	svc, uploaded := startHubService(t, uploadingConfig())
	rec := with(spanRecord("frontend.source_view.sync", map[string]any{
		"omniview.outcome": "error", "error.type": "unavailable", "omniview.error.code": "RESOURCE_LIMIT",
		"omniview.resource.kind": "private", "plugin_id": "unloaded", "reason": "window_views",
	}), "status", "error")
	require.NoError(t, NewTelemetryBinding(svc).IngestFrontend(envelope(t, 0, rec)))
	require.NoError(t, svc.Hub().Flush(t.Context()))
	require.NoError(t, svc.tracerProvider.ForceFlush(t.Context()))
	spans := uploaded.GetSpans()
	require.Len(t, spans, 1)
	attrs := attribute.NewSet(spans[0].Attributes...)
	code, ok := attrs.Value("omniview.error.code")
	require.True(t, ok)
	require.Equal(t, "RESOURCE_LIMIT", code.AsString())
	require.False(t, attrs.HasValue("reason"), "only the host can attribute an admission limit")
	require.False(t, attrs.HasValue("plugin_id"))
	require.False(t, attrs.HasValue("omniview.resource.kind"))
}

func TestIngestFrontendSourceFailure(t *testing.T) {
	svc, uploaded := startHubService(t, uploadingConfig())
	binding := NewTelemetryBinding(svc)
	loaded := &loadedPlugins{specs: make(map[string]*config.UITelemetrySpec)}
	loaded.set("example", &config.UITelemetrySpec{Spans: []config.UISpanSpec{{
		Name: "source_view.sync", Attributes: []config.UIAttributeSpec{{
			Key: "plugin.resource.kind", Type: config.UIAttributeEnum, Values: []string{"widget"},
		}},
	}}})
	WirePluginUITelemetry(binding, loaded.source)
	rec := with(spanRecord("frontend.source_view.sync", map[string]any{
		"omniview.outcome": "error", "error.type": "forbidden", "omniview.error.code": "FORBIDDEN",
		"omniview.resource.kind": "widget", "plugin_id": "example", "attempt": 2,
		"http.response.status_code": 403, "omniview.op.name": "sync", "mode": "resync",
		"reason": "private.example.com", "resource_type": "example.com::v1::Private",
	}), "status", "error", "parentSpanId", "abcdef0123456789")
	require.NoError(t, binding.IngestFrontend(envelope(t, 0, rec)))
	require.NoError(t, svc.Hub().Flush(t.Context()))
	require.NoError(t, svc.tracerProvider.ForceFlush(t.Context()))
	spans := uploaded.GetSpans()
	require.Len(t, spans, 1)
	require.Equal(t, testTraceID, spans[0].SpanContext.TraceID().String())
	require.Equal(t, "abcdef0123456789", spans[0].Parent.SpanID().String())
	require.Equal(t, codes.Error, spans[0].Status.Code)
	attrs := attribute.NewSet(spans[0].Attributes...)
	for key, want := range map[attribute.Key]string{
		"omniview.error.code": "FORBIDDEN", "omniview.resource.kind": "widget",
		"http.response.status_code": "403", "attempt": "2", "plugin_id": "example",
	} {
		value, ok := attrs.Value(key)
		require.True(t, ok, "missing %s", key)
		require.Equal(t, want, value.String())
	}
	require.False(t, attrs.HasValue("reason"))
	require.False(t, attrs.HasValue("resource_type"))
}

func TestIngestFrontendKeepsLocalFieldsOutOfTheUploadPath(t *testing.T) {
	svc, uploaded := startHubService(t, uploadingConfig())
	binding := NewTelemetryBinding(svc)

	rec := with(spanRecord("frontend.resource.call", map[string]any{"operation": "get", "plugin_id": "kubernetes"}),
		"status", "error", "local", map[string]any{"resource_type": "example.com::v1::SecretThing"})
	require.NoError(t, binding.IngestFrontend(envelope(t, 0, rec)))

	stored := storedTrace(t, svc.Hub(), testTraceID)
	require.Len(t, stored, 1, "the page's span reaches the local store")
	assert.Equal(t, "omniview.frontend", stored[0].Service, "the resource is the host's, as the frontend")
	assert.Equal(t, "example.com::v1::SecretThing", storedAttrs(stored[0])["resource_type"],
		"a local field is kept in the local store")

	require.NoError(t, svc.tracerProvider.ForceFlush(context.Background()))
	spans := uploaded.GetSpans()
	require.Len(t, spans, 1, "the hub uploads the failed span at level all")
	assert.Equal(t, "frontend.resource.call", spans[0].Name)
	assert.Equal(t, codes.Error, spans[0].Status.Code)
	keys := map[attribute.Key]string{}
	for _, kv := range spans[0].Attributes {
		keys[kv.Key] = kv.Value.String()
	}
	assert.Equal(t, "get", keys["operation"], "a technical attribute is uploaded")
	assert.NotContains(t, keys, attribute.Key("resource_type"), "the upload policy drops the local field")
	for _, kv := range spans[0].Attributes {
		assert.NotContains(t, kv.Value.String(), "SecretThing")
	}
}

func TestIngestFrontendRecordsLocallyWithoutUploadingAtLocal(t *testing.T) {
	svc, uploaded := startHubService(t, Config{UserLevel: privacy.LevelLocal})
	rec := with(spanRecord("frontend.plugin.activate", map[string]any{"plugin_id": "kubernetes"}), "status", "error")
	require.NoError(t, NewTelemetryBinding(svc).IngestFrontend(envelope(t, 0, rec)))

	require.Len(t, storedTrace(t, svc.Hub(), testTraceID), 1)
	require.NoError(t, svc.tracerProvider.ForceFlush(context.Background()))
	assert.Empty(t, uploaded.GetSpans(), "level local uploads nothing")
}

func TestIngestFrontendRejectsTheLegacyEnvelope(t *testing.T) {
	svc, _ := startHubService(t, Config{UserLevel: privacy.LevelLocal})
	binding := NewTelemetryBinding(svc)
	start := time.Now().Unix()
	for _, payload := range []string{
		fmt.Sprintf(`{"spans":[{"name":"frontend.startup","traceId":%q,"spanId":%q,"start":[%d,0],"end":[%d,1]}]}`,
			testTraceID, testSpanID, start, start),
		`{"logs":[{"message":"free text"}],"errors":[{"message":"boom","stack":"at x"}]}`,
		`{"v":2,"records":[]}`,
		`{"v":1}`,
		`not json`,
	} {
		require.ErrorIs(t, binding.IngestFrontend(payload), errFrontendEnvelope, payload)
	}
	assert.Equal(t, uint64(5), svc.Hub().Status().Rejected[rejectEnvelope])
	assert.Empty(t, storedTrace(t, svc.Hub(), testTraceID))
}

func TestIngestFrontendAtOffReturnsBeforeParsing(t *testing.T) {
	svc, _ := startHubService(t, Config{UserLevel: privacy.LevelOff})
	binding := NewTelemetryBinding(svc)
	require.NoError(t, binding.IngestFrontend("not json"))
	require.NoError(t, binding.IngestFrontend(strings.Repeat("x", maxFrontendEnvelope+1)))
	require.NoError(t, binding.IngestFrontend(envelope(t, 3, spanRecord("frontend.startup", nil))))
	st := svc.Hub().Status()
	assert.Empty(t, st.Rejected, "nothing was parsed")
	assert.Empty(t, st.Dropped)
}

func TestIngestFrontendFailsOnlyForUnusableEnvelopesAndBusy(t *testing.T) {
	svc, _ := startHubService(t, Config{UserLevel: privacy.LevelLocal})
	binding := NewTelemetryBinding(svc)
	require.ErrorIs(t, binding.IngestFrontend(strings.Repeat(" ", maxFrontendEnvelope+1)), errFrontendEnvelope)

	for range maxConcurrentFrontendIngest {
		binding.ingestSlots <- struct{}{}
	}
	require.ErrorIs(t, binding.IngestFrontend(envelope(t, 0)), errFrontendBusy)
	for range maxConcurrentFrontendIngest {
		<-binding.ingestSlots
	}
	require.NoError(t, binding.IngestFrontend(envelope(t, 0)))
}

func TestIngestFrontendRefusesBadRecordsWithoutFailingTheCall(t *testing.T) {
	svc, _ := startHubService(t, Config{UserLevel: privacy.LevelLocal})
	binding := NewTelemetryBinding(svc)
	good := spanRecord("frontend.resource.call", map[string]any{"operation": "get", "undeclared.key": "secret"})
	old := nowMs() - float64(48*time.Hour/time.Millisecond)
	payload := envelope(t, 7,
		good,
		spanRecord("not.declared", nil),
		spanRecord("exec.attach_session", nil), // a host span: the page may not send it
		spanRecord("frontend.navigation", map[string]any{"route_category": "admin"}),
		spanRecord("frontend.plugin.load", map[string]any{"retry": "two"}),
		spanRecord("frontend.plugin.load", map[string]any{"plugin_id": "Bad/ID"}),
		with(spanRecord("frontend.startup", nil), "traceId", "zz"),
		with(spanRecord("frontend.startup", nil), "startMs", old, "endMs", old+1),
		with(spanRecord("frontend.startup", nil), "endMs", nowMs()+float64(time.Hour/time.Millisecond)),
		with(spanRecord("frontend.startup", nil), "status", "maybe"),
		with(spanRecord("frontend.startup", nil), "startMs", "yesterday"),
		map[string]any{"kind": "log", "name": "x"},
	)
	require.NoError(t, binding.IngestFrontend(payload))

	st := svc.Hub().Status()
	assert.Equal(t, map[string]uint64{
		rejectAttributeDrop: 1,
		rejectUndeclared:    2,
		rejectEnum:          1,
		rejectType:          2,
		rejectIDs:           1,
		rejectTime:          2,
		rejectRecord:        2,
		rejectKind:          1,
	}, st.Rejected)
	assert.Equal(t, uint64(7), st.Dropped[hub.DropFrontendQueue], "the page's own drops are counted")

	stored := storedTrace(t, svc.Hub(), testTraceID)
	require.Len(t, stored, 1, "the valid record is kept")
	attrs := storedAttrs(stored[0])
	assert.Equal(t, "get", attrs["operation"])
	assert.NotContains(t, attrs, "undeclared.key", "an undeclared key is dropped, not stored")
}

func TestIngestFrontendChecksThePluginIDAgainstTheName(t *testing.T) {
	svc, _ := startHubService(t, Config{UserLevel: privacy.LevelLocal})
	rec := spanRecord("frontend.startup", map[string]any{"omniview.plugin.id": "kubernetes"})
	require.NoError(t, NewTelemetryBinding(svc).IngestFrontend(envelope(t, 0, rec)))
	assert.Equal(t, map[string]uint64{rejectPlugin: 1}, svc.Hub().Status().Rejected,
		"a record attributed to a plugin must carry that plugin's name")

	for name, want := range map[string]string{
		"plugin.kubernetes.render":      "",
		"plugin.other.render":           rejectPlugin,
		"plugin.kubernetes-evil.render": rejectPlugin,
		"plugin.kubernetes":             rejectPlugin,
		"frontend.startup":              rejectPlugin,
	} {
		r := frontendRecord{Name: name, Attrs: map[string]any{pluginIDKey: "kubernetes"}}
		assert.Equal(t, want, pluginCheck(&r), name)
	}
	unattributed := frontendRecord{Name: "plugin.other.render"}
	assert.Empty(t, pluginCheck(&unattributed), "the check applies only when the key is present")
	empty := frontendRecord{Name: "plugin..render", Attrs: map[string]any{pluginIDKey: ""}}
	assert.Equal(t, rejectPlugin, pluginCheck(&empty))
}

// allNames lets the page record every declared metric and event, so the tests can use the
// host's declarations before the page declares its own.
func allNames(registry.Signal, string) bool { return true }

func TestIngestFrontendRefusesHostMetricsAndEvents(t *testing.T) {
	svc, _ := startHubService(t, Config{UserLevel: privacy.LevelLocal})
	end := nowMs()
	require.NoError(t, NewTelemetryBinding(svc).IngestFrontend(envelope(t, 0,
		map[string]any{"kind": "event", "name": "page", "atMs": end, "attrs": map[string]any{"page": 2}},
		map[string]any{
			"kind": "metric", "name": "omniview.operation.calls", "instrument": "counter", "attrs": map[string]any{},
			"startMs": end - 5000, "endMs": end, "count": 2, "sum": 2,
		},
	)))
	assert.Equal(t, map[string]uint64{rejectUndeclared: 2}, svc.Hub().Status().Rejected,
		"a declared host metric or event is not the page's to record")

	for _, tc := range []struct {
		sig  registry.Signal
		name string
		want bool
	}{
		{registry.SignalMetric, "omniview.ui.frame.duration", true},
		{registry.SignalMetric, "omniview.binding.duration", true},
		{registry.SignalMetric, "omniview.telemetry.dropped", true},
		{registry.SignalMetric, "plugin.kubernetes.render.duration", false},
		{registry.SignalMetric, "omniview.operation.calls", false},
		{registry.SignalMetric, "omniview.telemetry.export.failures", false},
		{registry.SignalEvent, "ui.error", true},
		{registry.SignalEvent, "plugin.kubernetes.opened", false},
		{registry.SignalEvent, "page", false},
		{registry.SignalSpan, "ui.interaction", false},
	} {
		assert.Equal(t, tc.want, frontendPageName(tc.sig, tc.name), tc.name)
	}
}

func TestIngestFrontendWritesEventsAndMetricsToTheStore(t *testing.T) {
	svc, _ := startHubService(t, Config{UserLevel: privacy.LevelLocal})
	binding := NewTelemetryBinding(svc)
	binding.pageName = allNames
	end := nowMs()
	bounds := []float64{1, 2, 5, 10, 25, 50, 100, 250, 500, 1000, 2500, 5000, 10000, 30000}
	buckets := make([]float64, len(bounds)+1)
	buckets[3], buckets[4] = 2, 1
	require.NoError(t, binding.IngestFrontend(envelope(t, 0,
		map[string]any{"kind": "event", "name": "page", "atMs": end, "attrs": map[string]any{"page": 2, "items": 40}},
		map[string]any{"kind": "event", "name": "page", "atMs": end, "attrs": map[string]any{"page": 2.5}},
		map[string]any{
			"kind": "metric", "name": "omniview.plugin.load_duration", "instrument": "histogram", "attrs": map[string]any{},
			"startMs": end - 5000, "endMs": end, "count": 3, "sum": 42, "min": 8, "max": 20, "bounds": bounds, "buckets": buckets,
		},
		map[string]any{
			"kind": "metric", "name": "omniview.plugin.load_duration", "instrument": "histogram", "attrs": map[string]any{},
			"startMs": end - 5000, "endMs": end, "count": 4, "sum": 42, "bounds": bounds, "buckets": buckets,
		},
		map[string]any{
			"kind": "metric", "name": "omniview.plugin.load_duration", "instrument": "histogram", "attrs": map[string]any{},
			"startMs": end - 5000, "endMs": end, "count": 3, "sum": 42, "min": 20, "max": 8, "bounds": bounds, "buckets": buckets,
		},
		map[string]any{
			"kind": "metric", "name": "omniview.plugin.load_duration", "instrument": "histogram", "attrs": map[string]any{},
			"startMs": end - 5000, "endMs": end, "count": 0, "sum": 5, "bounds": bounds, "buckets": make([]float64, len(bounds)+1),
		},
		map[string]any{
			"kind": "metric", "name": "omniview.operation.calls", "instrument": "counter", "attrs": map[string]any{},
			"startMs": end - 5000, "endMs": end, "count": 2, "sum": 2,
		},
		map[string]any{
			"kind": "metric", "name": "omniview.operation.calls", "instrument": "histogram", "attrs": map[string]any{},
			"startMs": end - 5000, "endMs": end, "count": 2, "sum": 2,
		},
	)))
	h := svc.Hub()
	require.NoError(t, h.Flush(context.Background()))
	assert.Equal(t, map[string]uint64{rejectType: 1, rejectMetricShape: 4}, h.Status().Rejected,
		"a count that disagrees with the buckets, a minimum above the maximum, a sum on an empty histogram and the wrong instrument are refused")

	logs, err := h.Store().Logs(context.Background(), store.LogQuery{Event: "page", Service: "omniview.frontend"})
	require.NoError(t, err)
	require.Len(t, logs, 1)
	assert.Len(t, logs[0].Record.GetAttributes(), 2)

	hist, err := h.Store().Metrics(context.Background(), store.MetricQuery{Name: "omniview.plugin.load_duration"})
	require.NoError(t, err)
	require.Len(t, hist, 1)
	dp := hist[0].Metric.GetHistogram().GetDataPoints()
	require.Len(t, dp, 1)
	assert.Equal(t, uint64(3), dp[0].GetCount())
	counters, err := h.Store().Metrics(context.Background(), store.MetricQuery{Name: "omniview.operation.calls"})
	require.NoError(t, err)
	require.Len(t, counters, 1)
	assert.InDelta(t, 2.0, counters[0].Metric.GetSum().GetDataPoints()[0].GetAsDouble(), 0)
}

func TestIngestFrontendKeepsOneValuePerKey(t *testing.T) {
	svc, _ := startHubService(t, Config{UserLevel: privacy.LevelLocal})
	rec := with(spanRecord("frontend.resource.call", map[string]any{"operation": "get", "resource_type": "pods"}),
		"status", "error", "local", map[string]any{"resource_type": "example.com::v1::SecretThing"})
	require.NoError(t, NewTelemetryBinding(svc).IngestFrontend(envelope(t, 0, rec)))

	stored := storedTrace(t, svc.Hub(), testTraceID)
	require.Len(t, stored, 1)
	count := 0
	for _, kv := range stored[0].Span.GetAttributes() {
		if kv.GetKey() == "resource_type" {
			count++
			assert.Equal(t, "pods", kv.GetValue().GetStringValue(), "the attrs value stands")
		}
	}
	assert.Equal(t, 1, count, "a key sent in attrs and local is stored once")
	assert.Equal(t, uint64(1), svc.Hub().Status().Rejected[rejectLocalFieldDrop])
}

// TestIngestFrontendAcceptsTheLegacyExporterEnvelope feeds IngestFrontend the envelope the legacy
// shell's exporter (ui/features/telemetry/tracing.ts) sends. The fixture is written by that
// exporter's test; every runtime frontend.* span in it must reach the local store.
func TestIngestFrontendAcceptsTheLegacyExporterEnvelope(t *testing.T) {
	raw, err := os.ReadFile("testdata/legacy_exporter_envelope.json")
	require.NoError(t, err)
	var env struct {
		V       int              `json:"v"`
		Seq     int              `json:"seq"`
		Dropped int              `json:"dropped"`
		Records []map[string]any `json:"records"`
	}
	require.NoError(t, json.Unmarshal(raw, &env))
	require.NotEmpty(t, env.Records)

	end := nowMs()
	for i, r := range env.Records {
		r["traceId"] = testTraceID
		r["spanId"] = fmt.Sprintf("%016x", i+1)
		r["startMs"] = end - 5
		r["endMs"] = end
	}
	payload, err := json.Marshal(map[string]any{"v": env.V, "seq": env.Seq, "sentAtMs": end, "dropped": env.Dropped, "records": env.Records})
	require.NoError(t, err)

	svc, _ := startHubService(t, Config{UserLevel: privacy.LevelLocal})
	require.NoError(t, NewTelemetryBinding(svc).IngestFrontend(string(payload)))
	assert.Empty(t, svc.Hub().Status().Rejected, "the host accepts every record of the legacy envelope")
	assert.Len(t, storedTrace(t, svc.Hub(), testTraceID), len(env.Records))
}
