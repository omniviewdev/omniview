package telemetry

import (
	runtimemetrics "runtime/metrics"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
)

func TestIntervalPeak(t *testing.T) {
	var prev []uint64
	h := runtimemetrics.Float64Histogram{Buckets: []float64{0, .001, .002, .003}, Counts: []uint64{1, 2, 300}}
	check := func(want float64, valid bool) {
		t.Helper()
		peak, ok := intervalPeak(&h, &prev)
		require.Equal(t, valid, ok)
		if ok {
			require.InDelta(t, want, peak, 0)
		}
	}
	check(0, false)
	h.Counts[1]++
	check(.001, true)
	check(0, true)
	h.Counts[0]--
	h.Counts[2]++
	check(0, false)
	check(0, true)
}

func TestProcSamplerPressure(t *testing.T) {
	h := newProcHarness(t)
	h.sample(0)
	h.now = h.now.Add(5 * time.Minute)
	h.sample(1)
	names := []string{"omniview.process.scheduler_delay", "omniview.process.gc_pause"}
	before := h.collect()
	for _, name := range names {
		require.NotContains(t, before, name, "initial and stale intervals only establish baselines")
	}
	h.sample(2)
	after := h.collect()
	for _, name := range names {
		m := after[name]
		require.Equal(t, "ms", m.Unit)
		histogram, ok := m.Data.(metricdata.Histogram[float64])
		require.True(t, ok)
		points := histogram.DataPoints
		require.Len(t, points, 1)
		require.Equal(t, uint64(1), points[0].Count)
		require.Zero(t, points[0].Attributes.Len())
	}
}
