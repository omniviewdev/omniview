package bundle

import (
	"slices"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	otellog "go.opentelemetry.io/otel/log"
	"go.opentelemetry.io/otel/sdk/instrumentation"
	sdklog "go.opentelemetry.io/otel/sdk/log"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
	metricspb "go.opentelemetry.io/proto/otlp/metrics/v1"
	resourcepb "go.opentelemetry.io/proto/otlp/resource/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"

	"github.com/omniviewdev/omniview/internal/telemetry/hub/store"
)

// The stored records are OTLP protobuf messages; the SDK policy exporters work on SDK types.
// This file converts stored records into the SDK types and the exporters' output back, so the
// bundle uses the exact filtering of the SDK instead of a copy of it. Parts the policy removes
// anyway (span links, scope attributes) are not carried over.

// OTLP span flags beyond the W3C trace flags in the low byte.
const (
	flagIsRemote   = 0x200
	traceFlagsMask = 0xff
)

// keyValue makes an attribute of a stored record. Its key comes from the record, and the
// policy exporters check it against the registry.
func keyValue(key string, v attribute.Value) attribute.KeyValue {
	//telemetrylint:ignore variable-key the key is a stored record's own; the DestBundle policy exporters drop every key the registry does not declare
	return attribute.KeyValue{Key: attribute.Key(key), Value: v}
}

func toAttrs(kvs []*commonpb.KeyValue) []attribute.KeyValue {
	out := make([]attribute.KeyValue, 0, len(kvs))
	for _, kv := range kvs {
		if a, ok := toAttr(kv.GetKey(), kv.GetValue()); ok {
			out = append(out, a)
		}
	}
	return out
}

//nolint:exhaustruct // OTLP and SDK structs are built field by field; unset fields keep their zero value
func toAttr(k string, v *commonpb.AnyValue) (attribute.KeyValue, bool) {
	switch x := v.GetValue().(type) {
	case *commonpb.AnyValue_StringValue:
		return keyValue(k, attribute.StringValue(x.StringValue)), true
	case *commonpb.AnyValue_BoolValue:
		return keyValue(k, attribute.BoolValue(x.BoolValue)), true
	case *commonpb.AnyValue_IntValue:
		return keyValue(k, attribute.Int64Value(x.IntValue)), true
	case *commonpb.AnyValue_DoubleValue:
		return keyValue(k, attribute.Float64Value(x.DoubleValue)), true
	case *commonpb.AnyValue_ArrayValue:
		return toSliceAttr(k, x.ArrayValue.GetValues())
	}
	return attribute.KeyValue{}, false
}

// toSliceAttr converts a homogeneous array; mixed arrays are dropped.
//
//nolint:exhaustruct,gocognit // OTLP and SDK structs are built field by field; unset fields keep their zero value
func toSliceAttr(k string, vs []*commonpb.AnyValue) (attribute.KeyValue, bool) {
	if len(vs) == 0 {
		return attribute.KeyValue{}, false
	}
	switch vs[0].GetValue().(type) {
	case *commonpb.AnyValue_StringValue:
		out := make([]string, 0, len(vs))
		for _, v := range vs {
			x, ok := v.GetValue().(*commonpb.AnyValue_StringValue)
			if !ok {
				return attribute.KeyValue{}, false
			}
			out = append(out, x.StringValue)
		}
		return keyValue(k, attribute.StringSliceValue(out)), true
	case *commonpb.AnyValue_IntValue:
		out := make([]int64, 0, len(vs))
		for _, v := range vs {
			x, ok := v.GetValue().(*commonpb.AnyValue_IntValue)
			if !ok {
				return attribute.KeyValue{}, false
			}
			out = append(out, x.IntValue)
		}
		return keyValue(k, attribute.Int64SliceValue(out)), true
	case *commonpb.AnyValue_BoolValue:
		out := make([]bool, 0, len(vs))
		for _, v := range vs {
			x, ok := v.GetValue().(*commonpb.AnyValue_BoolValue)
			if !ok {
				return attribute.KeyValue{}, false
			}
			out = append(out, x.BoolValue)
		}
		return keyValue(k, attribute.BoolSliceValue(out)), true
	case *commonpb.AnyValue_DoubleValue:
		out := make([]float64, 0, len(vs))
		for _, v := range vs {
			x, ok := v.GetValue().(*commonpb.AnyValue_DoubleValue)
			if !ok {
				return attribute.KeyValue{}, false
			}
			out = append(out, x.DoubleValue)
		}
		return keyValue(k, attribute.Float64SliceValue(out)), true
	}
	return attribute.KeyValue{}, false
}

func toResource(r *resourcepb.Resource) *resource.Resource {
	return resource.NewSchemaless(toAttrs(r.GetAttributes())...)
}

//nolint:exhaustruct // OTLP and SDK structs are built field by field; unset fields keep their zero value
func scopeProto(name, version string) *commonpb.InstrumentationScope {
	return &commonpb.InstrumentationScope{Name: name, Version: version}
}

//nolint:exhaustruct // OTLP and SDK structs are built field by field; unset fields keep their zero value
func toScope(s *commonpb.InstrumentationScope) instrumentation.Scope {
	return instrumentation.Scope{Name: s.GetName(), Version: s.GetVersion()}
}

func nanos(n uint64) time.Time {
	if n == 0 {
		return time.Time{}
	}
	return time.Unix(0, int64(n)).UTC() //nolint:gosec // A timestamp fits int64 until the year 2262.
}

func unixNanos(t time.Time) uint64 {
	if t.IsZero() {
		return 0
	}
	return uint64(t.UnixNano())
}

//nolint:exhaustruct // OTLP and SDK structs are built field by field; unset fields keep their zero value
func spanContext(traceID, spanID []byte, flags uint32) trace.SpanContext {
	var tid trace.TraceID
	var sid trace.SpanID
	copy(tid[:], traceID)
	copy(sid[:], spanID)
	return trace.NewSpanContext(trace.SpanContextConfig{
		TraceID: tid, SpanID: sid, TraceFlags: trace.TraceFlags(flags & traceFlagsMask),
		Remote: flags&flagIsRemote != 0,
	})
}

// spanToSDK converts a full stored span to a read-only SDK span.
//
//nolint:exhaustruct // OTLP and SDK structs are built field by field; unset fields keep their zero value
func spanToSDK(r store.SpanResult) sdktrace.ReadOnlySpan {
	sp := r.Span
	st := tracetest.SpanStub{
		Name:                 sp.GetName(),
		SpanContext:          spanContext(sp.GetTraceId(), sp.GetSpanId(), sp.GetFlags()),
		StartTime:            nanos(sp.GetStartTimeUnixNano()),
		EndTime:              nanos(sp.GetEndTimeUnixNano()),
		Attributes:           toAttrs(sp.GetAttributes()),
		Resource:             toResource(r.Resource),
		InstrumentationScope: toScope(r.Scope),
	}
	if len(sp.GetParentSpanId()) > 0 {
		st.Parent = spanContext(sp.GetTraceId(), sp.GetParentSpanId(), sp.GetFlags())
	}
	switch sp.GetKind() {
	case tracepb.Span_SPAN_KIND_SERVER:
		st.SpanKind = trace.SpanKindServer
	case tracepb.Span_SPAN_KIND_CLIENT:
		st.SpanKind = trace.SpanKindClient
	case tracepb.Span_SPAN_KIND_PRODUCER:
		st.SpanKind = trace.SpanKindProducer
	case tracepb.Span_SPAN_KIND_CONSUMER:
		st.SpanKind = trace.SpanKindConsumer
	case tracepb.Span_SPAN_KIND_UNSPECIFIED, tracepb.Span_SPAN_KIND_INTERNAL:
		st.SpanKind = trace.SpanKindInternal
	}
	switch sp.GetStatus().GetCode() {
	case tracepb.Status_STATUS_CODE_ERROR:
		st.Status = sdktrace.Status{Code: codes.Error, Description: sp.GetStatus().GetMessage()}
	case tracepb.Status_STATUS_CODE_OK:
		st.Status = sdktrace.Status{Code: codes.Ok}
	case tracepb.Status_STATUS_CODE_UNSET:
	}
	for _, e := range sp.GetEvents() {
		st.Events = append(st.Events, sdktrace.Event{Name: e.GetName(), Time: nanos(e.GetTimeUnixNano()), Attributes: toAttrs(e.GetAttributes())})
	}
	return st.Snapshot()
}

func logValue(v *commonpb.AnyValue) attribute.Value {
	switch x := v.GetValue().(type) {
	case *commonpb.AnyValue_StringValue:
		return attribute.StringValue(x.StringValue)
	case *commonpb.AnyValue_BoolValue:
		return attribute.BoolValue(x.BoolValue)
	case *commonpb.AnyValue_IntValue:
		return attribute.Int64Value(x.IntValue)
	case *commonpb.AnyValue_DoubleValue:
		return attribute.Float64Value(x.DoubleValue)
	case *commonpb.AnyValue_BytesValue:
		return attribute.ByteSliceValue(x.BytesValue)
	case *commonpb.AnyValue_ArrayValue:
		vs := make([]attribute.Value, 0, len(x.ArrayValue.GetValues()))
		for _, e := range x.ArrayValue.GetValues() {
			vs = append(vs, logValue(e))
		}
		return attribute.SliceValue(vs...)
	case *commonpb.AnyValue_KvlistValue:
		kvs := make([]attribute.KeyValue, 0, len(x.KvlistValue.GetValues()))
		for _, kv := range x.KvlistValue.GetValues() {
			kvs = append(kvs, keyValue(kv.GetKey(), logValue(kv.GetValue())))
		}
		return attribute.MapValue(kvs...)
	}
	return attribute.Value{}
}

// logRecordToAPI converts a stored log record to a record for a logger of the SDK.
func logRecordToAPI(lr *logspb.LogRecord) otellog.Record {
	var rec otellog.Record
	rec.SetTimestamp(nanos(lr.GetTimeUnixNano()))
	rec.SetObservedTimestamp(nanos(lr.GetObservedTimeUnixNano()))
	rec.SetSeverity(otellog.Severity(lr.GetSeverityNumber()))
	rec.SetSeverityText(lr.GetSeverityText())
	if lr.GetBody() != nil {
		rec.SetBody(logValue(lr.GetBody()))
	}
	rec.SetEventName(lr.GetEventName())
	for _, kv := range lr.GetAttributes() {
		rec.AddAttributes(keyValue(kv.GetKey(), logValue(kv.GetValue())))
	}
	return rec
}

// logRecordToProto converts a record the policy kept back to OTLP.
//
//nolint:exhaustruct // OTLP and SDK structs are built field by field; unset fields keep their zero value
func logRecordToProto(r *sdklog.Record) *logspb.LogRecord {
	lr := &logspb.LogRecord{
		TimeUnixNano:         unixNanos(r.Timestamp()),
		ObservedTimeUnixNano: unixNanos(r.ObservedTimestamp()),
		SeverityNumber:       logspb.SeverityNumber(r.Severity()), //nolint:gosec // OTLP severity numbers are 0 to 24.
		SeverityText:         r.SeverityText(),
		EventName:            r.EventName(),
	}
	if b := r.Body(); b.Type() == attribute.STRING {
		lr.Body = &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: b.AsString()}}
	}
	var kvs []attribute.KeyValue
	r.WalkAttributes(func(kv attribute.KeyValue) bool {
		kvs = append(kvs, kv)
		return true
	})
	lr.Attributes = store.AttributesToOTLP(kvs)
	if tid := r.TraceID(); tid.IsValid() {
		lr.TraceId = tid[:]
	}
	if sid := r.SpanID(); sid.IsValid() {
		lr.SpanId = sid[:]
	}
	lr.Flags = uint32(r.TraceFlags())
	return lr
}

// MetricToSDK converts a stored metric to SDK aggregation data. Number points become int64
// when every point is an integer. Histogram sums become float64. Exemplars keep only valid
// trace and span ids, value and time; filtered attributes are never carried. Summaries are not carried over.
//
//nolint:exhaustruct // OTLP and SDK structs are built field by field; unset fields keep their zero value
func MetricToSDK(m *metricspb.Metric) (metricdata.Metrics, bool) {
	out := metricdata.Metrics{Name: m.GetName(), Description: m.GetDescription(), Unit: m.GetUnit()}
	switch d := m.GetData().(type) {
	case *metricspb.Metric_Sum:
		out.Data = sumToSDK(d.Sum)
	case *metricspb.Metric_Gauge:
		out.Data = gaugeToSDK(d.Gauge)
	case *metricspb.Metric_Histogram:
		out.Data = histogramToSDK(d.Histogram)
	case *metricspb.Metric_ExponentialHistogram:
		out.Data = expHistogramToSDK(d.ExponentialHistogram)
	default:
		return out, false
	}
	return out, true
}

func temporalityToSDK(t metricspb.AggregationTemporality) metricdata.Temporality {
	if t == metricspb.AggregationTemporality_AGGREGATION_TEMPORALITY_DELTA {
		return metricdata.DeltaTemporality
	}
	return metricdata.CumulativeTemporality
}

func allInts(ps []*metricspb.NumberDataPoint) bool {
	for _, p := range ps {
		if _, ok := p.GetValue().(*metricspb.NumberDataPoint_AsInt); !ok {
			return false
		}
	}
	return true
}

//nolint:exhaustruct // OTLP and SDK structs are built field by field; unset fields keep their zero value
func numberPoints[N int64 | float64](ps []*metricspb.NumberDataPoint) []metricdata.DataPoint[N] {
	out := make([]metricdata.DataPoint[N], 0, len(ps))
	for _, p := range ps {
		dp := metricdata.DataPoint[N]{
			Exemplars:  exemplarsToSDK[N](p.GetExemplars()),
			Attributes: attribute.NewSet(toAttrs(p.GetAttributes())...),
			StartTime:  nanos(p.GetStartTimeUnixNano()), Time: nanos(p.GetTimeUnixNano()),
		}
		if i, ok := p.GetValue().(*metricspb.NumberDataPoint_AsInt); ok {
			dp.Value = N(i.AsInt)
		} else {
			dp.Value = N(p.GetAsDouble())
		}
		out = append(out, dp)
	}
	return out
}

func sumToSDK(s *metricspb.Sum) metricdata.Aggregation {
	if allInts(s.GetDataPoints()) {
		return metricdata.Sum[int64]{Temporality: temporalityToSDK(s.GetAggregationTemporality()), IsMonotonic: s.GetIsMonotonic(), DataPoints: numberPoints[int64](s.GetDataPoints())}
	}
	return metricdata.Sum[float64]{Temporality: temporalityToSDK(s.GetAggregationTemporality()), IsMonotonic: s.GetIsMonotonic(), DataPoints: numberPoints[float64](s.GetDataPoints())}
}

func gaugeToSDK(g *metricspb.Gauge) metricdata.Aggregation {
	if allInts(g.GetDataPoints()) {
		return metricdata.Gauge[int64]{DataPoints: numberPoints[int64](g.GetDataPoints())}
	}
	return metricdata.Gauge[float64]{DataPoints: numberPoints[float64](g.GetDataPoints())}
}

func extrema(v *float64) metricdata.Extrema[float64] {
	if v == nil {
		return metricdata.Extrema[float64]{}
	}
	return metricdata.NewExtrema(*v)
}

//nolint:exhaustruct // OTLP and SDK structs are built field by field; unset fields keep their zero value
func histogramToSDK(h *metricspb.Histogram) metricdata.Aggregation {
	out := metricdata.Histogram[float64]{Temporality: temporalityToSDK(h.GetAggregationTemporality())}
	for _, p := range h.GetDataPoints() {
		out.DataPoints = append(out.DataPoints, metricdata.HistogramDataPoint[float64]{
			Attributes: attribute.NewSet(toAttrs(p.GetAttributes())...),
			StartTime:  nanos(p.GetStartTimeUnixNano()), Time: nanos(p.GetTimeUnixNano()),
			Count: p.GetCount(), Bounds: p.GetExplicitBounds(), BucketCounts: p.GetBucketCounts(),
			Min: extrema(p.Min), Max: extrema(p.Max), Sum: p.GetSum(),
			Exemplars: exemplarsToSDK[float64](p.GetExemplars()),
		})
	}
	return out
}

// validID reports whether id is a non-zero trace (16 bytes) or span (8 bytes) id.
func validID(id []byte, size int) bool {
	return len(id) == size && slices.ContainsFunc(id, func(b byte) bool { return b != 0 })
}

//nolint:exhaustruct // filtered attributes are deliberately never carried
func exemplarsToSDK[N int64 | float64](in []*metricspb.Exemplar) []metricdata.Exemplar[N] {
	var out []metricdata.Exemplar[N]
	for _, e := range in {
		if !validID(e.GetTraceId(), len(trace.TraceID{})) || !validID(e.GetSpanId(), len(trace.SpanID{})) {
			continue
		}
		var val N
		switch v := e.GetValue().(type) {
		case *metricspb.Exemplar_AsDouble:
			if _, ok := any(val).(int64); ok {
				continue
			}
			val = N(v.AsDouble)
		case *metricspb.Exemplar_AsInt:
			val = N(v.AsInt)
		default:
			continue
		}
		out = append(out, metricdata.Exemplar[N]{
			Time: nanos(e.GetTimeUnixNano()), Value: val,
			TraceID: slices.Clone(e.GetTraceId()), SpanID: slices.Clone(e.GetSpanId()),
		})
	}
	return out
}

//nolint:exhaustruct // filtered attributes are deliberately never carried
func exemplarsToProto[N int64 | float64](in []metricdata.Exemplar[N]) []*metricspb.Exemplar {
	var out []*metricspb.Exemplar
	for _, e := range in {
		if !validID(e.TraceID, len(trace.TraceID{})) || !validID(e.SpanID, len(trace.SpanID{})) {
			continue
		}
		ex := &metricspb.Exemplar{TimeUnixNano: unixNanos(e.Time), TraceId: e.TraceID, SpanId: e.SpanID}
		switch v := any(e.Value).(type) {
		case int64:
			ex.Value = &metricspb.Exemplar_AsInt{AsInt: v}
		case float64:
			ex.Value = &metricspb.Exemplar_AsDouble{AsDouble: v}
		}
		out = append(out, ex)
	}
	return out
}

//nolint:exhaustruct // OTLP and SDK structs are built field by field; unset fields keep their zero value
func expHistogramToSDK(h *metricspb.ExponentialHistogram) metricdata.Aggregation {
	out := metricdata.ExponentialHistogram[float64]{Temporality: temporalityToSDK(h.GetAggregationTemporality())}
	for _, p := range h.GetDataPoints() {
		out.DataPoints = append(out.DataPoints, metricdata.ExponentialHistogramDataPoint[float64]{
			Attributes: attribute.NewSet(toAttrs(p.GetAttributes())...),
			StartTime:  nanos(p.GetStartTimeUnixNano()), Time: nanos(p.GetTimeUnixNano()),
			Count: p.GetCount(), Min: extrema(p.Min), Max: extrema(p.Max), Sum: p.GetSum(),
			Scale: p.GetScale(), ZeroCount: p.GetZeroCount(), ZeroThreshold: p.GetZeroThreshold(),
			PositiveBucket: bucketToSDK(p.GetPositive()), NegativeBucket: bucketToSDK(p.GetNegative()),
			Exemplars: exemplarsToSDK[float64](p.GetExemplars()),
		})
	}
	return out
}

func bucketToSDK(b *metricspb.ExponentialHistogramDataPoint_Buckets) metricdata.ExponentialBucket {
	return metricdata.ExponentialBucket{Offset: b.GetOffset(), Counts: b.GetBucketCounts()}
}

// MetricsToProto converts the metrics the policy kept back to OTLP.
//
//nolint:exhaustruct // OTLP and SDK structs are built field by field; unset fields keep their zero value
func MetricsToProto(rm *metricdata.ResourceMetrics) *metricspb.ResourceMetrics {
	out := &metricspb.ResourceMetrics{Resource: store.ResourceToOTLP(rm.Resource)}
	for _, sm := range rm.ScopeMetrics {
		ps := &metricspb.ScopeMetrics{Scope: scopeProto(sm.Scope.Name, sm.Scope.Version)}
		for _, m := range sm.Metrics {
			pm := &metricspb.Metric{Name: m.Name, Description: m.Description, Unit: m.Unit}
			if !aggToProto(pm, m.Data) {
				continue
			}
			ps.Metrics = append(ps.Metrics, pm)
		}
		if len(ps.GetMetrics()) > 0 {
			out.ScopeMetrics = append(out.ScopeMetrics, ps)
		}
	}
	return out
}

func temporalityToProto(t metricdata.Temporality) metricspb.AggregationTemporality {
	if t == metricdata.DeltaTemporality {
		return metricspb.AggregationTemporality_AGGREGATION_TEMPORALITY_DELTA
	}
	return metricspb.AggregationTemporality_AGGREGATION_TEMPORALITY_CUMULATIVE
}

func aggToProto(pm *metricspb.Metric, data metricdata.Aggregation) bool {
	switch d := data.(type) {
	case metricdata.Sum[int64]:
		pm.Data = &metricspb.Metric_Sum{Sum: sumToProto(d)}
	case metricdata.Sum[float64]:
		pm.Data = &metricspb.Metric_Sum{Sum: sumToProto(d)}
	case metricdata.Gauge[int64]:
		pm.Data = &metricspb.Metric_Gauge{Gauge: &metricspb.Gauge{DataPoints: numberToProto(d.DataPoints)}}
	case metricdata.Gauge[float64]:
		pm.Data = &metricspb.Metric_Gauge{Gauge: &metricspb.Gauge{DataPoints: numberToProto(d.DataPoints)}}
	case metricdata.Histogram[int64]:
		pm.Data = &metricspb.Metric_Histogram{Histogram: histogramToProto(d)}
	case metricdata.Histogram[float64]:
		pm.Data = &metricspb.Metric_Histogram{Histogram: histogramToProto(d)}
	case metricdata.ExponentialHistogram[int64]:
		pm.Data = &metricspb.Metric_ExponentialHistogram{ExponentialHistogram: expHistogramToProto(d)}
	case metricdata.ExponentialHistogram[float64]:
		pm.Data = &metricspb.Metric_ExponentialHistogram{ExponentialHistogram: expHistogramToProto(d)}
	default:
		return false
	}
	return true
}

func sumToProto[N int64 | float64](s metricdata.Sum[N]) *metricspb.Sum {
	return &metricspb.Sum{AggregationTemporality: temporalityToProto(s.Temporality), IsMonotonic: s.IsMonotonic, DataPoints: numberToProto(s.DataPoints)}
}

//nolint:exhaustruct // OTLP and SDK structs are built field by field; unset fields keep their zero value
func numberToProto[N int64 | float64](ps []metricdata.DataPoint[N]) []*metricspb.NumberDataPoint {
	out := make([]*metricspb.NumberDataPoint, 0, len(ps))
	for _, p := range ps {
		dp := &metricspb.NumberDataPoint{
			Exemplars:         exemplarsToProto(p.Exemplars),
			Attributes:        store.AttributesToOTLP(p.Attributes.ToSlice()),
			StartTimeUnixNano: unixNanos(p.StartTime), TimeUnixNano: unixNanos(p.Time),
		}
		switch v := any(p.Value).(type) {
		case int64:
			dp.Value = &metricspb.NumberDataPoint_AsInt{AsInt: v}
		case float64:
			dp.Value = &metricspb.NumberDataPoint_AsDouble{AsDouble: v}
		}
		out = append(out, dp)
	}
	return out
}

func optional[N int64 | float64](e metricdata.Extrema[N]) *float64 {
	v, ok := e.Value()
	if !ok {
		return nil
	}
	f := float64(v)
	return &f
}

//nolint:exhaustruct // OTLP and SDK structs are built field by field; unset fields keep their zero value
func histogramToProto[N int64 | float64](h metricdata.Histogram[N]) *metricspb.Histogram {
	out := &metricspb.Histogram{AggregationTemporality: temporalityToProto(h.Temporality)}
	for _, p := range h.DataPoints {
		sum := float64(p.Sum)
		out.DataPoints = append(out.DataPoints, &metricspb.HistogramDataPoint{
			Attributes:        store.AttributesToOTLP(p.Attributes.ToSlice()),
			StartTimeUnixNano: unixNanos(p.StartTime), TimeUnixNano: unixNanos(p.Time),
			Count: p.Count, Sum: &sum, Min: optional(p.Min), Max: optional(p.Max),
			BucketCounts: slices.Clone(p.BucketCounts), ExplicitBounds: slices.Clone(p.Bounds),
			Exemplars: exemplarsToProto(p.Exemplars),
		})
	}
	return out
}

//nolint:exhaustruct // OTLP and SDK structs are built field by field; unset fields keep their zero value
func expHistogramToProto[N int64 | float64](h metricdata.ExponentialHistogram[N]) *metricspb.ExponentialHistogram {
	out := &metricspb.ExponentialHistogram{AggregationTemporality: temporalityToProto(h.Temporality)}
	for _, p := range h.DataPoints {
		sum := float64(p.Sum)
		dp := &metricspb.ExponentialHistogramDataPoint{
			Attributes:        store.AttributesToOTLP(p.Attributes.ToSlice()),
			StartTimeUnixNano: unixNanos(p.StartTime), TimeUnixNano: unixNanos(p.Time),
			Count: p.Count, Sum: &sum, Min: optional(p.Min), Max: optional(p.Max),
			Scale: p.Scale, ZeroCount: p.ZeroCount, ZeroThreshold: p.ZeroThreshold,
			Exemplars: exemplarsToProto(p.Exemplars),
		}
		if len(p.PositiveBucket.Counts) > 0 {
			dp.Positive = &metricspb.ExponentialHistogramDataPoint_Buckets{Offset: p.PositiveBucket.Offset, BucketCounts: slices.Clone(p.PositiveBucket.Counts)}
		}
		if len(p.NegativeBucket.Counts) > 0 {
			dp.Negative = &metricspb.ExponentialHistogramDataPoint_Buckets{Offset: p.NegativeBucket.Offset, BucketCounts: slices.Clone(p.NegativeBucket.Counts)}
		}
		out.DataPoints = append(out.DataPoints, dp)
	}
	return out
}
