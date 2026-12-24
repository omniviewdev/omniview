package registry

import (
	"context"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	logging "github.com/omniviewdev/plugin-sdk/log"
)

//nolint:gochecknoglobals // Shared tracer is replaceable by in-memory exporters in tests.
var tracer = otel.Tracer("omniview.registry")

// WithLogger attaches a structured logger. A nil logger keeps the client logging
// through span events only. It returns the client for chaining.
func (c *Client) WithLogger(l logging.Logger) *Client {
	c.mu.Lock()
	c.logger = l
	c.mu.Unlock()
	return c
}

func (c *Client) loggerSnapshot() logging.Logger {
	if c == nil {
		return nil
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.logger
}

// startSpan opens a registry span; plugin ID is the only identifier attached.
func startSpan(ctx context.Context, name string, attrs ...attribute.KeyValue) (context.Context, trace.Span) {
	return tracer.Start(ctx, name, trace.WithAttributes(attrs...))
}

// endSpan records outcome and the bounded error class, never the error text.
func endSpan(span trace.Span, err error) {
	if err != nil {
		outcome := "failure"
		if class := telemetryutil.ErrorClass(err); class == "canceled" || class == "CANCELLED" {
			outcome = "canceled"
		}
		span.SetAttributes(attribute.String("outcome", outcome))
		telemetryutil.RecordError(span, err)
	} else {
		span.SetAttributes(attribute.String("outcome", "success"))
	}
	span.End()
}

func (c *Client) debug(ctx context.Context, msg string, kv ...any) {
	if l := c.loggerSnapshot(); l != nil {
		l.Debugw(ctx, msg, kv...)
		return
	}
	trace.SpanFromContext(ctx).AddEvent(msg, trace.WithAttributes(kvAttributes("debug", kv)...))
}

func (c *Client) warn(ctx context.Context, msg string, kv ...any) {
	if l := c.loggerSnapshot(); l != nil {
		l.Warnw(ctx, msg, kv...)
		return
	}
	trace.SpanFromContext(ctx).AddEvent(msg, trace.WithAttributes(kvAttributes("warn", kv)...))
}

// kvAttributes keeps the level and the allow-listed scalar values of alternating
// key/value pairs; every other pair is dropped. The log keys a span event may carry
// when there is no logger, and the attribute each one becomes, are fixed in
// spanEventAttribute, never taken from the caller: a log line's other values (a
// path, a plugin id, a version) stay out of span events, which leave the machine
// with the trace.
func kvAttributes(level string, kv []any) []attribute.KeyValue {
	attrs := make([]attribute.KeyValue, 0, len(kv)/2+1)
	attrs = append(attrs, attribute.String("level", level))
	for i := 0; i+1 < len(kv); i += 2 {
		key, ok := kv[i].(string)
		if !ok {
			continue
		}
		if attr, allowed := spanEventAttribute(key, kv[i+1]); allowed {
			attrs = append(attrs, attr)
		}
	}
	return attrs
}

// spanEventAttribute returns the span event attribute for an allow-listed log key:
// errorClass as a string, the counts and durations as integers. Any other key, or
// a value of another type, is dropped.
func spanEventAttribute(key string, value any) (attribute.KeyValue, bool) {
	var dropped attribute.KeyValue
	if key == "errorClass" {
		if v, ok := value.(string); ok {
			return attribute.String("error_class", v), true
		}
	}
	var n int64
	switch v := value.(type) {
	case int:
		n = int64(v)
	case int64:
		n = v
	default:
		return dropped, false
	}
	switch key {
	case "errorClass":
		return attribute.Int64("error_class", n), true
	case "status":
		return attribute.Int64("http.response.status_code", n), true
	case "durationMs":
		return attribute.Int64("duration_ms", n), true
	case "page":
		return attribute.Int64("page", n), true
	case "items":
		return attribute.Int64("items", n), true
	}
	return dropped, false
}
