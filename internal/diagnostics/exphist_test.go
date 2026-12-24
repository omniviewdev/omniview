package diagnostics

import (
	"math"
	"testing"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
)

func TestExponentialHistogramAsExplicitBuckets(t *testing.T) {
	// Scale 1: base sqrt(2). Offset 2 puts the first bucket at (2, 2.83].
	p := metricdata.ExponentialHistogramDataPoint[float64]{
		Attributes:     attribute.NewSet(attribute.String("phase", "window_shown")),
		Count:          7,
		Sum:            20,
		Scale:          1,
		ZeroCount:      1,
		PositiveBucket: metricdata.ExponentialBucket{Offset: 2, Counts: []uint64{2, 3}},
		NegativeBucket: metricdata.ExponentialBucket{Offset: 0, Counts: []uint64{1}},
	}
	got := exponentialHistogram(p)
	want := []float64{2, 2 * math.Sqrt2, 4}
	if len(got.Bounds) != len(want) {
		t.Fatalf("bounds = %v, want %v", got.Bounds, want)
	}
	for i := range want {
		if math.Abs(got.Bounds[i]-want[i]) > 1e-12 {
			t.Fatalf("bounds = %v, want %v", got.Bounds, want)
		}
	}
	if wantCounts := []uint64{2, 2, 3, 0}; !equalCounts(got.BucketCounts, wantCounts) {
		t.Fatalf("bucket counts = %v, want %v", got.BucketCounts, wantCounts)
	}
	if got.Count != 7 || got.Sum != 20 || got.Attributes["phase"] != "window_shown" {
		t.Fatalf("point = %+v", got)
	}
	if len(got.BucketCounts) != len(got.Bounds)+1 {
		t.Fatal("explicit form needs one more count than bounds")
	}
}

func TestConvertAndCopyKeepExponentialHistograms(t *testing.T) {
	exp := metricdata.ExponentialHistogram[float64]{
		Temporality: metricdata.CumulativeTemporality,
		DataPoints: []metricdata.ExponentialHistogramDataPoint[float64]{{
			Count: 1, Sum: 3, Scale: 0,
			PositiveBucket: metricdata.ExponentialBucket{Offset: 1, Counts: []uint64{1}},
		}},
	}
	data := &metricdata.ResourceMetrics{ScopeMetrics: []metricdata.ScopeMetrics{{
		Metrics: []metricdata.Metrics{{Name: "omniview.startup.phase.duration", Unit: "ms", Data: exp}},
	}}}
	metrics, _ := convert(data)
	if len(metrics) != 1 || metrics[0].Kind != "histogram" || len(metrics[0].Points) != 1 {
		t.Fatalf("convert = %+v", metrics)
	}
	owned := copyResource(data)
	got, ok := owned.ScopeMetrics[0].Metrics[0].Data.(metricdata.ExponentialHistogram[float64])
	if !ok {
		t.Fatalf("copy dropped the exponential histogram: %+v", owned)
	}
	exp.DataPoints[0].PositiveBucket.Counts[0] = 99
	if got.DataPoints[0].PositiveBucket.Counts[0] != 1 {
		t.Fatal("copy shares bucket counts with the SDK's buffer")
	}
}

func equalCounts(a, b []uint64) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
