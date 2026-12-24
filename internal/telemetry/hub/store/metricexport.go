package store

import metricspb "go.opentelemetry.io/proto/otlp/metrics/v1"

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
