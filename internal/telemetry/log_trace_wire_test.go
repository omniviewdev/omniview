package telemetry

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/attribute"
	sdklog "go.opentelemetry.io/otel/sdk/log"
	"go.opentelemetry.io/otel/trace"
	collectorlogs "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	"google.golang.org/protobuf/proto"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/pluginlog"
	"github.com/omniviewdev/omniview/internal/telemetry/hub/store"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/privacy"
)

const (
	wireTraceID = "0af7651916cd43dd8448eb211c80319c"
	wireSpanID  = "b7ad6b7169203331"
)

// A plugin log line that names a span ships with that trace and span id, and one without
// ids ships with none.
func TestPluginLogTraceIDsReachOTLPCollector(t *testing.T) {
	t.Cleanup(resetGlobalOTel)
	requests := make(chan *collectorlogs.ExportLogsServiceRequest, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		var request collectorlogs.ExportLogsServiceRequest
		if err != nil || r.URL.Path != "/otlp/v1/logs" || proto.Unmarshal(body, &request) != nil {
			http.Error(w, "invalid request", http.StatusBadRequest)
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
	cfg := Config{UserLevel: privacy.LevelAll, LogsShip: true, LogsShipLevel: "warn", OTLPEndpoint: server.URL + "/otlp"}
	svc := New(cfg, "test", "commit", "date", false, t.TempDir())
	require.NoError(t, svc.Init(ctx))
	defer func() { _ = svc.Shutdown(ctx) }()
	manager, err := pluginlog.NewManager(t.TempDir(), pluginlog.DefaultRotation())
	require.NoError(t, err)
	defer func() { _ = manager.Close() }()
	manager.OnRemote(pluginlog.RemoteSink(svc.LoggerProvider().Logger("plugin"), func() (bool, string) {
		current := svc.Config()
		return current.Exporting() && current.LogsShip, current.LogsShipLevel
	}))
	stream := manager.Stream("example")
	_, err = io.WriteString(stream, `{"@level":"error","@message":"traced","trace_id":"`+wireTraceID+`","span_id":"`+wireSpanID+`"}`+"\n")
	require.NoError(t, err)
	_, err = io.WriteString(stream, `{"@level":"error","@message":"plain"}`+"\n")
	require.NoError(t, err)
	require.NoError(t, svc.LoggerProvider().ForceFlush(ctx))

	got := map[string]*[2][]byte{}
	for _, rl := range (<-requests).GetResourceLogs() {
		for _, sl := range rl.GetScopeLogs() {
			for _, lr := range sl.GetLogRecords() {
				got[lr.GetBody().GetStringValue()] = &[2][]byte{lr.GetTraceId(), lr.GetSpanId()}
			}
		}
	}
	require.Contains(t, got, "traced")
	tid, _ := trace.TraceIDFromHex(wireTraceID)
	sid, _ := trace.SpanIDFromHex(wireSpanID)
	require.Equal(t, tid[:], got["traced"][0])
	require.Equal(t, sid[:], got["traced"][1])
	require.Contains(t, got, "plain")
	require.Empty(t, got["plain"][0])
	require.Empty(t, got["plain"][1])
}

// The OTLP conversion every shipped log goes through keeps the ids and the sampled flag.
func TestLogsToOTLPKeepsTraceContext(t *testing.T) {
	tid, _ := trace.TraceIDFromHex(wireTraceID)
	sid, _ := trace.SpanIDFromHex(wireSpanID)
	var rec sdklog.Record
	rec.SetBody(attribute.StringValue("hello"))
	ctx := trace.ContextWithSpanContext(context.Background(), trace.NewSpanContext(trace.SpanContextConfig{
		TraceID: tid, SpanID: sid, TraceFlags: trace.FlagsSampled,
	}))
	rec.SetTraceID(trace.SpanContextFromContext(ctx).TraceID())
	rec.SetSpanID(trace.SpanContextFromContext(ctx).SpanID())
	rec.SetTraceFlags(trace.FlagsSampled)
	lr := store.LogsToOTLP([]sdklog.Record{rec}).GetResourceLogs()[0].GetScopeLogs()[0].GetLogRecords()[0]
	require.Equal(t, tid[:], lr.GetTraceId())
	require.Equal(t, sid[:], lr.GetSpanId())
	require.Equal(t, uint32(trace.FlagsSampled), lr.GetFlags())
}
