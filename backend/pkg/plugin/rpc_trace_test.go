package plugin

import (
	"context"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/stats"
	"google.golang.org/grpc/test/bufconn"

	keys "github.com/omniviewdev/omniview/telemetry/gen/go/telemetrykeys"
	"github.com/omniviewdev/plugin-sdk/pkg/utils"
)

func TestPluginRPCTrace(t *testing.T) {
	recorder := recordLifecycleSpans(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	ctx, parent := tracer.Start(ctx, "caller")
	defer parent.End()

	listener := bufconn.Listen(1 << 16)
	server := grpc.NewServer()
	service := strings.Repeat("private", 200)
	h := health.NewServer()
	h.SetServingStatus(service, healthpb.HealthCheckResponse_SERVING)
	healthpb.RegisterHealthServer(server, h)
	go func() { _ = server.Serve(listener) }()
	defer server.Stop()

	// Match SDK handler order with a local provider, without changing global OTel state.
	conn, err := grpc.NewClient("passthrough:///plugin",
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return listener.DialContext(ctx) }),
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithStatsHandler(otelgrpc.NewClientHandler(otelgrpc.WithTracerProvider(parent.TracerProvider()), otelgrpc.WithFilter(utils.StreamingMethodFilter()))),
		grpc.WithStatsHandler(newPluginRPCTrace()))
	require.NoError(t, err)
	defer conn.Close()
	client := healthpb.NewHealthClient(conn)
	response, err := client.Check(ctx, &healthpb.HealthCheckRequest{Service: service})
	require.NoError(t, err)
	require.Equal(t, healthpb.HealthCheckResponse_SERVING, response.GetStatus())

	ended := recorder.Ended()
	require.Len(t, ended, 3)
	rpc := ended[0]
	require.Equal(t, trace.SpanKindClient, rpc.SpanKind())
	require.Equal(t, parent.SpanContext().SpanID(), rpc.Parent().SpanID())
	receive := lifecycleSpanByName(t, recorder, keys.SpanPluginRPCReceive)
	complete := lifecycleSpanByName(t, recorder, keys.SpanPluginRPCComplete)
	require.Equal(t, rpc.SpanContext().SpanID(), receive.Parent().SpanID())
	require.Equal(t, rpc.SpanContext().SpanID(), complete.Parent().SpanID())
	require.False(t, receive.StartTime().Before(rpc.StartTime()))
	require.Equal(t, receive.EndTime(), complete.StartTime())
	require.False(t, complete.EndTime().After(rpc.EndTime()))
	require.Equal(t, map[string]string{"rpc.request.size_bucket": "le_16k", "rpc.response.size_bucket": "le_1k"}, installSpanAttrMap(receive.Attributes()))
	require.Empty(t, complete.Attributes())

	// A trailers-only failure has no decoded response. Only the SDK span remains.
	_, err = client.Check(ctx, &healthpb.HealthCheckRequest{Service: "absent"})
	require.Error(t, err)
	require.Len(t, recorder.Ended(), 4)
	require.Equal(t, trace.SpanKindClient, recorder.Ended()[3].SpanKind())
}

type recordOnlyClient struct{ trace.Span }

func (recordOnlyClient) SpanContext() trace.SpanContext { return trace.SpanContext{} }

func TestPluginRPCTraceExclusions(t *testing.T) {
	recorder := recordLifecycleSpans(t)
	h := newPluginRPCTrace()
	info := &stats.RPCTagInfo{FullMethodName: "/example.Service/Call"}
	require.Same(t, t.Context(), h.TagRPC(t.Context(), info))
	ctx, parent := tracer.Start(t.Context(), "caller")
	defer parent.End()
	unsampled := trace.ContextWithSpan(ctx, recordOnlyClient{parent})
	require.Same(t, unsampled, h.TagRPC(unsampled, info))
	for _, method := range []string{"/omniview.sdk.credential.v1.CredentialPlugin/Call", "/example.Service/Stream"} {
		require.Same(t, ctx, h.TagRPC(ctx, &stats.RPCTagInfo{FullMethodName: method}))
	}
	ctx = h.TagRPC(ctx, info)
	h.HandleRPC(ctx, &stats.Begin{Client: true, IsServerStream: true})
	h.HandleRPC(ctx, &stats.OutPayload{Length: 42})
	h.HandleRPC(ctx, &stats.InHeader{})
	h.HandleRPC(ctx, &stats.InPayload{RecvTime: time.Now()})
	h.HandleRPC(ctx, &stats.End{EndTime: time.Now()})
	require.Empty(t, recorder.Ended())
}
