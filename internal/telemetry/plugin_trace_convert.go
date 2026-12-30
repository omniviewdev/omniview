package telemetry

import (
	"encoding/hex"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/sdk/instrumentation"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
	collectortrace "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"

	"github.com/omniviewdev/omniview/telemetry/gen/go/telemetrykeys"
)

// otlpSpans turns a plugin's OTLP request into finished spans for the hub. A span with a
// malformed id is left out.
func otlpSpans(data *collectortrace.ExportTraceServiceRequest) []sdktrace.ReadOnlySpan {
	var out []sdktrace.ReadOnlySpan
	for _, rs := range data.GetResourceSpans() {
		res := resource.NewSchemaless(otlpAttributes(rs.GetResource().GetAttributes())...)
		for _, ss := range rs.GetScopeSpans() {
			scope := instrumentation.Scope{ //nolint:exhaustruct // the scope's attributes are not kept
				Name: ss.GetScope().GetName(), Version: ss.GetScope().GetVersion(), SchemaURL: ss.GetSchemaUrl(),
			}
			for _, sp := range ss.GetSpans() {
				if span, ok := otlpSpan(sp, res, scope); ok {
					out = append(out, span)
				}
			}
		}
	}
	return out
}

func otlpSpan(
	sp *tracepb.Span, res *resource.Resource, scope instrumentation.Scope,
) (sdktrace.ReadOnlySpan, bool) {
	tid, sid, ok := otlpIDs(sp.GetTraceId(), sp.GetSpanId())
	if !ok {
		return nil, false
	}
	stub := tracetest.SpanStub{ //nolint:exhaustruct // the remaining fields are set below or are empty for a finished span
		Name:                 sp.GetName(),
		SpanContext:          trace.NewSpanContext(trace.SpanContextConfig{TraceID: tid, SpanID: sid, TraceFlags: trace.FlagsSampled}), //nolint:exhaustruct // ids and flags only
		SpanKind:             otlpSpanKind(sp.GetKind()),
		StartTime:            time.Unix(0, int64(sp.GetStartTimeUnixNano())), //nolint:gosec // nanoseconds since the epoch
		EndTime:              time.Unix(0, int64(sp.GetEndTimeUnixNano())),   //nolint:gosec // nanoseconds since the epoch
		Attributes:           otlpAttributes(sp.GetAttributes()),
		Resource:             res,
		InstrumentationScope: scope,
		DroppedAttributes:    int(sp.GetDroppedAttributesCount()),
	}
	if _, psid, hasParent := otlpIDs(sp.GetTraceId(), sp.GetParentSpanId()); hasParent {
		stub.Parent = trace.NewSpanContext(trace.SpanContextConfig{TraceID: tid, SpanID: psid, Remote: true}) //nolint:exhaustruct // ids only
	}
	switch sp.GetStatus().GetCode() {
	case tracepb.Status_STATUS_CODE_UNSET:
	case tracepb.Status_STATUS_CODE_OK:
		stub.Status = sdktrace.Status{Code: codes.Ok, Description: ""}
	case tracepb.Status_STATUS_CODE_ERROR:
		stub.Status = sdktrace.Status{Code: codes.Error, Description: sp.GetStatus().GetMessage()}
	}
	for _, ev := range sp.GetEvents() {
		stub.Events = append(stub.Events, sdktrace.Event{ //nolint:exhaustruct // dropped count is not kept
			Name: ev.GetName(), Time: time.Unix(0, int64(ev.GetTimeUnixNano())), //nolint:gosec // nanoseconds since the epoch
			Attributes: otlpAttributes(ev.GetAttributes()),
		})
	}
	return stub.Snapshot(), true
}

// otlpIDs decodes a 16-byte trace id and an 8-byte span id; both must be nonzero.
func otlpIDs(trace16, span8 []byte) (trace.TraceID, trace.SpanID, bool) {
	var tid trace.TraceID
	var sid trace.SpanID
	if len(trace16) != len(tid) || len(span8) != len(sid) {
		return tid, sid, false
	}
	copy(tid[:], trace16)
	copy(sid[:], span8)
	return tid, sid, tid.IsValid() && sid.IsValid()
}

func otlpSpanKind(k tracepb.Span_SpanKind) trace.SpanKind {
	switch k {
	case tracepb.Span_SPAN_KIND_SERVER:
		return trace.SpanKindServer
	case tracepb.Span_SPAN_KIND_CLIENT:
		return trace.SpanKindClient
	case tracepb.Span_SPAN_KIND_PRODUCER:
		return trace.SpanKindProducer
	case tracepb.Span_SPAN_KIND_CONSUMER:
		return trace.SpanKindConsumer
	case tracepb.Span_SPAN_KIND_UNSPECIFIED, tracepb.Span_SPAN_KIND_INTERNAL:
		return trace.SpanKindInternal
	default:
		return trace.SpanKindInternal
	}
}

// otlpAttributes keeps scalar attributes and arrays of one scalar type; the upload policy
// decides later which of them leave the host. Nested lists and maps are left out.
func otlpAttributes(in []*commonpb.KeyValue) []attribute.KeyValue {
	out := make([]attribute.KeyValue, 0, len(in))
	for _, kv := range in {
		// Only the host tracer can attest that its CPU profiler was running.
		if kv.GetKey() == "" || kv.GetKey() == string(telemetrykeys.AttrPyroscopeProfileID) {
			continue
		}
		switch v := kv.GetValue().GetValue().(type) {
		case *commonpb.AnyValue_StringValue:
			out = append(out, otlpKV(kv.GetKey(), attribute.StringValue(v.StringValue)))
		case *commonpb.AnyValue_BoolValue:
			out = append(out, otlpKV(kv.GetKey(), attribute.BoolValue(v.BoolValue)))
		case *commonpb.AnyValue_IntValue:
			out = append(out, otlpKV(kv.GetKey(), attribute.Int64Value(v.IntValue)))
		case *commonpb.AnyValue_DoubleValue:
			out = append(out, otlpKV(kv.GetKey(), attribute.Float64Value(v.DoubleValue)))
		case *commonpb.AnyValue_BytesValue:
			out = append(out, otlpKV(kv.GetKey(), attribute.StringValue(hex.EncodeToString(v.BytesValue))))
		case *commonpb.AnyValue_ArrayValue:
			if a, ok := otlpArray(kv.GetKey(), v.ArrayValue.GetValues()); ok {
				out = append(out, a)
			}
		}
	}
	return out
}

func otlpArray(key string, values []*commonpb.AnyValue) (attribute.KeyValue, bool) {
	var none attribute.KeyValue
	if len(values) == 0 {
		return none, false
	}
	switch values[0].GetValue().(type) {
	case *commonpb.AnyValue_StringValue:
		if s, ok := otlpSlice(values, (*commonpb.AnyValue).GetStringValue, isString); ok {
			return otlpKV(key, attribute.StringSliceValue(s)), true
		}
	case *commonpb.AnyValue_BoolValue:
		if s, ok := otlpSlice(values, (*commonpb.AnyValue).GetBoolValue, isBool); ok {
			return otlpKV(key, attribute.BoolSliceValue(s)), true
		}
	case *commonpb.AnyValue_IntValue:
		if s, ok := otlpSlice(values, (*commonpb.AnyValue).GetIntValue, isInt); ok {
			return otlpKV(key, attribute.Int64SliceValue(s)), true
		}
	case *commonpb.AnyValue_DoubleValue:
		if s, ok := otlpSlice(values, (*commonpb.AnyValue).GetDoubleValue, isDouble); ok {
			return otlpKV(key, attribute.Float64SliceValue(s)), true
		}
	}
	return none, false
}

func isString(v *commonpb.AnyValue) bool {
	_, ok := v.GetValue().(*commonpb.AnyValue_StringValue)
	return ok
}
func isBool(v *commonpb.AnyValue) bool {
	_, ok := v.GetValue().(*commonpb.AnyValue_BoolValue)
	return ok
}
func isInt(v *commonpb.AnyValue) bool { _, ok := v.GetValue().(*commonpb.AnyValue_IntValue); return ok }
func isDouble(v *commonpb.AnyValue) bool {
	_, ok := v.GetValue().(*commonpb.AnyValue_DoubleValue)
	return ok
}

// otlpSlice reads an array whose members are all of one scalar type.
func otlpSlice[T any](values []*commonpb.AnyValue, get func(*commonpb.AnyValue) T, is func(*commonpb.AnyValue) bool) ([]T, bool) {
	out := make([]T, 0, len(values))
	for _, v := range values {
		if !is(v) {
			return nil, false
		}
		out = append(out, get(v))
	}
	return out, true
}

// otlpKV pairs a plugin's attribute key with its value. The key is the plugin's own; the
// upload policy decides which keys leave the host.
func otlpKV(key string, v attribute.Value) attribute.KeyValue {
	//telemetrylint:ignore variable-key a plugin's span keys are its own; the hub's upload policy keeps only registry-declared keys
	return attribute.KeyValue{Key: attribute.Key(key), Value: v}
}
