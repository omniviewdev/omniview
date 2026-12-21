package telemetry

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	collectorlogs "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	colmetricpb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	metricspb "go.opentelemetry.io/proto/otlp/metrics/v1"
	"google.golang.org/protobuf/proto"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/pluginlog"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/privacy"
	lifecyclepb "github.com/omniviewdev/plugin-sdk/proto/v1/lifecycle"
)

func TestFieldPluginHealthConsentAndPrivacy(t *testing.T) {
	reset(t)
	t.Cleanup(resetGlobalOTel)
	ctx := context.Background()
	var registrations atomic.Int32
	bodies := make(chan []byte, 8)
	server := fieldReceiver(&registrations, bodies)
	t.Cleanup(server.Close)
	cfg := DefaultConfig(false)
	cfg.ClientID = "private-deployment"
	svc := New(cfg, "1.2.3", "abc", "2026-12-21", true, t.TempDir())
	svc.SetFieldGateway(server.URL)
	svc.SetHubDir(t.TempDir())
	require.NoError(t, svc.Init(ctx))
	t.Cleanup(func() { require.NoError(t, svc.Shutdown(ctx)) })

	target := func(id string) PluginDiagnosticsTarget {
		return PluginDiagnosticsTarget{
			PluginID: id, Generation: 1,
			Fetch: func(context.Context) (*lifecyclepb.GetDiagnosticsResponse, error) {
				return counterReply(id, 42, outcome("privatevalue")), nil
			},
			Health: func(context.Context) (*lifecyclepb.HealthCheckResponse, error) {
				return &lifecyclepb.HealthCheckResponse{
					Readiness: lifecyclepb.HealthReadiness_HEALTH_READINESS_DEGRADED,
					Reasons: []*lifecyclepb.DegradedReason{{
						Code: lifecyclepb.DegradedReasonCode_DEGRADED_REASON_CODE_QUOTA_EXCEEDED, Count: 2,
					}},
				}, nil
			},
		}
	}
	old := target("beforeconsent")
	pollPluginDiagnostics(ctx, []PluginDiagnosticsTarget{old})
	settle(t, old.PluginID)
	require.NoError(t, svc.field.reader.ForceFlush(ctx))
	require.Zero(t, registrations.Load())

	cfg.UserLevel = privacy.LevelAll
	require.NoError(t, svc.ApplyConfig(ctx, cfg))
	// Keep the pre-consent readiness cached while another plugin reports.
	old.Health = nil
	pollPluginDiagnostics(ctx, []PluginDiagnosticsTarget{old, target("widgets")})
	settle(t, old.PluginID)
	settle(t, "widgets")
	require.Equal(t, DiagnosticsOK, statusOf(t, "widgets"))
	require.NoError(t, svc.field.reader.ForceFlush(ctx))
	var req colmetricpb.ExportMetricsServiceRequest
	select {
	case body := <-bodies:
		require.NoError(t, proto.Unmarshal(body, &req))
	case <-time.After(3 * time.Second):
		t.Fatal("no plugin metrics reached the field gateway")
	}
	payload := req.String()
	for _, forbidden := range []string{old.PluginID, "privatevalue", "private-deployment", "omniview.plugin.self.", PluginDiagnosticsStatusMetric} {
		require.NotContains(t, payload, forbidden)
	}
	const (
		states  = "omniview.plugin.health.observations"
		reasons = "omniview.plugin.health.reason_observations"
	)
	values := map[string]int64{}
	labels := map[string]map[string]string{}
	for _, rs := range req.GetResourceMetrics() {
		for _, sm := range rs.GetScopeMetrics() {
			for _, m := range sm.GetMetrics() {
				require.NotEqual(t, PluginHealthMetric, m.GetName())
				require.NotEqual(t, PluginHealthReasonsMetric, m.GetName())
				if m.GetName() != states && m.GetName() != reasons {
					continue
				}
				require.Equal(t, "{observation}", m.GetUnit())
				require.True(t, m.GetSum().GetIsMonotonic())
				require.Equal(t, metricspb.AggregationTemporality_AGGREGATION_TEMPORALITY_DELTA, m.GetSum().GetAggregationTemporality())
				points := m.GetSum().GetDataPoints()
				require.Len(t, points, 1)
				values[m.GetName()] = points[0].GetAsInt()
				attrs := map[string]string{}
				for _, kv := range points[0].GetAttributes() {
					attrs[kv.GetKey()] = kv.GetValue().GetStringValue()
				}
				labels[m.GetName()] = attrs
			}
		}
	}
	require.Equal(t, map[string]int64{states: 1, reasons: 1}, values)
	require.Equal(t, map[string]string{"plugin": "widgets", "state": "degraded"}, labels[states])
	require.Equal(t, map[string]string{"plugin": "widgets", "reason": "quota_exceeded"}, labels[reasons])
	session := svc.field.active.Load()
	require.Empty(t, session.fieldPluginHealth(), "a cached probe must not be counted twice")
	pollPluginDiagnostics(ctx, []PluginDiagnosticsTarget{target("widgets")})
	settle(t, "widgets")
	require.NotEmpty(t, session.fieldPluginHealth(), "a newer probe with the same state is another observation")

	cfg.UserLevel = privacy.LevelError
	require.NoError(t, svc.ApplyConfig(ctx, cfg))
	pollPluginDiagnostics(ctx, []PluginDiagnosticsTarget{target("widgets")})
	settle(t, "widgets")
	require.NoError(t, svc.field.reader.ForceFlush(ctx))
	require.Zero(t, svc.field.active.Load().queue.Stats().Pending)
	require.Zero(t, svc.field.active.Load().queue.Stats().Sent)
	require.Empty(t, bodies)
}

func TestPluginLogsReachOTLPCollector(t *testing.T) {
	t.Cleanup(resetGlobalOTel)
	requests := make(chan *collectorlogs.ExportLogsServiceRequest, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil || r.URL.Path != "/otlp/v1/logs" {
			http.Error(w, "invalid request", http.StatusBadRequest)
			return
		}
		var request collectorlogs.ExportLogsServiceRequest
		if unmarshalErr := proto.Unmarshal(body, &request); unmarshalErr != nil {
			http.Error(w, "invalid protobuf", http.StatusBadRequest)
			return
		}
		select {
		case requests <- &request:
		default:
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	ctx := context.Background()
	cfg := Config{UserLevel: privacy.LevelAll, LogsShip: true, LogsShipLevel: "warn", OTLPEndpoint: server.URL + "/otlp"}.
		WithSettings(map[string]any{"deployment_tag": "work-laptop"})
	svc := New(cfg, "test", "commit", "date", false, t.TempDir())
	require.NoError(t, svc.Init(ctx))
	defer func() { _ = svc.Shutdown(ctx) }()
	manager, err := pluginlog.NewManager(t.TempDir(), pluginlog.DefaultRotation())
	require.NoError(t, err)
	defer func() { _ = manager.Close() }()
	manager.OnRemote(pluginlog.RemoteSink(svc.LoggerProvider().Logger("plugin"), func() (bool, string) {
		cfg := svc.Config()
		return cfg.Exporting() && cfg.LogsShip, cfg.LogsShipLevel
	}))
	_, err = io.WriteString(manager.Stream("example"), "2026-01-01T00:00:00Z [ERROR] plugin failure\n")
	require.NoError(t, err)
	require.NoError(t, svc.LoggerProvider().ForceFlush(ctx))
	request := <-requests
	require.True(t, hasPluginLog(request), "plugin record and identity were not exported")
	var clientID string
	for _, item := range request.GetResourceLogs()[0].GetResource().GetAttributes() {
		if item.GetKey() == "omniview.client.id" {
			clientID = item.GetValue().GetStringValue()
		}
	}
	require.Equal(t, "work-laptop", clientID)
}

func hasPluginLog(request *collectorlogs.ExportLogsServiceRequest) bool {
	for _, resource := range request.GetResourceLogs() {
		for _, scope := range resource.GetScopeLogs() {
			for _, record := range scope.GetLogRecords() {
				if record.GetBody().GetStringValue() != "plugin failure" {
					continue
				}
				for _, attr := range record.GetAttributes() {
					if attr.GetKey() == "plugin.id" && attr.GetValue().GetStringValue() == "example" {
						return true
					}
				}
			}
		}
	}
	return false
}
