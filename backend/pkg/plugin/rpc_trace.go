package plugin

import (
	"context"
	"sync"
	"time"

	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc/stats"

	keys "github.com/omniviewdev/omniview/telemetry/gen/go/telemetrykeys"
	"github.com/omniviewdev/plugin-sdk/pkg/utils"
)

// Installed after the SDK's otelgrpc handler. It owns the client span, propagation
// and metrics; we only observe individual attempts that it chose to trace.
type pluginRPCTrace struct {
	include func(*stats.RPCTagInfo) bool
}

func newPluginRPCTrace() pluginRPCTrace {
	return pluginRPCTrace{include: utils.StreamingMethodFilter()}
}

type rpcAttemptKey struct{}

type rpcAttempt struct {
	unary bool // set by Begin before the transport sees this attempt
	mu    sync.Mutex
	rpcTimings
}

type rpcTimings struct {
	header, decoded   time.Time
	request, response string
}

func (pluginRPCTrace) TagConn(ctx context.Context, _ *stats.ConnTagInfo) context.Context {
	return ctx
}

func (pluginRPCTrace) HandleConn(context.Context, stats.ConnStats) {}

func (h pluginRPCTrace) TagRPC(ctx context.Context, info *stats.RPCTagInfo) context.Context {
	// A filtered call may still carry a recording ancestor (including credentials).
	parent := trace.SpanFromContext(ctx)
	if !parent.IsRecording() || !parent.SpanContext().IsSampled() || !h.include(info) {
		return ctx
	}
	return context.WithValue(ctx, rpcAttemptKey{}, new(rpcAttempt))
}

func (pluginRPCTrace) HandleRPC(ctx context.Context, event stats.RPCStats) {
	a, _ := ctx.Value(rpcAttemptKey{}).(*rpcAttempt)
	if a == nil {
		return
	}
	if begin, ok := event.(*stats.Begin); ok {
		a.unary = begin.Client && !begin.IsClientStream && !begin.IsServerStream
		return
	}
	if !a.unary {
		return
	}

	// Headers arrive on the transport reader. Never export on that goroutine,
	// or while holding the lock. End supplies the timestamp before stats work.
	a.mu.Lock()
	switch e := event.(type) {
	case *stats.OutPayload:
		a.request = rpcSizeBucket(e.Length)
	case *stats.InHeader:
		a.header = time.Now()
	case *stats.InPayload:
		a.decoded = e.RecvTime
		a.response = rpcSizeBucket(e.Length)
	case *stats.End:
		timings := a.rpcTimings
		a.mu.Unlock()
		timings.record(ctx, e.EndTime)
		return
	}
	a.mu.Unlock()
}

func (r rpcTimings) record(ctx context.Context, end time.Time) {
	// InPayload follows successful unmarshal. There is no decode-start event:
	// receive includes transfer, scheduling, decompression and decode. Nothing
	// here attributes time between the server span ending and headers arriving.
	if r.decoded.IsZero() || end.Before(r.decoded) {
		return
	}
	if !r.header.IsZero() && !r.decoded.Before(r.header) && r.request != "" {
		_, receive := tracer.Start(ctx, keys.SpanPluginRPCReceive, trace.WithTimestamp(r.header),
			trace.WithAttributes(keys.AttrRPCRequestSizeBucket.String(r.request), keys.AttrRPCResponseSizeBucket.String(r.response)))
		receive.End(trace.WithTimestamp(r.decoded))
	}
	_, complete := tracer.Start(ctx, keys.SpanPluginRPCComplete, trace.WithTimestamp(r.decoded))
	complete.End(trace.WithTimestamp(end))
}

func rpcSizeBucket(n int) string {
	switch {
	case n == 0:
		return "empty"
	case n <= 1<<10:
		return "le_1k"
	case n <= 16<<10:
		return "le_16k"
	case n <= 256<<10:
		return "le_256k"
	case n <= 4<<20:
		return "le_4m"
	default:
		return "gt_4m"
	}
}
