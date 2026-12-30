package store

import (
	"context"
	"math"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
	coltracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	resourcepb "go.opentelemetry.io/proto/otlp/resource/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
)

// OTLP span flags beyond the W3C trace flags in the low byte.
const (
	flagHasIsRemote = 0x100
	flagIsRemote    = 0x200
)

// SpanExporter returns an exporter that writes spans to the store, for a
// span processor that feeds it. Its Shutdown only flushes; the store's owner
// closes the store.
func (s *Store) SpanExporter() sdktrace.SpanExporter { return spanExporter{s: s} }

type spanExporter struct{ s *Store }

func (e spanExporter) ExportSpans(_ context.Context, spans []sdktrace.ReadOnlySpan) error {
	if len(spans) > 0 {
		e.s.WriteTraces(SpansToOTLP(spans))
	}
	return nil
}

func (e spanExporter) Shutdown(ctx context.Context) error { return e.s.Flush(ctx) }

type resourceKey struct {
	attrs  attribute.Distinct
	schema string
}

type scopeKey struct {
	res                   resourceKey
	name, version, schema string
	attrs                 attribute.Distinct
}

// SpansToOTLP converts SDK spans to one export request, grouping spans by
// resource and instrumentation scope so each resource is written once.
func SpansToOTLP(spans []sdktrace.ReadOnlySpan) *coltracepb.ExportTraceServiceRequest {
	req := new(coltracepb.ExportTraceServiceRequest)
	byRes := make(map[resourceKey]*tracepb.ResourceSpans)
	byScope := make(map[scopeKey]*tracepb.ScopeSpans)
	for _, sp := range spans {
		if sp == nil {
			continue
		}
		res := sp.Resource()
		rk := resourceKey{attrs: res.Equivalent(), schema: res.SchemaURL()}
		rs, ok := byRes[rk]
		if !ok {
			rs = new(tracepb.ResourceSpans)
			rs.Resource = resourceToOTLP(res)
			rs.SchemaUrl = res.SchemaURL()
			byRes[rk] = rs
			req.ResourceSpans = append(req.ResourceSpans, rs)
		}
		sc := sp.InstrumentationScope()
		key := scopeKey{res: rk, name: sc.Name, version: sc.Version, schema: sc.SchemaURL, attrs: sc.Attributes.Equivalent()}
		ss, ok := byScope[key]
		if !ok {
			ss = new(tracepb.ScopeSpans)
			ss.Scope = new(commonpb.InstrumentationScope)
			ss.Scope.Name = sc.Name
			ss.Scope.Version = sc.Version
			ss.Scope.Attributes = attrsToOTLP(sc.Attributes.ToSlice())
			ss.SchemaUrl = sc.SchemaURL
			byScope[key] = ss
			rs.ScopeSpans = append(rs.ScopeSpans, ss)
		}
		ss.Spans = append(ss.Spans, spanToOTLP(sp))
	}
	return req
}

// ResourceToOTLP converts res to its OTLP form, as the store writes it.
func ResourceToOTLP(res *resource.Resource) *resourcepb.Resource { return resourceToOTLP(res) }

// AttributesToOTLP converts kvs to their OTLP form, as the store writes them.
func AttributesToOTLP(kvs []attribute.KeyValue) []*commonpb.KeyValue { return attrsToOTLP(kvs) }

func resourceToOTLP(res *resource.Resource) *resourcepb.Resource {
	out := new(resourcepb.Resource)
	out.Attributes = attrsToOTLP(res.Attributes())
	return out
}

func spanToOTLP(sp sdktrace.ReadOnlySpan) *tracepb.Span {
	sc := sp.SpanContext()
	out := new(tracepb.Span)
	tid, sid := sc.TraceID(), sc.SpanID()
	out.TraceId = tid[:]
	out.SpanId = sid[:]
	out.TraceState = sc.TraceState().String()
	out.Flags = uint32(sc.TraceFlags()) | flagHasIsRemote
	if parent := sp.Parent(); parent.SpanID().IsValid() {
		pid := parent.SpanID()
		out.ParentSpanId = pid[:]
		if parent.IsRemote() {
			out.Flags |= flagIsRemote
		}
	}
	out.Name = sp.Name()
	out.Kind = spanKind(sp.SpanKind())
	out.StartTimeUnixNano = unixNanos(sp.StartTime())
	out.EndTimeUnixNano = unixNanos(sp.EndTime())
	out.Attributes = attrsToOTLP(sp.Attributes())
	out.DroppedAttributesCount = count32(sp.DroppedAttributes())
	for _, ev := range sp.Events() {
		pe := new(tracepb.Span_Event)
		pe.Name = ev.Name
		pe.TimeUnixNano = unixNanos(ev.Time)
		pe.Attributes = attrsToOTLP(ev.Attributes)
		pe.DroppedAttributesCount = count32(ev.DroppedAttributeCount)
		out.Events = append(out.Events, pe)
	}
	out.DroppedEventsCount = count32(sp.DroppedEvents())
	for _, l := range sp.Links() {
		pl := new(tracepb.Span_Link)
		ltid, lsid := l.SpanContext.TraceID(), l.SpanContext.SpanID()
		pl.TraceId = ltid[:]
		pl.SpanId = lsid[:]
		pl.TraceState = l.SpanContext.TraceState().String()
		pl.Attributes = attrsToOTLP(l.Attributes)
		pl.DroppedAttributesCount = count32(l.DroppedAttributeCount)
		pl.Flags = uint32(l.SpanContext.TraceFlags()) | flagHasIsRemote
		if l.SpanContext.IsRemote() {
			pl.Flags |= flagIsRemote
		}
		out.Links = append(out.Links, pl)
	}
	out.DroppedLinksCount = count32(sp.DroppedLinks())
	st := sp.Status()
	out.Status = new(tracepb.Status)
	out.Status.Message = st.Description
	switch st.Code {
	case codes.Error:
		out.Status.Code = tracepb.Status_STATUS_CODE_ERROR
	case codes.Ok:
		out.Status.Code = tracepb.Status_STATUS_CODE_OK
	case codes.Unset:
		out.Status.Code = tracepb.Status_STATUS_CODE_UNSET
	}
	return out
}

func spanKind(k trace.SpanKind) tracepb.Span_SpanKind {
	switch k {
	case trace.SpanKindInternal:
		return tracepb.Span_SPAN_KIND_INTERNAL
	case trace.SpanKindServer:
		return tracepb.Span_SPAN_KIND_SERVER
	case trace.SpanKindClient:
		return tracepb.Span_SPAN_KIND_CLIENT
	case trace.SpanKindProducer:
		return tracepb.Span_SPAN_KIND_PRODUCER
	case trace.SpanKindConsumer:
		return tracepb.Span_SPAN_KIND_CONSUMER
	case trace.SpanKindUnspecified:
		return tracepb.Span_SPAN_KIND_UNSPECIFIED
	}
	return tracepb.Span_SPAN_KIND_UNSPECIFIED
}

func unixNanos(t time.Time) uint64 {
	if t.IsZero() || t.UnixNano() < 0 {
		return 0
	}
	return uint64(t.UnixNano())
}

func count32(n int) uint32 {
	switch {
	case n <= 0:
		return 0
	case n > math.MaxUint32:
		return math.MaxUint32
	default:
		return uint32(n)
	}
}

func attrsToOTLP(kvs []attribute.KeyValue) []*commonpb.KeyValue {
	if len(kvs) == 0 {
		return nil
	}
	out := make([]*commonpb.KeyValue, 0, len(kvs))
	for _, kv := range kvs {
		pkv := new(commonpb.KeyValue)
		pkv.Key = string(kv.Key)
		pkv.Value = valueToOTLP(kv.Value)
		out = append(out, pkv)
	}
	return out
}

func valueToOTLP(v attribute.Value) *commonpb.AnyValue {
	out := new(commonpb.AnyValue)
	switch v.Type() {
	case attribute.BOOL:
		out.Value = &commonpb.AnyValue_BoolValue{BoolValue: v.AsBool()}
	case attribute.INT64:
		out.Value = &commonpb.AnyValue_IntValue{IntValue: v.AsInt64()}
	case attribute.FLOAT64:
		out.Value = &commonpb.AnyValue_DoubleValue{DoubleValue: v.AsFloat64()}
	case attribute.STRING:
		out.Value = &commonpb.AnyValue_StringValue{StringValue: v.AsString()}
	case attribute.BYTESLICE:
		out.Value = &commonpb.AnyValue_BytesValue{BytesValue: v.AsByteSlice()}
	case attribute.BOOLSLICE:
		out.Value = arrayValue(v.AsBoolSlice(), attribute.BoolValue)
	case attribute.INT64SLICE:
		out.Value = arrayValue(v.AsInt64Slice(), attribute.Int64Value)
	case attribute.FLOAT64SLICE:
		out.Value = arrayValue(v.AsFloat64Slice(), attribute.Float64Value)
	case attribute.STRINGSLICE:
		out.Value = arrayValue(v.AsStringSlice(), attribute.StringValue)
	case attribute.SLICE:
		out.Value = arrayValue(v.AsSlice(), func(x attribute.Value) attribute.Value { return x })
	case attribute.MAP:
		kvl := new(commonpb.KeyValueList)
		kvl.Values = attrsToOTLP(v.AsMap())
		out.Value = &commonpb.AnyValue_KvlistValue{KvlistValue: kvl}
	case attribute.EMPTY:
	}
	return out
}

func arrayValue[T any](xs []T, conv func(T) attribute.Value) *commonpb.AnyValue_ArrayValue {
	arr := new(commonpb.ArrayValue)
	arr.Values = make([]*commonpb.AnyValue, 0, len(xs))
	for _, x := range xs {
		arr.Values = append(arr.Values, valueToOTLP(conv(x)))
	}
	return &commonpb.AnyValue_ArrayValue{ArrayValue: arr}
}
