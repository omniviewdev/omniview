package telemetry

import (
	"math"
	"time"

	"go.opentelemetry.io/otel/sdk/metric/metricdata"

	"github.com/omniviewdev/plugin-sdk/pkg/diagnostics"
	lifecyclepb "github.com/omniviewdev/plugin-sdk/proto/v1/lifecycle"
)

// Schema 2 of plugin diagnostics adds exponential histograms and exemplars. Both are checked
// here with the same rule as the rest of the payload: a nonconforming one is dropped, never repaired.

const (
	// exemplarCost is the byte budget charged for one exemplar: two IDs, a value and a time.
	exemplarCost = 64

	traceIDSize = 16
	spanIDSize  = 8

	// The SDK starts a series at scale 3 and lowers it when the range grows; it never raises it.
	minExpScale = -10
	maxExpScale = 20
	// maxExpEdgeExponent bounds the exponent of a bucket edge: 2^1000 and 2^-1000 are finite.
	maxExpEdgeExponent = 1000
)

// validExemplar reports whether e can be attached to a point: IDs of the right size and not zero,
// a finite value and a time.
func validExemplar(e *lifecyclepb.DiagExemplar) bool {
	if e == nil {
		return true // absent is valid
	}
	return len(e.GetTraceId()) == traceIDSize && len(e.GetSpanId()) == spanIDSize &&
		nonZero(e.GetTraceId()) && nonZero(e.GetSpanId()) && finite(e.GetValue()) && e.GetTimeUnixNs() > 0
}

func nonZero(b []byte) bool {
	for _, v := range b {
		if v != 0 {
			return true
		}
	}
	return false
}

// exemplarsOf converts the exemplar of a validated point; it holds none or one.
func exemplarsOf(point *lifecyclepb.DiagPoint) []metricdata.Exemplar[float64] {
	e := point.GetExemplar()
	if e == nil {
		return nil
	}
	return []metricdata.Exemplar[float64]{{
		FilteredAttributes: nil,
		Time:               time.Unix(0, e.GetTimeUnixNs()),
		Value:              e.GetValue(),
		TraceID:            append([]byte(nil), e.GetTraceId()...),
		SpanID:             append([]byte(nil), e.GetSpanId()...),
	}}
}

// validExpHistogram checks the exponential form of a histogram point. It replaces the explicit
// bounds, so the point carries none; the count is the zero bucket plus the buckets.
func validExpHistogram(point *lifecyclepb.DiagPoint) bool {
	exp := point.GetExp()
	counts := exp.GetCounts()
	if len(point.GetBounds()) != 0 || len(point.GetBucketCounts()) != 0 || !finite(point.GetSum()) ||
		exp.GetScale() < minExpScale || exp.GetScale() > maxExpScale || len(counts) > diagnostics.MaxExpBuckets ||
		exp.GetOffset() > math.MaxInt32-diagnostics.MaxExpBuckets {
		return false
	}
	// Every bucket edge must be a finite positive float, so that explicit bounds can be built from it.
	step := math.Ldexp(1, -int(exp.GetScale()))
	if float64(exp.GetOffset())*step < -maxExpEdgeExponent || float64(int64(exp.GetOffset())+int64(len(counts))+1)*step > maxExpEdgeExponent {
		return false
	}
	total := exp.GetZeroCount()
	for _, count := range counts {
		if math.MaxUint64-total < count {
			return false
		}
		total += count
	}
	// A schema 1 plugin's name makes this point explicit, and the conversion coarsens the scale,
	// which raises the top edge: the bounds it makes must be finite, positive and increasing.
	if !validBounds(explicitBuckets(exp)) {
		return false
	}
	return total == point.GetCount()
}

// explicitBuckets turns exponential buckets into explicit bounds, as the SDK does for a schema 1
// host: one bound per bucket upper edge, at most diagnostics.MaxBounds (a wider range lowers the
// scale), plus the overflow bucket. Zeros count in the first bucket.
func explicitBuckets(exp *lifecyclepb.DiagExpHistogram) ([]float64, []uint64) {
	scale, offset, counts := exp.GetScale(), exp.GetOffset(), exp.GetCounts()
	for len(counts) > diagnostics.MaxBounds {
		scale--
		offset, counts = halveBuckets(offset, counts)
	}
	if len(counts) == 0 {
		return []float64{1}, []uint64{exp.GetZeroCount(), 0}
	}
	bounds := make([]float64, len(counts))
	buckets := make([]uint64, len(counts)+1)
	for i, count := range counts {
		bounds[i] = math.Exp2(math.Ldexp(float64(offset)+float64(i)+1, -int(scale)))
		buckets[i] = count
	}
	buckets[0] += exp.GetZeroCount()
	return bounds, buckets
}

// halveBuckets merges neighbouring buckets: scale s holds in one bucket what scale s+1 holds in two.
func halveBuckets(offset int32, counts []uint64) (int32, []uint64) {
	first := offset >> 1
	last := (int64(offset) + int64(len(counts)) - 1) >> 1
	merged := make([]uint64, last-int64(first)+1)
	for i, count := range counts {
		merged[((offset+int32(i))>>1)-first] += count
	}
	return first, merged
}

func validBounds(bounds []float64, _ []uint64) bool {
	for i, bound := range bounds {
		if !finite(bound) || bound <= 0 || (i > 0 && bound <= bounds[i-1]) {
			return false
		}
	}
	return true
}
