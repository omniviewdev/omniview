package diagnostics

import (
	"context"
	"testing"
	"time"

	"go.opentelemetry.io/otel/attribute"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
)

type captureExporter struct {
	got chan *metricdata.ResourceMetrics
}

func (e *captureExporter) Temporality(sdkmetric.InstrumentKind) metricdata.Temporality {
	return metricdata.CumulativeTemporality
}
func (e *captureExporter) Aggregation(k sdkmetric.InstrumentKind) sdkmetric.Aggregation {
	return sdkmetric.DefaultAggregationSelector(k)
}
func (e *captureExporter) ForceFlush(ctx context.Context) error { return ctx.Err() }
func (e *captureExporter) Shutdown(ctx context.Context) error   { return ctx.Err() }
func (e *captureExporter) Export(_ context.Context, data *metricdata.ResourceMetrics) error {
	e.got <- data
	return nil
}

// A plugin picks the value of its series attributes, and the registry classes the class keys, cache,
// direction and queue as local. The remote endpoint gets the series without them; the local store keeps them.
func TestRemoteExportNeverCarriesLocalPluginAttributes(t *testing.T) {
	s, err := New(Options{Directory: t.TempDir(), Interval: time.Millisecond, RemoteInterval: time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	exporter := &captureExporter{got: make(chan *metricdata.ResourceMetrics, 4)}
	s.SetRemote(exporter)

	local := []string{"kind_class", "verb_class", "reason_class", "cache", "direction", "queue"}
	attrs := []attribute.KeyValue{attribute.String("plugin", "kube"), attribute.String("outcome", "ok")}
	for _, key := range local {
		attrs = append(attrs, attribute.String(key, "secret_token"))
	}
	set := attribute.NewSet(attrs...)
	data := &metricdata.ResourceMetrics{ScopeMetrics: []metricdata.ScopeMetrics{{Metrics: []metricdata.Metrics{
		{Name: "omniview.plugin.self.api.calls", Data: metricdata.Sum[float64]{IsMonotonic: true, DataPoints: []metricdata.DataPoint[float64]{{Attributes: set, Value: 1}}}},
		{Name: "omniview.plugin.self.api.latency", Data: metricdata.ExponentialHistogram[float64]{DataPoints: []metricdata.ExponentialHistogramDataPoint[float64]{{Attributes: set, Count: 1}}}},
		{Name: "omniview.plugin.self.api.size", Data: metricdata.Histogram[float64]{DataPoints: []metricdata.HistogramDataPoint[float64]{{Attributes: set, Count: 1, BucketCounts: []uint64{1}}}}},
		{Name: "omniview.plugin.self.depth", Data: metricdata.Gauge[float64]{DataPoints: []metricdata.DataPoint[float64]{{Attributes: set, Value: 1}}}},
	}}}}
	if err = s.Export(context.Background(), data); err != nil {
		t.Fatal(err)
	}

	var remote *metricdata.ResourceMetrics
	select {
	case remote = <-exporter.got:
	case <-time.After(2 * time.Second):
		t.Fatal("remote export missing")
	}
	sets := seriesAttributes(remote.ScopeMetrics[0].Metrics)
	if len(sets) != 4 {
		t.Fatalf("remote got %d series, want 4", len(sets))
	}
	for _, got := range sets {
		for _, key := range local {
			if _, ok := got.Value(attribute.Key(key)); ok {
				t.Fatalf("remote series carries local key %q", key)
			}
		}
		if v, _ := got.Value("plugin"); v.AsString() != "kube" {
			t.Fatal("plugin label lost")
		}
		if v, _ := got.Value("outcome"); v.AsString() != "ok" {
			t.Fatal("technical attribute lost")
		}
	}
	// The caller's data is untouched, and the local store keeps the keys it allows.
	if _, ok := set.Value("kind_class"); !ok {
		t.Fatal("source attribute set changed")
	}
	for _, m := range s.GetSnapshot().Metrics {
		if m.Name == "omniview.plugin.self.api.calls" && m.Points[0].Attributes["kind_class"] != "secret_token" {
			t.Fatalf("local store lost the key: %v", m.Points[0].Attributes)
		}
	}
}

func seriesAttributes(metrics []metricdata.Metrics) []attribute.Set {
	var sets []attribute.Set
	for _, m := range metrics {
		switch d := m.Data.(type) {
		case metricdata.Sum[float64]:
			sets = append(sets, d.DataPoints[0].Attributes)
		case metricdata.Gauge[float64]:
			sets = append(sets, d.DataPoints[0].Attributes)
		case metricdata.Histogram[float64]:
			sets = append(sets, d.DataPoints[0].Attributes)
		case metricdata.ExponentialHistogram[float64]:
			sets = append(sets, d.DataPoints[0].Attributes)
		}
	}
	return sets
}
