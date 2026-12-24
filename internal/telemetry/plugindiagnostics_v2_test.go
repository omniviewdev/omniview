package telemetry

import (
	"context"
	"fmt"
	"math"
	"net"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/attribute"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"

	hostdiagnostics "github.com/omniviewdev/omniview/internal/diagnostics"
	"github.com/omniviewdev/plugin-sdk/pkg/diagnostics"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/live"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/privacy"
	lc "github.com/omniviewdev/plugin-sdk/pkg/v1/lifecycle"
	lifecyclepb "github.com/omniviewdev/plugin-sdk/proto/v1/lifecycle"
)

// sdkPlugin is a real SDK lifecycle server behind an in-memory connection, so the host code
// under test reads what a plugin built with the SDK really sends.
type sdkPlugin struct {
	reg    *diagnostics.Registry
	health *telemetry.HealthTracker
	client *lc.Client
}

func newSDKPlugin(t *testing.T, id string) *sdkPlugin {
	t.Helper()
	p := &sdkPlugin{reg: diagnostics.NewRegistry(), health: telemetry.NewHealthTracker()}
	srv := &lc.Server{
		PluginID: id, StartUnixNano: p.reg.StartUnixNano(), Diagnostics: p.reg.SnapshotFor,
		Health: p.health, Telemetry: live.New(privacy.LevelAll),
	}
	lis := bufconn.Listen(1 << 16)
	grpcServer := grpc.NewServer()
	lifecyclepb.RegisterPluginLifecycleServer(grpcServer, srv)
	go func() { _ = grpcServer.Serve(lis) }()
	conn, err := grpc.NewClient("passthrough:///plugin",
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return lis.Dial() }))
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close(); grpcServer.Stop() })
	p.client = lc.NewClient(lifecyclepb.NewPluginLifecycleClient(conn))
	return p
}

// target is what the plugin manager builds for a running plugin, asking for maxSchema.
func (p *sdkPlugin) target(id string, maxSchema uint32) PluginDiagnosticsTarget {
	return PluginDiagnosticsTarget{
		PluginID: id, Generation: p,
		Fetch: func(ctx context.Context) (*lifecyclepb.GetDiagnosticsResponse, error) {
			return p.client.GetDiagnostics(ctx, maxSchema)
		},
		Health: p.client.HealthCheck,
	}
}

func sampledContext() (context.Context, trace.TraceID, trace.SpanID) {
	traceID := trace.TraceID{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16}
	spanID := trace.SpanID{8, 7, 6, 5, 4, 3, 2, 1}
	sc := trace.NewSpanContext(trace.SpanContextConfig{TraceID: traceID, SpanID: spanID, TraceFlags: trace.FlagsSampled})
	return trace.ContextWithSpanContext(context.Background(), sc), traceID, spanID
}

func collect(t *testing.T) map[string]metricdata.Metrics {
	t.Helper()
	reader := sdkmetric.NewManualReader(sdkmetric.WithProducer(pluginDiagnosticsProducer{}))
	mp := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	t.Cleanup(func() { _ = mp.Shutdown(context.Background()) })
	var data metricdata.ResourceMetrics
	require.NoError(t, reader.Collect(context.Background(), &data))
	byName := map[string]metricdata.Metrics{}
	for _, scope := range data.ScopeMetrics {
		for _, m := range scope.Metrics {
			byName[m.Name] = m
		}
	}
	return byName
}

func gaugePoints(t *testing.T, m metricdata.Metrics) []metricdata.DataPoint[float64] {
	t.Helper()
	gauge, ok := m.Data.(metricdata.Gauge[float64])
	require.True(t, ok, "%s is %T", m.Name, m.Data)
	return gauge.DataPoints
}

func attrValue(set attribute.Set, key string) string {
	v, _ := set.Value(attribute.Key(key))
	return v.AsString()
}

func TestSchema2ExponentialHistogramAndExemplarReachTheHostStoreAndExport(t *testing.T) {
	reset(t)
	plugin := newSDKPlugin(t, "kube")
	hist, err := plugin.reg.ExpHistogram("omniview.plugin.self.api.latency", "ms")
	require.NoError(t, err)
	ctx, traceID, spanID := sampledContext()
	hist.RecordContext(ctx, 12, diagnostics.Attr{Key: diagnostics.KeyKindClass, Value: "core"})
	hist.RecordContext(ctx, 40, diagnostics.Attr{Key: diagnostics.KeyKindClass, Value: "core"})
	hist.Observe(0, diagnostics.Attr{Key: diagnostics.KeyKindClass, Value: "core"})

	svc, err := hostdiagnostics.New(hostdiagnostics.Options{Directory: t.TempDir(), Interval: 10 * time.Millisecond})
	require.NoError(t, err)
	t.Cleanup(func() { _ = svc.Shutdown(context.Background()) })
	mp := sdkmetric.NewMeterProvider(sdkmetric.WithReader(sdkmetric.NewPeriodicReader(svc, sdkmetric.WithInterval(time.Hour), pluginDiagnosticsReaderOption())))
	t.Cleanup(func() { _ = mp.Shutdown(context.Background()) })

	pollPluginDiagnostics(context.Background(), []PluginDiagnosticsTarget{plugin.target("kube", PluginDiagnosticsSchema)})
	settle(t, "kube")
	require.Equal(t, DiagnosticsOK, statusOf(t, "kube"))

	// Export path: the exponential buckets and the exemplar leave as they came.
	got, ok := collect(t)["omniview.plugin.self.api.latency"]
	require.True(t, ok)
	exp, ok := got.Data.(metricdata.ExponentialHistogram[float64])
	require.True(t, ok, "%T", got.Data)
	require.Len(t, exp.DataPoints, 1)
	point := exp.DataPoints[0]
	require.Equal(t, uint64(3), point.Count)
	require.Equal(t, uint64(1), point.ZeroCount)
	require.InDelta(t, 52.0, point.Sum, 1e-9)
	require.NotEmpty(t, point.PositiveBucket.Counts)
	require.Equal(t, "kube", attrValue(point.Attributes, "plugin"))
	require.Equal(t, "core", attrValue(point.Attributes, "kind_class"))
	require.Len(t, point.Exemplars, 1)
	require.InDelta(t, 40.0, point.Exemplars[0].Value, 1e-9, "the slowest sampled observation")
	require.Equal(t, traceID[:], point.Exemplars[0].TraceID)
	require.Equal(t, spanID[:], point.Exemplars[0].SpanID)

	// Store path: the collector keeps the series, with the class key it allows.
	require.NoError(t, mp.ForceFlush(context.Background()))
	snap := svc.GetSnapshot()
	require.True(t, snap.Health.Complete, snap.Health.LastError)
	var stored *hostdiagnostics.Metric
	for i := range snap.Metrics {
		if snap.Metrics[i].Name == "omniview.plugin.self.api.latency" {
			stored = &snap.Metrics[i]
		}
	}
	require.NotNil(t, stored)
	require.Equal(t, "histogram", stored.Kind)
	require.Len(t, stored.Points, 1)
	require.Equal(t, uint64(3), stored.Points[0].Count)
	require.Equal(t, "core", stored.Points[0].Attributes["kind_class"])
}

func TestSchema1AndSchema2PluginsShareOneMetricName(t *testing.T) {
	reset(t)
	newer := newSDKPlugin(t, "newer")
	ctx, _, _ := sampledContext()
	hist2, err := newer.reg.ExpHistogram("omniview.plugin.self.api.latency", "ms")
	require.NoError(t, err)
	hist2.RecordContext(ctx, 10)
	hist2.RecordContext(ctx, 100)
	g, err := newer.reg.Gauge("omniview.plugin.self.queue.depth", "{item}")
	require.NoError(t, err)
	g.Set(4)
	// A plugin built before SDK 0.53 answers schema 1, which the SDK no longer serves: its reply is written out.
	older := &lifecyclepb.GetDiagnosticsResponse{
		SchemaVersion: legacyPluginDiagnosticsSchema, PluginId: "older", ProcessStartUnixNs: 1_000,
		Metrics: []*lifecyclepb.DiagMetric{{
			Name: "omniview.plugin.self.api.latency", Unit: "ms", Kind: lifecyclepb.DiagKind_DIAG_KIND_HISTOGRAM,
			Points: []*lifecyclepb.DiagPoint{{Count: 2, Sum: 110, Bounds: []float64{50}, BucketCounts: []uint64{1, 1}}},
		}},
	}
	// A schema 1 plugin keeps its explicit bounds; one with only schema 2 plugins keeps exponential buckets.
	pollPluginDiagnostics(context.Background(), []PluginDiagnosticsTarget{
		newer.target("newer", PluginDiagnosticsSchema),
		{PluginID: "older", Generation: 1, Fetch: func(context.Context) (*lifecyclepb.GetDiagnosticsResponse, error) { return older, nil }},
	})
	settle(t, "newer")
	settle(t, "older")
	require.Equal(t, DiagnosticsOK, statusOf(t, "newer"))
	require.Equal(t, DiagnosticsOK, statusOf(t, "older"))

	got := collect(t)
	hist, ok := got["omniview.plugin.self.api.latency"].Data.(metricdata.Histogram[float64])
	require.True(t, ok, "%T: one explicit series makes the name explicit", got["omniview.plugin.self.api.latency"].Data)
	require.Len(t, hist.DataPoints, 2)
	for _, p := range hist.DataPoints {
		require.Equal(t, uint64(2), p.Count)
		require.Len(t, p.BucketCounts, len(p.Bounds)+1)
		var total uint64
		for _, c := range p.BucketCounts {
			total += c
		}
		require.Equal(t, p.Count, total, attrValue(p.Attributes, "plugin"))
		if attrValue(p.Attributes, "plugin") == "newer" {
			require.Len(t, p.Exemplars, 1, "the schema 2 plugin keeps its exemplar")
		} else {
			require.Empty(t, p.Exemplars, "a schema 1 payload carries none")
		}
	}
	// Runtime slots come from the schema 2 plugin only.
	runtime, ok := got[diagnostics.RuntimeGoroutines].Data.(metricdata.Gauge[float64])
	require.True(t, ok)
	require.Len(t, runtime.DataPoints, 1)
	require.Equal(t, "newer", attrValue(runtime.DataPoints[0].Attributes, "plugin"))
	require.Contains(t, got, "omniview.plugin.self.queue.depth")
}

func TestOnlySchema2PluginsMakeANameExponential(t *testing.T) {
	reset(t)
	a, b := newSDKPlugin(t, "a"), newSDKPlugin(t, "b")
	for _, p := range []*sdkPlugin{a, b} {
		hist, err := p.reg.ExpHistogram("omniview.plugin.self.api.latency", "ms")
		require.NoError(t, err)
		hist.Observe(5)
	}
	pollPluginDiagnostics(context.Background(), []PluginDiagnosticsTarget{a.target("a", 2), b.target("b", 2)})
	settle(t, "a")
	settle(t, "b")
	exp, ok := collect(t)["omniview.plugin.self.api.latency"].Data.(metricdata.ExponentialHistogram[float64])
	require.True(t, ok)
	require.Len(t, exp.DataPoints, 2)
}

func TestSchema1PluginStillWorksOnAnOldPayload(t *testing.T) {
	reset(t)
	old := &lifecyclepb.GetDiagnosticsResponse{
		SchemaVersion: 1, PluginId: "old", ProcessStartUnixNs: 1_000,
		Metrics: []*lifecyclepb.DiagMetric{{
			Name: "omniview.plugin.self.cache.size", Unit: "By", Kind: lifecyclepb.DiagKind_DIAG_KIND_GAUGE,
			Points: []*lifecyclepb.DiagPoint{{Value: 7}},
		}},
	}
	pollPluginDiagnostics(context.Background(), []PluginDiagnosticsTarget{{
		PluginID: "old", Generation: 1,
		Fetch: func(context.Context) (*lifecyclepb.GetDiagnosticsResponse, error) { return old, nil },
	}})
	settle(t, "old")
	require.Equal(t, DiagnosticsOK, statusOf(t, "old"))
	gauge, ok := collect(t)["omniview.plugin.self.cache.size"].Data.(metricdata.Gauge[float64])
	require.True(t, ok)
	require.InDelta(t, 7.0, gauge.DataPoints[0].Value, 1e-9)
	require.NotContains(t, collect(t), PluginHealthMetric, "no health target, no readiness series")
}

func TestSchema1PayloadMayNotCarrySchema2Fields(t *testing.T) {
	exemplar := &lifecyclepb.DiagExemplar{TraceId: make([]byte, 16), SpanId: make([]byte, 8)}
	exemplar.TraceId[0], exemplar.SpanId[0] = 1, 1
	exemplar.TimeUnixNs = 5
	hist := func() *lifecyclepb.DiagPoint {
		return &lifecyclepb.DiagPoint{Count: 1, Sum: 1, Bounds: []float64{1}, BucketCounts: []uint64{1, 0}}
	}
	cases := map[string]*lifecyclepb.DiagPoint{
		"exemplar":    func() *lifecyclepb.DiagPoint { p := hist(); p.Exemplar = exemplar; return p }(),
		"exponential": {Count: 1, Sum: 1, Exp: &lifecyclepb.DiagExpHistogram{Scale: 3, Offset: 0, Counts: []uint64{1}}},
		"class key": func() *lifecyclepb.DiagPoint {
			p := hist()
			p.Attrs = []*lifecyclepb.DiagAttr{{Key: lifecyclepb.DiagKey_DIAG_KEY_KIND_CLASS, Value: "core"}}
			return p
		}(),
		"runtime named": nil,
	}
	for name, bad := range cases {
		reply := &lifecyclepb.GetDiagnosticsResponse{SchemaVersion: 1, PluginId: "old", ProcessStartUnixNs: 1}
		metric := &lifecyclepb.DiagMetric{Name: "omniview.plugin.self.lat", Unit: "ms", Kind: lifecyclepb.DiagKind_DIAG_KIND_HISTOGRAM, Points: []*lifecyclepb.DiagPoint{bad, hist()}}
		if bad == nil {
			metric = &lifecyclepb.DiagMetric{Name: diagnostics.RuntimeHeap, Unit: "By", Kind: lifecyclepb.DiagKind_DIAG_KIND_GAUGE, Points: []*lifecyclepb.DiagPoint{{Value: 1}}}
		}
		reply.Metrics = []*lifecyclepb.DiagMetric{metric}
		out, ok := validatePluginDiagnostics("old", reply)
		require.True(t, ok, name)
		if bad == nil {
			require.Empty(t, out.metrics, name)
		} else {
			require.Len(t, out.metrics[0].GetPoints(), 1, name)
		}
		require.True(t, out.truncated, name)
	}
}

func metrics(n int, prefix string) []*lifecyclepb.DiagMetric {
	out := make([]*lifecyclepb.DiagMetric, 0, n)
	for i := range n {
		out = append(out, &lifecyclepb.DiagMetric{
			Name: fmt.Sprintf("omniview.plugin.self.%s%02d", prefix, i), Unit: "{call}", Kind: lifecyclepb.DiagKind_DIAG_KIND_GAUGE,
			Points: []*lifecyclepb.DiagPoint{{Value: 1}},
		})
	}
	return out
}

func TestMetricBudgetIs24ForSchema1And32PlusRuntimeForSchema2(t *testing.T) {
	runtime := func() []*lifecyclepb.DiagMetric {
		var out []*lifecyclepb.DiagMetric
		for _, name := range []string{diagnostics.RuntimeGCPause, diagnostics.RuntimeGoroutines, diagnostics.RuntimeHeap, diagnostics.RuntimePrefix + "extra"} {
			out = append(out, &lifecyclepb.DiagMetric{Name: name, Unit: "1", Kind: lifecyclepb.DiagKind_DIAG_KIND_GAUGE, Points: []*lifecyclepb.DiagPoint{{Value: 1}}})
		}
		return out
	}
	v1, ok := validatePluginDiagnostics("p", &lifecyclepb.GetDiagnosticsResponse{
		SchemaVersion: 1, PluginId: "p", ProcessStartUnixNs: 1, Metrics: metrics(legacyPluginDiagnosticsMetrics+1, "m"),
	})
	require.True(t, ok)
	require.Len(t, v1.metrics, legacyPluginDiagnosticsMetrics)
	require.True(t, v1.truncated)

	exact, ok := validatePluginDiagnostics("p", &lifecyclepb.GetDiagnosticsResponse{
		SchemaVersion: 2, PluginId: "p", ProcessStartUnixNs: 1, Metrics: append(metrics(PluginDiagnosticsMetricBudget, "m"), runtime()[:3]...),
	})
	require.True(t, ok)
	require.Len(t, exact.metrics, PluginDiagnosticsMetricBudget+diagnostics.RuntimeSlots, "runtime slots are outside the budget")
	require.False(t, exact.truncated)

	over, ok := validatePluginDiagnostics("p", &lifecyclepb.GetDiagnosticsResponse{
		SchemaVersion: 2, PluginId: "p", ProcessStartUnixNs: 1, Metrics: append(metrics(PluginDiagnosticsMetricBudget+1, "m"), runtime()...),
	})
	require.True(t, ok)
	require.Len(t, over.metrics, PluginDiagnosticsMetricBudget+diagnostics.RuntimeSlots, "past the budget and past the runtime slots, metrics are left out")
	require.True(t, over.truncated)
}

func TestHostAsksTheBudgetItGrantsAndAPluginHonoursIt(t *testing.T) {
	plugin := newSDKPlugin(t, "kube")
	for i := range diagnostics.MaxGrantedMetrics {
		g, err := plugin.reg.Gauge(fmt.Sprintf("omniview.plugin.self.g%02d", i), "{item}")
		require.NoError(t, err)
		g.Set(1)
	}
	reply, err := plugin.client.GetDiagnostics(context.Background(), PluginDiagnosticsSchema)
	require.NoError(t, err)
	require.EqualValues(t, 2, reply.GetSchemaVersion())
	valid, ok := validatePluginDiagnostics("kube", reply)
	require.True(t, ok)
	// An unconfigured plugin serves the default budget, which is the budget the host grants.
	require.Len(t, valid.metrics, PluginDiagnosticsMetricBudget+diagnostics.RuntimeSlots)
	require.True(t, valid.truncated, "metrics over the budget are flagged, never silently dropped")
}

func TestDegradedPluginShowsStateAndOnlyClassCodedReasons(t *testing.T) {
	reset(t)
	plugin := newSDKPlugin(t, "kube")
	plugin.health.SetReady()
	plugin.health.Degrade(telemetry.HealthAuthFailed, telemetry.HealthScopeConnection)
	plugin.health.Degrade(telemetry.HealthAuthFailed, telemetry.HealthScopePlugin)
	plugin.health.Degrade(telemetry.HealthSyncBacklog, telemetry.HealthScopePlugin)
	healthy := newSDKPlugin(t, "aws")
	healthy.health.SetReady()

	pollPluginDiagnostics(context.Background(), []PluginDiagnosticsTarget{plugin.target("kube", 2), healthy.target("aws", 2)})
	settle(t, "kube")
	settle(t, "aws")

	got := collect(t)
	states := map[string]string{}
	for _, p := range gaugePoints(t, got[PluginHealthMetric]) {
		require.InDelta(t, 1.0, p.Value, 1e-9)
		require.Len(t, p.Attributes.ToSlice(), 2, "plugin and state only")
		states[attrValue(p.Attributes, "plugin")] = attrValue(p.Attributes, "state")
	}
	require.Equal(t, map[string]string{"kube": "degraded", "aws": "ready"}, states)

	reasons := map[string]float64{}
	for _, p := range gaugePoints(t, got[PluginHealthReasonsMetric]) {
		require.Equal(t, "kube", attrValue(p.Attributes, "plugin"), "a ready plugin has no reasons")
		reasons[attrValue(p.Attributes, "reason")] = p.Value
	}
	require.Equal(t, map[string]float64{"auth_failed": 2, "sync_backlog": 1}, reasons, "scopes add up; no connection is named")

	// Recovery moves the series back to ready, with no reasons left.
	for _, r := range []struct {
		code  telemetry.HealthCode
		scope telemetry.HealthScope
	}{
		{telemetry.HealthAuthFailed, telemetry.HealthScopeConnection},
		{telemetry.HealthAuthFailed, telemetry.HealthScopePlugin},
		{telemetry.HealthSyncBacklog, telemetry.HealthScopePlugin},
	} {
		plugin.health.Recover(r.code, r.scope)
	}
	pollPluginDiagnostics(context.Background(), []PluginDiagnosticsTarget{plugin.target("kube", 2), healthy.target("aws", 2)})
	settle(t, "kube")
	require.Eventually(t, func() bool {
		for _, p := range gaugePoints(t, collect(t)[PluginHealthMetric]) {
			if attrValue(p.Attributes, "plugin") == "kube" {
				return attrValue(p.Attributes, "state") == "ready"
			}
		}
		return false
	}, 2*time.Second, 10*time.Millisecond)
	require.NotContains(t, collect(t), PluginHealthReasonsMetric)
}

func TestFailingPluginAndUnknownReasonCode(t *testing.T) {
	reply := &lifecyclepb.HealthCheckResponse{
		Readiness: lifecyclepb.HealthReadiness_HEALTH_READINESS_FAILING,
		Reasons: []*lifecyclepb.DegradedReason{
			{Code: lifecyclepb.DegradedReasonCode(99), Count: 3}, // a code from a newer SDK
			{Code: lifecyclepb.DegradedReasonCode_DEGRADED_REASON_CODE_QUOTA_EXCEEDED, Count: 1},
		},
	}
	got := validatePluginHealth(reply)
	require.Equal(t, "failing", got.state)
	require.Equal(t, []healthReason{{code: "other", count: 3}, {code: "quota_exceeded", count: 1}}, got.reasons)

	// Reasons of a ready plugin are ignored, and an unreported or unknown readiness is absent.
	reply.Readiness = lifecyclepb.HealthReadiness_HEALTH_READINESS_READY
	require.Empty(t, validatePluginHealth(reply).reasons)
	reply.Readiness = lifecyclepb.HealthReadiness_HEALTH_READINESS_UNSPECIFIED
	require.Nil(t, validatePluginHealth(reply))
	reply.Readiness = lifecyclepb.HealthReadiness(42)
	require.Nil(t, validatePluginHealth(reply))
}

func TestPluginWithoutDiagnosticsStillReportsReadiness(t *testing.T) {
	reset(t)
	calls := 0
	target := PluginDiagnosticsTarget{
		PluginID: "old", Generation: 1,
		Fetch: func(context.Context) (*lifecyclepb.GetDiagnosticsResponse, error) {
			calls++
			return nil, status.Error(codes.Unimplemented, "no diagnostics")
		},
		Health: func(context.Context) (*lifecyclepb.HealthCheckResponse, error) {
			return &lifecyclepb.HealthCheckResponse{Status: lifecyclepb.ServingStatus_SERVING_STATUS_SERVING, Readiness: lifecyclepb.HealthReadiness_HEALTH_READINESS_STARTING}, nil
		},
	}
	for range 3 {
		pollPluginDiagnostics(context.Background(), []PluginDiagnosticsTarget{target})
		settle(t, "old")
	}
	require.Equal(t, 1, calls, "unsupported diagnostics are asked once")
	require.Equal(t, DiagnosticsUnsupported, statusOf(t, "old"))
	points := gaugePoints(t, collect(t)[PluginHealthMetric])
	require.Len(t, points, 1)
	require.Equal(t, "starting", attrValue(points[0].Attributes, "state"))
}

func TestPluginThatReportsNoReadinessHasNoHealthSeries(t *testing.T) {
	reset(t)
	pollPluginDiagnostics(context.Background(), []PluginDiagnosticsTarget{{
		PluginID: "old", Generation: 1,
		Fetch: func(context.Context) (*lifecyclepb.GetDiagnosticsResponse, error) {
			return nil, status.Error(codes.Unimplemented, "no diagnostics")
		},
		// A plugin built before SDK 0.53 serves SERVING with no readiness.
		Health: func(context.Context) (*lifecyclepb.HealthCheckResponse, error) {
			return &lifecyclepb.HealthCheckResponse{Status: lifecyclepb.ServingStatus_SERVING_STATUS_SERVING}, nil
		},
	}})
	settle(t, "old")
	require.NotContains(t, collect(t), PluginHealthMetric)
}

// Two halvings take 61 buckets at scale -4 to 16 buckets at scale -6, and the top edge from 2^992 to
// 2^1024, which is +Inf. The collector refuses a whole collection with a non-finite bound, so the
// point is dropped at validation and the other series of the plugin stay.
func TestExponentialPointWhoseExplicitFormOverflowsIsDropped(t *testing.T) {
	wide := &lifecyclepb.DiagPoint{Count: 61, Sum: 1, Exp: &lifecyclepb.DiagExpHistogram{Scale: -4, Offset: 0, Counts: make([]uint64, 61)}}
	for i := range wide.GetExp().GetCounts() {
		wide.GetExp().GetCounts()[i] = 1
	}
	fits := &lifecyclepb.DiagPoint{
		Attrs: []*lifecyclepb.DiagAttr{{Key: lifecyclepb.DiagKey_DIAG_KEY_OPERATION, Value: "get"}},
		Count: 3, Sum: 1, Exp: &lifecyclepb.DiagExpHistogram{Scale: -4, Offset: 0, Counts: []uint64{1, 1, 1}},
	}
	reply := &lifecyclepb.GetDiagnosticsResponse{
		SchemaVersion: 2, PluginId: "kube", ProcessStartUnixNs: 1,
		Metrics: []*lifecyclepb.DiagMetric{{
			Name: "omniview.plugin.self.lat", Unit: "ms", Kind: lifecyclepb.DiagKind_DIAG_KIND_HISTOGRAM,
			Points: []*lifecyclepb.DiagPoint{wide, fits},
		}},
	}
	out, ok := validatePluginDiagnostics("kube", reply)
	require.True(t, ok)
	require.Len(t, out.metrics[0].GetPoints(), 1)
	require.Equal(t, "get", out.metrics[0].GetPoints()[0].GetAttrs()[0].GetValue())
	require.True(t, out.truncated)
	bounds, _ := explicitBuckets(fits.GetExp())
	for _, b := range bounds {
		require.False(t, math.IsInf(b, 0))
	}
}
