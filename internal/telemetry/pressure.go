package telemetry

import (
	"context"
	runtimemetrics "runtime/metrics"
	"time"

	"go.opentelemetry.io/otel/metric"

	"github.com/omniviewdev/omniview/telemetry/gen/go/telemetrykeys"
)

// runtimePressure shares the process sampler's consent gate, ticker and worker.
// Runtime histograms are cumulative. Keep only one previous count per bucket;
// never replay individual events or mutate the runtime's reusable sample storage.
type runtimePressure struct {
	last     time.Time
	samples  [2]runtimemetrics.Sample
	previous [2][]uint64
	peaks    [2]metric.Float64Histogram
}

func (p *runtimePressure) register(meter metric.Meter) error {
	p.samples[0].Name = "/sched/latencies:seconds"
	p.samples[1].Name = "/sched/pauses/total/gc:seconds"
	var err error
	p.peaks[0], err = meter.Float64Histogram(telemetrykeys.MetricProcessSchedulerDelay, metric.WithUnit(telemetrykeys.MetricProcessSchedulerDelayUnit),
		metric.WithDescription("Lower bound of longest sampled Go runnable delay per process sampling interval; zero if none."))
	if err != nil {
		return err
	}
	p.peaks[1], err = meter.Float64Histogram(telemetrykeys.MetricProcessGCPause, metric.WithUnit(telemetrykeys.MetricProcessGCPauseUnit),
		metric.WithDescription("Lower bound of longest Go GC stop-the-world pause per process sampling interval; zero if none."))
	return err
}

func (p *runtimePressure) sample(ctx context.Context, now time.Time, interval time.Duration) {
	elapsed := now.Sub(p.last)
	valid := !p.last.IsZero() && elapsed > 0 && elapsed <= 2*interval
	p.last = now
	runtimemetrics.Read(p.samples[:])
	for i, s := range p.samples {
		if s.Value.Kind() != runtimemetrics.KindFloat64Histogram {
			p.previous[i] = nil
			continue
		}
		peak, ok := intervalPeak(s.Value.Float64Histogram(), &p.previous[i])
		if valid && ok {
			p.peaks[i].Record(ctx, peak*float64(time.Second/time.Millisecond))
		}
	}
}

// Runtime bucket edges are fixed for the life of the process. A reset in any
// bucket invalidates the entire interval, even if another bucket increased.
func intervalPeak(h *runtimemetrics.Float64Histogram, prev *[]uint64) (float64, bool) {
	if len(*prev) != len(h.Counts) {
		*prev = append((*prev)[:0], h.Counts...)
		return 0, false
	}
	var peak float64
	valid := true
	for i, n := range h.Counts {
		before := (*prev)[i]
		if n < before {
			valid = false
		} else if n > before {
			peak = max(0, h.Buckets[i])
		}
		(*prev)[i] = n
	}
	return peak, valid
}
