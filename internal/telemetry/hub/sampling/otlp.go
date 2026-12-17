package sampling

import (
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/sdk/resource"
	colmetricpb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	metricpb "go.opentelemetry.io/proto/otlp/metrics/v1"
	resourcepb "go.opentelemetry.io/proto/otlp/resource/v1"
)

// ScopeName is the instrumentation scope of the aggregate metric.
const ScopeName = "github.com/omniviewdev/omniview/internal/telemetry/hub/sampling"

// AggregatesToOTLP converts aggregates to one OTLP metrics request: a delta exponential
// histogram named SpanDurationMetric in milliseconds, one data point per series and minute. It
// returns nil when aggs is empty.
func AggregatesToOTLP(res *resource.Resource, aggs []Aggregate) *colmetricpb.ExportMetricsServiceRequest {
	if len(aggs) == 0 {
		return nil
	}
	points := make([]*metricpb.ExponentialHistogramDataPoint, 0, len(aggs))
	for i := range aggs {
		a := &aggs[i]
		attrs := []*commonpb.KeyValue{
			stringKV(string(SpanOperationKey), a.Key.Name),
			stringKV(string(OutcomeKey), a.Key.Outcome),
		}
		if a.Key.ErrorType != "" {
			attrs = append(attrs, stringKV(string(ErrorTypeKey), a.Key.ErrorType))
		}
		sum, lo, hi := a.Sum, a.Min, a.Max
		dp := &metricpb.ExponentialHistogramDataPoint{ //nolint:exhaustruct // The other fields start at their zero values.
			Attributes:        attrs,
			StartTimeUnixNano: uint64(a.Start.UnixNano()),
			TimeUnixNano:      uint64(a.Start.Add(time.Minute).UnixNano()),
			Count:             a.Count,
			Sum:               &sum,
			Min:               &lo,
			Max:               &hi,
			Scale:             HistogramScale,
			ZeroCount:         a.ZeroCount,
		}
		if len(a.Buckets) > 0 {
			dp.Positive = &metricpb.ExponentialHistogramDataPoint_Buckets{
				Offset:       a.Offset,
				BucketCounts: append([]uint64(nil), a.Buckets...),
			}
		}
		points = append(points, dp)
	}
	return &colmetricpb.ExportMetricsServiceRequest{ResourceMetrics: []*metricpb.ResourceMetrics{{
		Resource:  resourceToProto(res),
		SchemaUrl: schemaURL(res),
		ScopeMetrics: []*metricpb.ScopeMetrics{{
			Scope: &commonpb.InstrumentationScope{Name: ScopeName}, //nolint:exhaustruct // The other fields start at their zero values.
			Metrics: []*metricpb.Metric{{
				Name:        SpanDurationMetric,
				Description: "Duration of every ended span, per minute, by span name, outcome and error type.",
				Unit:        "ms",
				Data: &metricpb.Metric_ExponentialHistogram{ExponentialHistogram: &metricpb.ExponentialHistogram{
					AggregationTemporality: metricpb.AggregationTemporality_AGGREGATION_TEMPORALITY_DELTA,
					DataPoints:             points,
				}},
			}},
		}},
	}}}
}

func schemaURL(res *resource.Resource) string {
	if res == nil {
		return ""
	}
	return res.SchemaURL()
}

func resourceToProto(res *resource.Resource) *resourcepb.Resource {
	if res == nil {
		return &resourcepb.Resource{} //nolint:exhaustruct // The other fields start at their zero values.
	}
	attrs := res.Attributes()
	out := make([]*commonpb.KeyValue, 0, len(attrs))
	for _, kv := range attrs {
		out = append(out, &commonpb.KeyValue{Key: string(kv.Key), Value: anyValue(kv.Value)}) //nolint:exhaustruct // The other fields start at their zero values.
	}
	return &resourcepb.Resource{Attributes: out} //nolint:exhaustruct // The other fields start at their zero values.
}

func stringKV(k, v string) *commonpb.KeyValue {
	return &commonpb.KeyValue{ //nolint:exhaustruct // The other fields start at their zero values.
		Key: k, Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: v}}}
}

func anyValue(v attribute.Value) *commonpb.AnyValue {
	switch v.Type() { //nolint:exhaustive // Slices, maps and empty values fall back to their string form.
	case attribute.BOOL:
		return &commonpb.AnyValue{Value: &commonpb.AnyValue_BoolValue{BoolValue: v.AsBool()}}
	case attribute.INT64:
		return &commonpb.AnyValue{Value: &commonpb.AnyValue_IntValue{IntValue: v.AsInt64()}}
	case attribute.FLOAT64:
		return &commonpb.AnyValue{Value: &commonpb.AnyValue_DoubleValue{DoubleValue: v.AsFloat64()}}
	case attribute.STRING:
		return &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: v.AsString()}}
	default:
		return &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: v.String()}}
	}
}
