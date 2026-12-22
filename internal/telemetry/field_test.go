package telemetry

import (
	"compress/gzip"
	"context"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	oteltrace "go.opentelemetry.io/otel/trace"
	collogpb "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	colmetricpb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	metricspb "go.opentelemetry.io/proto/otlp/metrics/v1"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	"github.com/omniviewdev/omniview/internal/telemetry/sent"
	"github.com/omniviewdev/omniview/telemetry/gen/go/telemetrykeys"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/privacy"
)

func TestFieldDestination(t *testing.T) {
	all := DefaultConfig(false).WithSettings(map[string]any{"level": "all"})
	require.Equal(t, privacy.LevelAll, fieldLevel(all))
	require.Equal(t, privacy.LevelError, fieldLevel(all.WithInputs(LevelInputs{Remote: privacy.LevelError})))
	for name, cfg := range map[string]Config{
		"fresh":                DefaultConfig(false),
		"off":                  all.WithSettings(map[string]any{"level": "off"}),
		"crash":                all.WithSettings(map[string]any{"level": "crash"}),
		"local collector":      all.WithSettings(map[string]any{"endpoint": "localhost:4318"}),
		"custom collector":     all.WithSettings(map[string]any{"endpoint": "https://collector.invalid"}),
		"policy collector":     all.WithInputs(LevelInputs{Policy: &Policy{Endpoint: "https://internal.invalid"}}),
		"policy error":         all.WithInputs(LevelInputs{PolicyWarning: PolicyWarningText}),
		"policy cannot opt in": DefaultConfig(false).WithInputs(LevelInputs{Policy: &Policy{Level: privacy.LevelAll, LockLevel: true}}),
		"environment":          all.WithInputs(LevelInputs{Getenv: envOf(map[string]string{"OMNIVIEW_TELEMETRY": "off"})}),
	} {
		t.Run(name, func(t *testing.T) { require.Equal(t, privacy.LevelOff, fieldLevel(cfg)) })
	}
}

func fieldReceiver(registrations *atomic.Int32, bodies chan<- []byte) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/register" {
			registrations.Add(1)
			var req map[string]string
			if json.NewDecoder(r.Body).Decode(&req) != nil || req["install_id"] == "" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"install_id": req["install_id"], "token": "fixture", "expires_at": time.Now().Add(30 * 24 * time.Hour), "refresh_after": time.Now().Add(15 * 24 * time.Hour)})
			return
		}
		if r.Header.Get("Authorization") != "Bearer fixture" || r.Header.Get("Content-Encoding") != "gzip" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		z, err := gzip.NewReader(r.Body)
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		defer z.Close()
		data, err := io.ReadAll(z)
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		switch r.URL.Path {
		case "/v1/otlp/metrics":
			bodies <- data
		case "/v1/otlp/logs", "/v1/otlp/traces":
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
}

func sessionDelta(t *testing.T, req *colmetricpb.ExportMetricsServiceRequest) int64 {
	t.Helper()
	var total int64
	for _, rs := range req.GetResourceMetrics() {
		for _, sm := range rs.GetScopeMetrics() {
			for _, m := range sm.GetMetrics() {
				if m.GetName() != "omniview.session.count" {
					continue
				}
				require.Equal(t, metricspb.AggregationTemporality_AGGREGATION_TEMPORALITY_DELTA, m.GetSum().GetAggregationTemporality())
				for _, p := range m.GetSum().GetDataPoints() {
					total += p.GetAsInt()
				}
			}
		}
	}
	return total
}

func TestFieldFrontendMetrics(t *testing.T) {
	ctx := context.Background()
	bodies := make(chan []byte, 8)
	server := fieldReceiver(new(atomic.Int32), bodies)
	t.Cleanup(server.Close)
	t.Cleanup(resetGlobalOTel)
	cfg := DefaultConfig(false)
	cfg.UserLevel = privacy.LevelError
	svc := New(cfg, "1.2.3", "abc", "2026-12-21", true, t.TempDir())
	svc.SetHubDir(t.TempDir())
	svc.SetFieldGateway(server.URL)
	require.NoError(t, svc.Init(ctx))
	t.Cleanup(func() { require.NoError(t, svc.Shutdown(ctx)) })
	binding := NewTelemetryBinding(svc)
	loaded := &loadedPlugins{specs: map[string]*config.UITelemetrySpec{}}
	loaded.set("widgets", widgetSpec())
	WirePluginUITelemetry(binding, loaded.source)
	query := pluginCounter(telemetrykeys.MetricUIQueryFailure, nil)
	require.NoError(t, binding.IngestFrontend(envelope(t, 0, query)))
	require.Zero(t, svc.field.active.Load().queue.Stats().Enqueued)

	cfg.UserLevel = privacy.LevelAll
	require.NoError(t, svc.ApplyConfig(ctx, cfg))
	dst := svc.field.active.Load()
	start := float64(dst.since.UnixMilli() + 1)
	end := start + 100
	query["endMs"] = end // Straddles consent: no part of this delta may leave.
	plugin := pluginCounter("plugin.widgets.clicks", map[string]any{pluginIDKey: "widgets"})
	plugin["startMs"], plugin["endMs"] = start, end
	counter := pluginCounter(telemetrykeys.MetricUILongFrameCount, nil)
	counter["startMs"], counter["endMs"] = start, end
	tagged := pluginCounter(telemetrykeys.MetricUIErrorCount, map[string]any{string(telemetrykeys.AttrPluginIDSnake): "widgets"})
	tagged["startMs"], tagged["endMs"] = start, end
	records := []map[string]any{query, plugin, tagged, counter}
	bounds := map[string][]float64{
		telemetrykeys.MetricBindingDuration:      telemetrykeys.MetricBindingDurationBuckets,
		telemetrykeys.MetricUIFrameDuration:      telemetrykeys.MetricUIFrameDurationBuckets,
		telemetrykeys.MetricUIInteractionLatency: telemetrykeys.MetricUIInteractionLatencyBuckets,
	}
	for name, edges := range bounds {
		point := pluginHistogram(name, nil, edges)
		point["startMs"], point["endMs"] = start, end
		point["min"], point["max"], point["sum"] = edges[1], edges[1], 2*edges[1]
		point["exemplar"] = map[string]any{"traceId": testTraceID, "spanId": testSpanID, "value": edges[1], "atMs": end}
		records = append(records, point)
	}
	require.NoError(t, binding.IngestFrontend(envelope(t, 0, records...)))
	require.Empty(t, svc.Hub().Status().Rejected)
	require.EqualValues(t, 1, dst.queue.Stats().Enqueued)
	select {
	case raw := <-bodies:
		var req colmetricpb.ExportMetricsServiceRequest
		require.NoError(t, proto.Unmarshal(raw, &req))
		require.Len(t, req.GetResourceMetrics(), 1)
		scopes := req.GetResourceMetrics()[0].GetScopeMetrics()
		require.Len(t, scopes, 1)
		got := map[string]*metricspb.Metric{}
		for _, m := range scopes[0].GetMetrics() {
			got[m.GetName()] = m
		}
		require.Len(t, got, 4)
		sum := got[telemetrykeys.MetricUILongFrameCount].GetSum()
		require.Len(t, sum.GetDataPoints(), 1)
		require.InDelta(t, 3.0, sum.GetDataPoints()[0].GetAsDouble(), 0)
		for name, edges := range bounds {
			h := got[name].GetHistogram()
			require.Equal(t, metricspb.AggregationTemporality_AGGREGATION_TEMPORALITY_DELTA, h.GetAggregationTemporality())
			require.Len(t, h.GetDataPoints(), 1)
			p := h.GetDataPoints()[0]
			require.Equal(t, edges, p.GetExplicitBounds())
			require.EqualValues(t, 2, p.GetBucketCounts()[1])
			require.EqualValues(t, 2, p.GetCount())
			require.InDelta(t, 2*edges[1], p.GetSum(), 0)
			require.InDelta(t, edges[1], p.GetMin(), 0)
			require.InDelta(t, edges[1], p.GetMax(), 0)
			require.Len(t, p.GetExemplars(), 1)
			ex := p.GetExemplars()[0]
			tid, _ := oteltrace.TraceIDFromHex(testTraceID)
			sid, _ := oteltrace.SpanIDFromHex(testSpanID)
			require.Equal(t, tid[:], ex.GetTraceId())
			require.Equal(t, sid[:], ex.GetSpanId())
			require.InDelta(t, edges[1], ex.GetAsDouble(), 0)
			require.Len(t, ex.GetFilteredAttributes(), 1)
			require.Equal(t, "traceID", ex.GetFilteredAttributes()[0].GetKey())
			require.Equal(t, tid.String(), ex.GetFilteredAttributes()[0].GetValue().GetStringValue())
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no frontend metrics reached the gateway")
	}
}

func TestFieldStallCorrelation(t *testing.T) {
	ctx := t.Context()
	server := fieldReceiver(new(atomic.Int32), make(chan []byte, 8))
	t.Cleanup(server.Close)
	t.Cleanup(resetGlobalOTel)
	cfg := DefaultConfig(false)
	svc := New(cfg, "1.2.3", "abc", "2026-12-21", false, t.TempDir())
	svc.SetFieldGateway(server.URL)
	svc.SetHubDir(t.TempDir())
	require.NoError(t, svc.Init(ctx))
	t.Cleanup(func() { require.NoError(t, svc.Shutdown(context.Background())) })
	tracer := otel.Tracer("github.com/omniviewdev/omniview/internal/telemetry/stall")
	_, before := tracer.Start(ctx, telemetrykeys.SpanAppStall)
	cfg.UserLevel = privacy.LevelAll
	require.NoError(t, svc.ApplyConfig(ctx, cfg))
	before.End(oteltrace.WithTimestamp(time.Now().Add(time.Second)))
	_, stall := tracer.Start(ctx, telemetrykeys.SpanAppStall, oteltrace.WithAttributes(telemetrykeys.AttrFlightSnapshotRef.String("private-path")))
	stall.End(oteltrace.WithTimestamp(time.Now().Add(time.Second)))
	require.NoError(t, svc.Hub().Flush(ctx))
	require.Eventually(t, func() bool { return svc.field.active.Load().queue.Stats().Sent >= 2 }, 3*time.Second, 10*time.Millisecond)
	entries, err := sent.Read(svc.SentLedger().Dir(), sent.Query{}, 20)
	require.NoError(t, err)
	var logged, traced bool
	for _, entry := range entries {
		switch entry.Signal {
		case sent.SignalLogs:
			var req collogpb.ExportLogsServiceRequest
			require.NoError(t, protojson.Unmarshal(entry.Body, &req))
			records := req.GetResourceLogs()[0].GetScopeLogs()[0].GetLogRecords()
			require.Len(t, records, 1)
			rec := records[0]
			require.Equal(t, telemetrykeys.EventStallDetected, rec.GetEventName())
			require.Empty(t, rec.GetAttributes())
			require.Nil(t, rec.GetBody())
			require.Equal(t, stall.SpanContext().TraceID().String(), hex.EncodeToString(rec.GetTraceId()))
			require.Equal(t, stall.SpanContext().SpanID().String(), hex.EncodeToString(rec.GetSpanId()))
			logged = true
		case sent.SignalTraces:
			require.Contains(t, string(entry.Body), `"stall"`)
			traced = true
		}
	}
	require.True(t, logged && traced)
}

func TestFieldConsentAndDelivery(t *testing.T) {
	ctx := context.Background()
	var registrations atomic.Int32
	bodies := make(chan []byte, 8)
	server := fieldReceiver(&registrations, bodies)
	t.Cleanup(server.Close)
	t.Cleanup(resetGlobalOTel)
	dir := t.TempDir()
	cfg := DefaultConfig(false)
	cfg.ClientID = "private-deployment"
	svc := New(cfg, "1.2.3", "abc", "2026-12-21", true, t.TempDir())
	svc.SetFieldGateway(server.URL)
	svc.SetHubDir(dir)
	require.NoError(t, svc.Init(ctx))
	t.Cleanup(func() { require.NoError(t, svc.Shutdown(ctx)) })
	meter := otel.Meter("test")
	counter, err := meter.Int64Counter("omniview.session.count")
	require.NoError(t, err)
	counter.Add(ctx, 42)
	failSpan(t)
	require.NoError(t, svc.Hub().Flush(ctx))
	require.Zero(t, registrations.Load())
	cfg.UserLevel = privacy.LevelAll
	require.NoError(t, svc.ApplyConfig(ctx, cfg))
	counter.Add(ctx, 1, metric.WithAttributes(attribute.String("undeclared.key", "private-value")))
	failSpan(t)
	logger := logging.New(logging.Config{Name: "test", Backend: NewZapBackend(svc.ZapLogger()), Level: logging.NewLevelController(logging.LevelDebug)})
	logger.Errorw(ctx, "crash collected", crashEventFields("not.declared", "private-value")...)
	require.NoError(t, svc.Hub().Flush(ctx))
	require.NoError(t, svc.field.reader.ForceFlush(ctx))
	select {
	case data := <-bodies:
		var req colmetricpb.ExportMetricsServiceRequest
		require.NoError(t, proto.Unmarshal(data, &req))
		require.Contains(t, req.String(), "feature-ui-next")
		require.Contains(t, req.String(), "1.2.3")
		require.Equal(t, int64(1), sessionDelta(t, &req), "pre-consent counts must not be uploaded")
	case <-time.After(3 * time.Second):
		t.Fatal("no metrics reached the authenticated gateway")
	}
	require.Eventually(t, func() bool { return svc.field.active.Load().queue.Stats().Sent >= 3 }, 3*time.Second, 10*time.Millisecond)
	require.Equal(t, int32(1), registrations.Load())
	entries, err := sent.Read(svc.SentLedger().Dir(), sent.Query{}, 20)
	require.NoError(t, err)
	seen := map[string]bool{}
	for _, entry := range entries {
		seen[entry.Signal] = true
		raw, marshalErr := json.Marshal(entry)
		require.NoError(t, marshalErr)
		require.NotContains(t, string(raw), "private-")
		require.NotContains(t, string(raw), "secret")
	}
	require.Equal(t, map[string]bool{"traces": true, "metrics": true, "logs": true}, seen)
	cfg.UserLevel = privacy.LevelLocal
	require.NoError(t, svc.ApplyConfig(ctx, cfg))
	require.Nil(t, svc.field.active.Load())
	ids, err := svc.Identity()
	require.NoError(t, err)
	token, _ := ids.Token()
	require.Empty(t, token, "opting out retires the hosted token")
	require.Equal(t, privacy.LevelLocal, ids.Consent().Level)
	require.NoDirExists(t, filepath.Join(dir, "spool", "field"))
	counter.Add(ctx, 1)
	require.NoError(t, svc.field.reader.ForceFlush(ctx))
	require.Empty(t, bodies)
}
