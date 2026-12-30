package diagnostics

import (
	"strings"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
)

func copyExemplars[N int64 | float64](points []metricdata.Exemplar[N]) []metricdata.Exemplar[N] {
	out := append([]metricdata.Exemplar[N]{}, points...)
	for i := range out {
		out[i].FilteredAttributes = append([]attribute.KeyValue{}, out[i].FilteredAttributes...)
		out[i].SpanID = append([]byte{}, out[i].SpanID...)
		out[i].TraceID = append([]byte{}, out[i].TraceID...)
	}
	return out
}
func copyPoints[N int64 | float64](points []metricdata.DataPoint[N]) []metricdata.DataPoint[N] {
	out := append([]metricdata.DataPoint[N]{}, points...)
	for i := range out {
		out[i].Exemplars = copyExemplars(out[i].Exemplars)
	}
	return out
}
func copyHistograms[N int64 | float64](points []metricdata.HistogramDataPoint[N]) []metricdata.HistogramDataPoint[N] {
	out := append([]metricdata.HistogramDataPoint[N]{}, points...)
	for i := range out {
		out[i].Bounds = append([]float64{}, out[i].Bounds...)
		out[i].BucketCounts = append([]uint64{}, out[i].BucketCounts...)
		out[i].Exemplars = copyExemplars(out[i].Exemplars)
	}
	return out
}
func copyExponentialHistograms[N int64 | float64](points []metricdata.ExponentialHistogramDataPoint[N]) []metricdata.ExponentialHistogramDataPoint[N] {
	out := append([]metricdata.ExponentialHistogramDataPoint[N]{}, points...)
	for i := range out {
		out[i].PositiveBucket.Counts = append([]uint64{}, out[i].PositiveBucket.Counts...)
		out[i].NegativeBucket.Counts = append([]uint64{}, out[i].NegativeBucket.Counts...)
		out[i].Exemplars = copyExemplars(out[i].Exemplars)
	}
	return out
}
func copyResource(data *metricdata.ResourceMetrics) metricdata.ResourceMetrics {
	out := metricdata.ResourceMetrics{Resource: data.Resource, ScopeMetrics: make([]metricdata.ScopeMetrics, len(data.ScopeMetrics))}
	for i, scope := range data.ScopeMetrics {
		out.ScopeMetrics[i] = metricdata.ScopeMetrics{Scope: scope.Scope, Metrics: make([]metricdata.Metrics, 0, len(scope.Metrics))}
		for _, metric := range scope.Metrics {
			switch d := metric.Data.(type) {
			case metricdata.Gauge[int64]:
				d.DataPoints = copyPoints(d.DataPoints)
				metric.Data = d
			case metricdata.Gauge[float64]:
				d.DataPoints = copyPoints(d.DataPoints)
				metric.Data = d
			case metricdata.Sum[int64]:
				d.DataPoints = copyPoints(d.DataPoints)
				metric.Data = d
			case metricdata.Sum[float64]:
				d.DataPoints = copyPoints(d.DataPoints)
				metric.Data = d
			case metricdata.Histogram[int64]:
				d.DataPoints = copyHistograms(d.DataPoints)
				metric.Data = d
			case metricdata.Histogram[float64]:
				d.DataPoints = copyHistograms(d.DataPoints)
				metric.Data = d
			case metricdata.ExponentialHistogram[int64]:
				d.DataPoints = copyExponentialHistograms(d.DataPoints)
				metric.Data = d
			case metricdata.ExponentialHistogram[float64]:
				d.DataPoints = copyExponentialHistograms(d.DataPoints)
				metric.Data = d
			default:
				continue
			}
			if strings.HasPrefix(metric.Name, pluginSelfPrefix) {
				stripLocalPluginAttributes(&metric)
			}
			out.ScopeMetrics[i].Metrics = append(out.ScopeMetrics[i].Metrics, metric)
		}
	}
	return out
}

// pluginSelfPrefix names the series a plugin reports about itself. The plugin picks the value of
// each of their attributes, so the registry classes the keys below as local: they stay in the
// local store and never go to a remote endpoint.
const pluginSelfPrefix = "omniview.plugin.self."

func isLocalPluginKey(key attribute.Key) bool {
	switch key {
	case "cache", "direction", "queue", "kind_class", "verb_class", "reason_class":
		return true
	}
	return false
}

func withoutLocalKeys(set attribute.Set) attribute.Set {
	kept := make([]attribute.KeyValue, 0, set.Len())
	for _, kv := range set.ToSlice() {
		if !isLocalPluginKey(kv.Key) {
			kept = append(kept, kv)
		}
	}
	return attribute.NewSet(kept...)
}

// stripLocalPluginAttributes drops the local-class keys from the points of a plugin series. The
// points are the owned remote copy, so they change in place.
func stripLocalPluginAttributes(m *metricdata.Metrics) {
	switch d := m.Data.(type) {
	case metricdata.Gauge[float64]:
		for i := range d.DataPoints {
			d.DataPoints[i].Attributes = withoutLocalKeys(d.DataPoints[i].Attributes)
		}
	case metricdata.Sum[float64]:
		for i := range d.DataPoints {
			d.DataPoints[i].Attributes = withoutLocalKeys(d.DataPoints[i].Attributes)
		}
	case metricdata.Histogram[float64]:
		for i := range d.DataPoints {
			d.DataPoints[i].Attributes = withoutLocalKeys(d.DataPoints[i].Attributes)
		}
	case metricdata.ExponentialHistogram[float64]:
		for i := range d.DataPoints {
			d.DataPoints[i].Attributes = withoutLocalKeys(d.DataPoints[i].Attributes)
		}
	}
}
