package store

import (
	"slices"

	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	metricspb "go.opentelemetry.io/proto/otlp/metrics/v1"
)

// MetricPoints counts OTLP points, not batches or observations within a histogram.
func MetricPoints(rm *metricspb.ResourceMetrics) int {
	n := 0
	for _, scope := range rm.GetScopeMetrics() {
		for _, m := range scope.GetMetrics() {
			n += len(m.GetGauge().GetDataPoints()) + len(m.GetSum().GetDataPoints()) +
				len(m.GetHistogram().GetDataPoints()) + len(m.GetExponentialHistogram().GetDataPoints()) +
				len(m.GetSummary().GetDataPoints())
		}
	}
	return n
}

// MetricsToOTLP converts the metrics the policy kept back to OTLP.
//
//nolint:exhaustruct // OTLP and SDK structs are built field by field; unset fields keep their zero value
func MetricsToOTLP(rm *metricdata.ResourceMetrics) *metricspb.ResourceMetrics {
	out := &metricspb.ResourceMetrics{Resource: ResourceToOTLP(rm.Resource), SchemaUrl: rm.Resource.SchemaURL()}
	for _, sm := range rm.ScopeMetrics {
		ps := &metricspb.ScopeMetrics{Scope: &commonpb.InstrumentationScope{Name: sm.Scope.Name, Version: sm.Scope.Version}, SchemaUrl: sm.Scope.SchemaURL}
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
			Attributes:        AttributesToOTLP(p.Attributes.ToSlice()),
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
			Attributes:        AttributesToOTLP(p.Attributes.ToSlice()),
			StartTimeUnixNano: unixNanos(p.StartTime), TimeUnixNano: unixNanos(p.Time),
			Count: p.Count, Sum: &sum, Min: optional(p.Min), Max: optional(p.Max),
			BucketCounts: slices.Clone(p.BucketCounts), ExplicitBounds: slices.Clone(p.Bounds),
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
			Attributes:        AttributesToOTLP(p.Attributes.ToSlice()),
			StartTimeUnixNano: unixNanos(p.StartTime), TimeUnixNano: unixNanos(p.Time),
			Count: p.Count, Sum: &sum, Min: optional(p.Min), Max: optional(p.Max),
			Scale: p.Scale, ZeroCount: p.ZeroCount, ZeroThreshold: p.ZeroThreshold,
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
