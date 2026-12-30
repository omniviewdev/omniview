package telemetry

import (
	"context"
	"maps"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"

	"github.com/omniviewdev/omniview/internal/telemetry/hub/store"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/privacy"
)

func ptr[T any](v T) *T { return &v }

// loadedPlugins stands in for the plugin manager: the specs of the running plugins.
type loadedPlugins struct {
	mu    sync.Mutex
	specs map[string]*config.UITelemetrySpec
}

func (l *loadedPlugins) set(id string, spec *config.UITelemetrySpec) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if spec == nil {
		delete(l.specs, id)
		return
	}
	l.specs[id] = spec
}

func (l *loadedPlugins) source(id string) *config.UITelemetrySpec {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.specs[id]
}

func widgetSpec() *config.UITelemetrySpec {
	kind := config.UIAttributeSpec{Key: "plugin.kind", Type: config.UIAttributeEnum, Values: []string{"grid", "list"}}
	count := config.UIAttributeSpec{Key: "plugin.rows", Type: config.UIAttributeInt, Min: ptr(int64(0)), Max: ptr(int64(100))}
	cached := config.UIAttributeSpec{Key: "plugin.cached", Type: config.UIAttributeBool}
	return &config.UITelemetrySpec{
		Spans:  []config.UISpanSpec{{Name: "render", Attributes: []config.UIAttributeSpec{kind, count, cached}}},
		Events: []config.UIEventSpec{{Name: "opened", Attributes: []config.UIAttributeSpec{kind}}},
		Metrics: []config.UIMetricSpec{
			{Name: "clicks", Instrument: config.UIInstrumentCounter, Attributes: []config.UIAttributeSpec{kind}},
			{Name: "latency", Instrument: config.UIInstrumentHistogram, Unit: "ms"},
			{Name: "payload", Instrument: config.UIInstrumentHistogram, Unit: "By", Bounds: []float64{10, 100}},
		},
	}
}

func pluginBinding(t *testing.T, cfg Config) (*TelemetryBinding, *Service, *loadedPlugins, interface{ GetSpans() []string }) {
	t.Helper()
	svc, uploaded := startHubService(t, cfg)
	binding := NewTelemetryBinding(svc)
	loaded := &loadedPlugins{specs: map[string]*config.UITelemetrySpec{}}
	WirePluginUITelemetry(binding, loaded.source)
	return binding, svc, loaded, spanNames{uploaded: func() []string {
		var names []string
		for _, s := range uploaded.GetSpans() {
			names = append(names, s.Name)
		}
		return names
	}}
}

type spanNames struct{ uploaded func() []string }

func (s spanNames) GetSpans() []string { return s.uploaded() }

func pluginSpan(name string, attrs map[string]any) map[string]any {
	return with(spanRecord(name, attrs), "status", "error")
}

func pluginEvent(name string, attrs map[string]any) map[string]any {
	return map[string]any{"kind": "event", "name": name, "atMs": nowMs(), "attrs": attrs}
}

func pluginCounter(name string, attrs map[string]any) map[string]any {
	end := nowMs()
	return map[string]any{
		"kind": "metric", "name": name, "instrument": "counter", "attrs": attrs,
		"startMs": end - 5000, "endMs": end, "count": 3, "sum": 3,
	}
}

func pluginHistogram(name string, attrs map[string]any, bounds []float64) map[string]any {
	end := nowMs()
	buckets := make([]float64, len(bounds)+1)
	buckets[1] = 2
	return map[string]any{
		"kind": "metric", "name": name, "instrument": "histogram", "attrs": attrs,
		"startMs": end - 5000, "endMs": end, "count": 2, "sum": 7, "bounds": bounds, "buckets": buckets,
	}
}

func rejectedNow(svc *Service) map[string]uint64 { return maps.Clone(svc.Hub().Status().Rejected) }

func TestIngestFrontendAcceptsWhatALoadedPluginDeclares(t *testing.T) {
	binding, svc, loaded, uploaded := pluginBinding(t, uploadingConfig())
	loaded.set("widgets", widgetSpec())
	own := map[string]any{pluginIDKey: "widgets"}
	withAttrs := func(kv map[string]any) map[string]any {
		out := map[string]any{pluginIDKey: "widgets"}
		maps.Copy(out, kv)
		return out
	}
	msBounds := []float64{1, 2, 5, 10, 25, 50, 100, 250, 500, 1000, 2500, 5000, 10000, 30000}

	require.NoError(t, binding.IngestFrontend(envelope(t, 0,
		pluginSpan("plugin.widgets.render", withAttrs(map[string]any{"plugin.kind": "grid", "plugin.rows": 100, "plugin.cached": true})),
		pluginEvent("plugin.widgets.opened", withAttrs(map[string]any{"plugin.kind": "list"})),
		pluginCounter("plugin.widgets.clicks", withAttrs(map[string]any{"plugin.kind": "grid"})),
		pluginHistogram("plugin.widgets.latency", own, msBounds),
		pluginHistogram("plugin.widgets.payload", own, []float64{10, 100}),
	)))
	h := svc.Hub()
	require.NoError(t, h.Flush(context.Background()))
	assert.Empty(t, h.Status().Rejected)

	stored := storedTrace(t, h, testTraceID)
	require.Len(t, stored, 1)
	attrs := map[string]*commonpb.AnyValue{}
	for _, kv := range stored[0].Span.GetAttributes() {
		attrs[kv.GetKey()] = kv.GetValue()
	}
	assert.Equal(t, "widgets", attrs[pluginIDKey].GetStringValue())
	assert.Equal(t, "grid", attrs["plugin.kind"].GetStringValue())
	assert.Equal(t, int64(100), attrs["plugin.rows"].GetIntValue())
	assert.True(t, attrs["plugin.cached"].GetBoolValue())

	logs, err := h.Store().Logs(context.Background(), store.LogQuery{Event: "plugin.widgets.opened", Service: "omniview.frontend"})
	require.NoError(t, err)
	require.Len(t, logs, 1)
	assert.Len(t, logs[0].Record.GetAttributes(), 2, "the stamped id and the declared attribute")

	for name, unit := range map[string]string{"plugin.widgets.latency": "ms", "plugin.widgets.payload": "By"} {
		hist, merr := h.Store().Metrics(context.Background(), store.MetricQuery{Name: name})
		require.NoError(t, merr, name)
		require.Len(t, hist, 1, name)
		assert.Equal(t, unit, hist[0].Metric.GetUnit(), name)
		assert.Equal(t, uint64(2), hist[0].Metric.GetHistogram().GetDataPoints()[0].GetCount(), name)
	}
	sum, err := h.Store().Metrics(context.Background(), store.MetricQuery{Name: "plugin.widgets.clicks"})
	require.NoError(t, err)
	require.Len(t, sum, 1)
	assert.Equal(t, "1", sum[0].Metric.GetUnit(), "a metric that declares no unit counts in 1")

	require.NoError(t, svc.tracerProvider.ForceFlush(context.Background()))
	assert.Empty(t, uploaded.GetSpans(), "a plugin's span stays local: the registry does not declare its name")
}

func TestIngestFrontendRefusesWhatAPluginDoesNotDeclare(t *testing.T) {
	binding, svc, loaded, _ := pluginBinding(t, Config{UserLevel: privacy.LevelLocal})
	loaded.set("widgets", widgetSpec())
	loaded.set("victim", widgetSpec())
	own := map[string]any{pluginIDKey: "widgets"}
	msBounds := []float64{1, 2, 5, 10, 25, 50, 100, 250, 500, 1000, 2500, 5000, 10000, 30000}

	for name, tc := range map[string]struct {
		record map[string]any
		reason string
	}{
		"undeclared span":      {pluginSpan("plugin.widgets.other", own), rejectUndeclared},
		"an event as a span":   {pluginSpan("plugin.widgets.opened", own), rejectUndeclared},
		"a span as an event":   {pluginEvent("plugin.widgets.render", own), rejectUndeclared},
		"unknown plugin":       {pluginEvent("plugin.nobody.opened", map[string]any{pluginIDKey: "nobody"}), rejectUndeclared},
		"host name":            {pluginEvent("omniview.plugin.widgets.opened", own), rejectUndeclared},
		"enum not a member":    {pluginSpan("plugin.widgets.render", map[string]any{pluginIDKey: "widgets", "plugin.kind": "tree"}), rejectEnum},
		"int above range":      {pluginSpan("plugin.widgets.render", map[string]any{pluginIDKey: "widgets", "plugin.rows": 101}), rejectType},
		"int below range":      {pluginSpan("plugin.widgets.render", map[string]any{pluginIDKey: "widgets", "plugin.rows": -1}), rejectType},
		"fractional int":       {pluginSpan("plugin.widgets.render", map[string]any{pluginIDKey: "widgets", "plugin.rows": 1.5}), rejectType},
		"bool as string":       {pluginSpan("plugin.widgets.render", map[string]any{pluginIDKey: "widgets", "plugin.cached": "yes"}), rejectType},
		"undeclared attribute": {pluginSpan("plugin.widgets.render", map[string]any{pluginIDKey: "widgets", "plugin.extra": "x"}), rejectUndeclared},
		"host attribute":       {pluginSpan("plugin.widgets.render", map[string]any{pluginIDKey: "widgets", "operation": "get"}), rejectUndeclared},
		"other plugin's id":    {pluginSpan("plugin.victim.render", own), rejectPlugin},
		"spoofed id":           {pluginEvent("plugin.widgets.opened", map[string]any{pluginIDKey: "victim"}), rejectPlugin},
		"no id":                {pluginEvent("plugin.widgets.opened", map[string]any{}), rejectPlugin},
		"counter as histogram": {pluginHistogram("plugin.widgets.clicks", own, msBounds), rejectMetricShape},
		"foreign bounds":       {pluginHistogram("plugin.widgets.latency", own, []float64{1, 2, 3}), rejectMetricShape},
		"unit bounds for a declared set": {pluginHistogram("plugin.widgets.payload", own, []float64{
			256, 1024, 4096, 16384, 65536, 262144, 1048576, 4194304, 16777216, 67108864}), rejectMetricShape},
	} {
		before := rejectedNow(svc)
		require.NoError(t, binding.IngestFrontend(envelope(t, 0, tc.record)), name)
		after := rejectedNow(svc)
		assert.Equal(t, before[tc.reason]+1, after[tc.reason], name)
		var total uint64
		for _, n := range after {
			total += n
		}
		var was uint64
		for _, n := range before {
			was += n
		}
		assert.Equal(t, was+1, total, "%s: counted once, under one reason", name)
	}

	require.NoError(t, svc.Hub().Flush(context.Background()))
	stored, err := svc.Hub().Store().Trace(context.Background(), testTraceID)
	require.NoError(t, err)
	assert.Empty(t, stored, "no refused span reaches the store")
}

func TestIngestFrontendFollowsThePluginLifecycle(t *testing.T) {
	binding, svc, loaded, _ := pluginBinding(t, Config{UserLevel: privacy.LevelLocal})
	own := map[string]any{pluginIDKey: "widgets"}
	opened := func() map[string]any { return pluginEvent("plugin.widgets.opened", own) }
	ingest := func(rec map[string]any) {
		t.Helper()
		require.NoError(t, binding.IngestFrontend(envelope(t, 0, rec)))
	}
	stored := func() int {
		t.Helper()
		require.NoError(t, svc.Hub().Flush(context.Background()))
		logs, err := svc.Hub().Store().Logs(context.Background(), store.LogQuery{Event: "plugin.widgets.opened", Service: "omniview.frontend"})
		require.NoError(t, err)
		return len(logs)
	}

	ingest(opened())
	assert.Zero(t, stored(), "a plugin that is not loaded declares nothing")
	assert.Equal(t, uint64(1), rejectedNow(svc)[rejectUndeclared])

	loaded.set("widgets", widgetSpec())
	ingest(opened())
	assert.Equal(t, 1, stored())

	// A reload reads the manifest again: the new block replaces the old.
	reloaded := widgetSpec()
	reloaded.Events = nil
	loaded.set("widgets", reloaded)
	ingest(opened())
	assert.Equal(t, 1, stored(), "an event the reloaded manifest dropped is refused")
	assert.Equal(t, uint64(2), rejectedNow(svc)[rejectUndeclared])
	ingest(pluginSpan("plugin.widgets.render", own))
	require.NoError(t, svc.Hub().Flush(context.Background()))
	spans, err := svc.Hub().Store().Trace(context.Background(), testTraceID)
	require.NoError(t, err)
	assert.Len(t, spans, 1, "what the reloaded manifest still declares is accepted")

	loaded.set("widgets", nil)
	ingest(opened())
	ingest(pluginSpan("plugin.widgets.render", own))
	assert.Equal(t, 1, stored(), "after the unload nothing of the plugin is accepted")
	assert.Equal(t, uint64(4), rejectedNow(svc)[rejectUndeclared])
}

func TestIngestFrontendRefusesPluginNamesUntilTheHostWiresPlugins(t *testing.T) {
	svc, _ := startHubService(t, Config{UserLevel: privacy.LevelLocal})
	require.NoError(t, NewTelemetryBinding(svc).IngestFrontend(envelope(t, 0,
		pluginEvent("plugin.widgets.opened", map[string]any{pluginIDKey: "widgets"}))))
	assert.Equal(t, map[string]uint64{rejectUndeclared: 1}, svc.Hub().Status().Rejected)
}
