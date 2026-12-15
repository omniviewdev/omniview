package telemetry

import (
	"context"
	"sync"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

// SourceViewState is the state of the host's source sessions and of the delivery of their events to windows. It is sampled when metrics are collected, as PipelineState is, from the state
// that holds it. The three counts that no state holds (Coalesced, Dropped and Resyncs, which say what the delivery did) are kept by the delivery, once, and read here.
//
// It says nothing of any one caller: the upstreams are counted by the class of their audience ("person", "plugin", "agent" or "automation") and the windows by their number, and a
// window is never named. It is for the host's own diagnostics. What a window is told of its own views is told on the events of those views.
type SourceViewState struct {
	// Upstreams are the source sessions that have a reader, and Lingering those that have none and stay open for a reader that may return, by the class of their audience.
	Upstreams, Lingering map[string]int64
	// Readers are the owners that read the sessions that have one, added over those sessions, and MostReaders is the greatest number of owners that one session has.
	Readers, MostReaders int64
	// Windows are the windows that have a delivery, and Degraded those of them that are over their budget for bytes.
	Windows, Degraded int64
	// HeldBytes are the bytes that windows have been given and not yet been told, and UsedBytes the bytes of their burst that they have used. MostHeldBytes and MostUsedBytes are the
	// greatest of either for one window.
	HeldBytes, MostHeldBytes, UsedBytes, MostUsedBytes int64
	// Coalesced counts events told in a batch with another, Dropped events let go that a window was still to be told, and Resyncs views that were built again because the host could not
	// keep up with them or was asked to. Dropped is 0 for a native window.
	Coalesced, Dropped, Resyncs int64
}

// sourceViewRegistry is the sources of the state that the metrics sample. The metrics hold it, so the sources end with them.
type sourceViewRegistry struct {
	mu      sync.Mutex
	next    uint64
	sources map[uint64]func() SourceViewState
}

func newSourceViewRegistry() *sourceViewRegistry {
	return &sourceViewRegistry{mu: sync.Mutex{}, next: 0, sources: make(map[uint64]func() SourceViewState)}
}

// add registers the source and returns the function that takes it out again.
func (r *sourceViewRegistry) add(source func() SourceViewState) func() {
	r.mu.Lock()
	r.next++
	id := r.next
	r.sources[id] = source
	r.mu.Unlock()
	return func() {
		r.mu.Lock()
		delete(r.sources, id)
		r.mu.Unlock()
	}
}

// RegisterSourceViewState registers a source of the state of the source sessions, which is sampled each time metrics are collected until the returned function is called. It holds no
// state of its own: a source that is not registered is not counted, and one that was unregistered leaves nothing behind. Before the metrics exist there is nothing to sample it, and
// the returned function does nothing.
func RegisterSourceViewState(source func() SourceViewState) func() {
	m := activeMetrics.Load()
	if m == nil {
		return func() {}
	}
	return m.sourceViews.add(source)
}

// sample adds the state of every registered source.
func (r *sourceViewRegistry) sample() SourceViewState {
	total := SourceViewState{
		Upstreams: make(map[string]int64), Lingering: make(map[string]int64), Readers: 0, MostReaders: 0, Windows: 0, Degraded: 0,
		HeldBytes: 0, MostHeldBytes: 0, UsedBytes: 0, MostUsedBytes: 0, Coalesced: 0, Dropped: 0, Resyncs: 0,
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, source := range r.sources {
		state := source()
		for class, n := range state.Upstreams {
			total.Upstreams[class] += n
		}
		for class, n := range state.Lingering {
			total.Lingering[class] += n
		}
		total.Readers += state.Readers
		total.MostReaders = max(total.MostReaders, state.MostReaders)
		total.Windows += state.Windows
		total.Degraded += state.Degraded
		total.HeldBytes += state.HeldBytes
		total.MostHeldBytes = max(total.MostHeldBytes, state.MostHeldBytes)
		total.UsedBytes += state.UsedBytes
		total.MostUsedBytes = max(total.MostUsedBytes, state.MostUsedBytes)
		total.Coalesced += state.Coalesced
		total.Dropped += state.Dropped
		total.Resyncs += state.Resyncs
	}
	return total
}

// registerSourceViewMeasurements makes the instruments that report the sampled state. They are observed from the sources when collected and hold no value between.
func registerSourceViewMeasurements(meter metric.Meter, registry *sourceViewRegistry) error {
	upstreams, err := meter.Int64ObservableGauge("omniview.source.upstreams", metric.WithUnit("{item}"),
		metric.WithDescription("Open source sessions by the class of their audience, with a reader or lingering with none"))
	if err != nil {
		return err
	}
	readers, err := meter.Int64ObservableGauge("omniview.source.readers", metric.WithUnit("{item}"),
		metric.WithDescription("Owners that read source sessions: summed over the sessions that have a reader, and the most one session has"))
	if err != nil {
		return err
	}
	share, err := meter.Float64ObservableGauge("omniview.source.share_ratio", metric.WithUnit("{ratio}"),
		metric.WithDescription("Readers over the source sessions that have a reader: how many owners one upstream serves"))
	if err != nil {
		return err
	}
	windows, err := meter.Int64ObservableGauge("omniview.source.windows", metric.WithUnit("{item}"),
		metric.WithDescription("Windows that have a delivery of source view events, and those over their budget for bytes"))
	if err != nil {
		return err
	}
	bytes, err := meter.Int64ObservableGauge("omniview.source.window.bytes", metric.WithUnit("By"),
		metric.WithDescription("Bytes given to windows and not yet told, and bytes of their burst that they have used: summed over windows, and the most one window has"))
	if err != nil {
		return err
	}
	deliveries, err := meter.Int64ObservableCounter("omniview.source.deliveries", metric.WithUnit("{event}"),
		metric.WithDescription("Source view events told in a batch with another (coalesced), let go though a window was to be told them (dropped, which is 0 for a native window), and views built again (resync)"))
	if err != nil {
		return err
	}
	_, err = meter.RegisterCallback(func(_ context.Context, o metric.Observer) error {
		state := registry.sample()
		var reading int64
		for _, class := range sourceViewClasses(state) {
			o.ObserveInt64(upstreams, state.Upstreams[class], metric.WithAttributes(attribute.String("audience", class), attribute.String("state", "reading")))
			o.ObserveInt64(upstreams, state.Lingering[class], metric.WithAttributes(attribute.String("audience", class), attribute.String("state", "lingering")))
			reading += state.Upstreams[class]
		}
		o.ObserveInt64(readers, state.Readers, metric.WithAttributes(attribute.String("stat", "total")))
		o.ObserveInt64(readers, state.MostReaders, metric.WithAttributes(attribute.String("stat", "most")))
		var ratio float64
		if reading > 0 {
			ratio = float64(state.Readers) / float64(reading)
		}
		o.ObserveFloat64(share, ratio)
		o.ObserveInt64(windows, state.Windows, metric.WithAttributes(attribute.String("state", "open")))
		o.ObserveInt64(windows, state.Degraded, metric.WithAttributes(attribute.String("state", "degraded")))
		for _, point := range []struct {
			state, stat string
			value       int64
		}{
			{"held", "total", state.HeldBytes}, {"held", "most", state.MostHeldBytes}, {"used", "total", state.UsedBytes}, {"used", "most", state.MostUsedBytes},
		} {
			o.ObserveInt64(bytes, point.value, metric.WithAttributes(attribute.String("state", point.state), attribute.String("stat", point.stat)))
		}
		o.ObserveInt64(deliveries, state.Coalesced, metric.WithAttributes(attribute.String("kind", "coalesced")))
		o.ObserveInt64(deliveries, state.Dropped, metric.WithAttributes(attribute.String("kind", "dropped")))
		o.ObserveInt64(deliveries, state.Resyncs, metric.WithAttributes(attribute.String("kind", "resync")))
		return nil
	}, upstreams, readers, share, windows, bytes, deliveries)
	return err
}

// sourceViewClasses are the audience classes that the sampled state has anything for, each once.
func sourceViewClasses(state SourceViewState) []string {
	classes := make([]string, 0, len(state.Upstreams)+len(state.Lingering))
	seen := make(map[string]bool, len(state.Upstreams)+len(state.Lingering))
	for _, counts := range []map[string]int64{state.Upstreams, state.Lingering} {
		for class := range counts {
			if !seen[class] {
				seen[class] = true
				classes = append(classes, class)
			}
		}
	}
	return classes
}
