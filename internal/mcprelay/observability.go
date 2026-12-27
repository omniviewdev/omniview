package mcprelay

import (
	"context"
	"fmt"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"

	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
)

//nolint:gochecknoglobals // Package tracer follows the host telemetry convention.
var tracer = otel.Tracer("omniview.mcprelay")

// relaySpanNames maps each MCP method the relay knows to its span, as declared in
// telemetry/registry.yaml (mcp.relay.*). Client-chosen method strings outside the
// set get relayOtherSpan, so span names stay bounded and are never built from
// request data.
//
//nolint:gochecknoglobals // This immutable allowlist bounds telemetry cardinality.
var relaySpanNames = map[string]string{
	"initialize":               "mcp.relay.initialize",
	methodPing:                 "mcp.relay.ping",
	"tools/list":               "mcp.relay.tools.list",
	"tools/call":               "mcp.relay.tools.call",
	"resources/list":           "mcp.relay.resources.list",
	"resources/read":           "mcp.relay.resources.read",
	"resources/templates/list": "mcp.relay.resources.templates.list",
	"resources/subscribe":      "mcp.relay.resources.subscribe",
	"resources/unsubscribe":    "mcp.relay.resources.unsubscribe",
	"prompts/list":             "mcp.relay.prompts.list",
	"prompts/get":              "mcp.relay.prompts.get",
	"completion/complete":      "mcp.relay.completion.complete",
	"logging/setLevel":         "mcp.relay.logging.set_level",
}

// relayOtherSpan is the span of a method outside relaySpanNames.
const relayOtherSpan = "mcp.relay.other"

// observeMiddleware spans every relayed MCP request as mcp.relay.<method>, the
// registry's form of the method name (tools/call is mcp.relay.tools.call).
// Arguments, results and error text are never exported; tool calls carry only
// the registered tool name.
//
//nolint:gocognit // Middleware keeps request classification and span completion together.
func (r *Relay) observeMiddleware() mcp.Middleware {
	return func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			name, spanName := method, relaySpanNames[method]
			if spanName == "" {
				name, spanName = "other", relayOtherSpan
			}
			ctx, span := tracer.Start(ctx, spanName)
			start := time.Now()
			tool := ""
			if method == "tools/call" {
				if params, ok := req.GetParams().(*mcp.CallToolParamsRaw); ok {
					tool = r.registeredToolName(params.Name)
					span.SetAttributes(attribute.String("tool", tool))
				}
			}

			result, err := next(ctx, method, req)

			outcome, class := "success", ""
			switch {
			case err != nil:
				outcome, class = "failure", telemetryutil.ErrorClass(err)
				if class == "canceled" {
					outcome = "canceled"
				}
			default:
				if call, ok := result.(*mcp.CallToolResult); ok && call != nil && call.IsError {
					outcome, class = "failure", "tool_error"
				}
			}
			elapsed := time.Since(start)
			span.SetAttributes(
				attribute.String("outcome", outcome),
				attribute.Int64("duration_ms", elapsed.Milliseconds()),
			)
			if class != "" {
				span.SetAttributes(attribute.String("error_class", class))
				span.SetStatus(codes.Error, class)
			}
			span.End()
			if method != methodPing {
				r.log.Debugw(ctx, "mcp relay request",
					"method", name, "tool", tool, "outcome", outcome, "errorClass", class,
					"durationMs", elapsed.Milliseconds())
			}
			return result, err
		}
	}
}

// registeredToolName returns the name only when it is a published tool or one of the catalog, so
// client-chosen strings never reach spans or logs.
func (r *Relay) registeredToolName(name string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.registered[name] || isCatalogTool(name) {
		return name
	}
	return "unknown"
}

// onInitialized logs client connect and, once the session ends, disconnect.
// The client-supplied implementation name is not recorded.
func (r *Relay) onInitialized(ctx context.Context, req *mcp.InitializedRequest) {
	session := req.Session
	if session == nil {
		return
	}
	connectedAt := time.Now()
	sessionID := session.ID()
	r.log.Infow(ctx, "mcp relay client connected", "sessionID", sessionID)
	go func() {
		_ = session.Wait() // the transport's own end-of-session reason; classified by the disconnect log only
		r.log.Infow(context.WithoutCancel(ctx), "mcp relay client disconnected",
			"sessionID", sessionID, "durationMs", time.Since(connectedAt).Milliseconds())
	}()
}

// logAuthRejected records a rejected request without any request data: only the
// closed rejection reason is logged, never the token, headers or peer.
func (r *Relay) logAuthRejected(ctx context.Context, reason string) {
	r.log.Warnw(ctx, "mcp relay authentication failed", "reason", reason)
}

// errorLogFields returns log fields describing err by class and Go type only.
// Provider-, filesystem- and network-originated error text is never logged.
func errorLogFields(err error, kv ...any) []any {
	return append(kv, "errorClass", telemetryutil.ErrorClass(err), "errorType", fmt.Sprintf("%T", err))
}
