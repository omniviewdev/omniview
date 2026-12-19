package telemetry

import (
	"context"
	"time"

	"go.opentelemetry.io/otel/attribute"
	otellog "go.opentelemetry.io/otel/log"
	"go.opentelemetry.io/otel/trace"
	"go.uber.org/zap/zapcore"

	"github.com/omniviewdev/omniview/internal/telemetry/hub"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/registry"
)

// Field keys of an event record. The SDK logging wrapper (ZapBackend) writes the trace and
// span id of the call's context under LogKeyTraceID and LogKeySpanID.
const (
	// LogKeyEvent names the registry event a log record is. A record with this string field is
	// an event: it becomes an OTel log record in the hub, with the registry's level and the
	// attributes the registry declares for the event.
	LogKeyEvent = "event"
	// LogKeyTraceID and LogKeySpanID carry the trace context of the record (ZapBackend).
	LogKeyTraceID = "trace_id"
	LogKeySpanID  = "span_id"
)

const eventScope = "github.com/omniviewdev/omniview/internal/telemetry/eventcore"

// eventCore turns the zap records that carry a declared event name (LogKeyEvent) into OTel
// log records (plan 02, "Logs and events"):
//
//   - the event name, the severity and the attributes follow the registry: only attributes
//     declared for the event are kept, the others are dropped and counted;
//   - the trace and span id come from LogKeyTraceID and LogKeySpanID, which is how the
//     context of a call reaches a zap record;
//   - the message is the body. It stays local: the hub's upload policy removes it.
//
// A record without the event field passes through untouched, and one that names an event the
// registry does not declare is dropped and counted. The core takes no part in the other
// cores' output: the file and the console still get the record as written.
type eventCore struct {
	logger otellog.Logger
	events map[string]*registry.Event
	// drop counts what the core kept out, by reason (hub.Drop* constants).
	drop func(reason string, n int)
	// with holds the fields bound by With.
	with []zapcore.Field
}

// newEventCore builds the event core on the hub's provider of events. events is the
// registry's events section; drop may be nil.
func newEventCore(lp otellog.LoggerProvider, events map[string]*registry.Event, drop func(reason string, n int)) zapcore.Core {
	if drop == nil {
		drop = func(string, int) {}
	}
	return &eventCore{logger: lp.Logger(eventScope), events: events, drop: drop, with: nil}
}

func (*eventCore) Enabled(zapcore.Level) bool { return true }

func (c *eventCore) With(fields []zapcore.Field) zapcore.Core {
	bound := make([]zapcore.Field, 0, len(c.with)+len(fields))
	bound = append(bound, c.with...)
	bound = append(bound, fields...)
	return &eventCore{logger: c.logger, events: c.events, drop: c.drop, with: bound}
}

func (c *eventCore) Check(ent zapcore.Entry, ce *zapcore.CheckedEntry) *zapcore.CheckedEntry {
	return ce.AddCore(ent, c)
}

func (*eventCore) Sync() error { return nil }

func (c *eventCore) Write(ent zapcore.Entry, fields []zapcore.Field) error {
	name, ok := eventName(c.with, fields)
	if !ok {
		return nil
	}
	decl, declared := c.events[name]
	if !declared || decl == nil {
		c.drop(hub.DropUndeclaredEvent, 1)
		return nil
	}
	allowed := make(map[string]struct{}, len(decl.Attributes))
	for _, a := range decl.Attributes {
		allowed[a] = struct{}{}
	}

	var (
		attrs   []attribute.KeyValue
		dropped int
		traceID trace.TraceID
		spanID  trace.SpanID
	)
	enc := zapcore.NewMapObjectEncoder()
	for _, set := range [2][]zapcore.Field{c.with, fields} {
		for _, f := range set {
			switch f.Key {
			case LogKeyEvent:
				continue
			case LogKeyTraceID:
				traceID, _ = trace.TraceIDFromHex(f.String)
				continue
			case LogKeySpanID:
				spanID, _ = trace.SpanIDFromHex(f.String)
				continue
			}
			if _, isDeclared := allowed[f.Key]; !isDeclared {
				dropped++
				continue
			}
			f.AddTo(enc)
			kv, converted := eventAttribute(f.Key, enc.Fields[f.Key])
			if !converted {
				dropped++
				continue
			}
			attrs = append(attrs, kv)
		}
	}
	if dropped > 0 {
		c.drop(hub.DropUndeclaredEventAttribute, dropped)
	}

	var rec otellog.Record
	rec.SetTimestamp(ent.Time)
	rec.SetObservedTimestamp(time.Now())
	rec.SetEventName(name)
	sev, text := eventSeverity(decl.Level)
	rec.SetSeverity(sev)
	rec.SetSeverityText(text)
	rec.SetBody(attribute.StringValue(ent.Message))
	rec.AddAttributes(attrs...)

	ctx := context.Background()
	if traceID.IsValid() && spanID.IsValid() {
		ctx = trace.ContextWithSpanContext(ctx, trace.NewSpanContext(trace.SpanContextConfig{
			TraceID: traceID, SpanID: spanID, TraceFlags: trace.FlagsSampled, TraceState: trace.TraceState{}, Remote: false,
		}))
	}
	c.logger.Emit(ctx, rec)
	return nil
}

// eventName finds the string field LogKeyEvent, in the fields of the entry first.
func eventName(bound, fields []zapcore.Field) (string, bool) {
	for _, set := range [2][]zapcore.Field{fields, bound} {
		for _, f := range set {
			if f.Key == LogKeyEvent && f.Type == zapcore.StringType && f.String != "" {
				return f.String, true
			}
		}
	}
	return "", false
}

// eventAttribute converts the encoded value of a field to an attribute; a value of a kind an
// attribute cannot hold (an object, an error) is not converted.
func eventAttribute(key string, v any) (attribute.KeyValue, bool) {
	switch x := v.(type) {
	case string:
		return keyValue(key, attribute.StringValue(x)), true
	case bool:
		return keyValue(key, attribute.BoolValue(x)), true
	case int:
		return keyValue(key, attribute.IntValue(x)), true
	case int8:
		return keyValue(key, attribute.Int64Value(int64(x))), true
	case int16:
		return keyValue(key, attribute.Int64Value(int64(x))), true
	case int32:
		return keyValue(key, attribute.Int64Value(int64(x))), true
	case int64:
		return keyValue(key, attribute.Int64Value(x)), true
	case uint:
		return keyValue(key, attribute.Int64Value(int64(x))), true //nolint:gosec // event attributes are small counts and sizes.
	case uint8:
		return keyValue(key, attribute.Int64Value(int64(x))), true
	case uint16:
		return keyValue(key, attribute.Int64Value(int64(x))), true
	case uint32:
		return keyValue(key, attribute.Int64Value(int64(x))), true
	case uint64:
		return keyValue(key, attribute.Int64Value(int64(x))), true //nolint:gosec // event attributes are small counts and sizes.
	case float32:
		return keyValue(key, attribute.Float64Value(float64(x))), true
	case float64:
		return keyValue(key, attribute.Float64Value(x)), true
	}
	return attribute.KeyValue{Key: "", Value: attribute.Value{}}, false
}

func keyValue(key string, v attribute.Value) attribute.KeyValue {
	//telemetrylint:ignore variable-key the key is one the registry declares for the event; Write checked it
	return attribute.KeyValue{Key: attribute.Key(key), Value: v}
}

// eventSeverity maps the registry level of an event to an OTel severity.
func eventSeverity(level string) (otellog.Severity, string) {
	switch level {
	case levelDebug:
		return otellog.SeverityDebug, "DEBUG"
	case "warn":
		return otellog.SeverityWarn, "WARN"
	case levelError:
		return otellog.SeverityError, "ERROR"
	default:
		return otellog.SeverityInfo, "INFO"
	}
}
