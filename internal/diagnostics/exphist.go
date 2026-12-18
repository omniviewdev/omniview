package diagnostics

import (
	"math"

	"go.opentelemetry.io/otel/sdk/metric/metricdata"
)

// exponentialHistogram turns an exponential histogram point into the explicit-bucket form the
// local diagnostics read, so a percentile works the same on both. Positive bucket k of scale s
// holds (base^k, base^(k+1)] with base = 2^(2^-s). The first local bucket, up to the lowest
// positive boundary, takes the zero bucket and every negative value; the last, above the
// highest boundary, stays empty.
func exponentialHistogram[N int64 | float64](p metricdata.ExponentialHistogramDataPoint[N]) Point {
	counts := p.PositiveBucket.Counts
	// base^k as 2^(k * 2^-s), which is exact for whole powers of two.
	step := math.Exp2(-float64(p.Scale))
	offset := float64(p.PositiveBucket.Offset)
	bounds := make([]float64, len(counts)+1)
	for i := range bounds {
		bounds[i] = math.Exp2((offset + float64(i)) * step)
	}
	below := p.ZeroCount
	for _, n := range p.NegativeBucket.Counts {
		below += n
	}
	// One bucket below the positive ones and one above them.
	const outer = 2
	buckets := make([]uint64, 0, len(counts)+outer)
	buckets = append(buckets, below)
	buckets = append(buckets, counts...)
	buckets = append(buckets, 0)
	return Point{
		Attributes:   safeAttributes(p.Attributes),
		Value:        0,
		Count:        p.Count,
		Sum:          float64(p.Sum),
		Bounds:       bounds,
		BucketCounts: buckets,
		StartTime:    p.StartTime,
	}
}
