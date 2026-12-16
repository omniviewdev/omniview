package resource

import "github.com/omniviewdev/omniview/internal/telemetry"

// The host's counters for source sessions and for the delivery of their events to windows (viewdata.Delivery): how many upstreams are open for each class of audience and how many readers each has, how
// many lingering, what windows hold and have used of their budgets, and how often the delivery coalesced, dropped or resynced. They are sampled from the state that holds them when
// metrics are collected (internal/telemetry.RegisterSourceViewState), as the metric pipeline's are: nothing here is kept beside the sessions and the deliveries it describes, and
// the only counts that are kept are the three that no state holds, which the delivery keeps (coalesced, dropped, rebuilds).
//
// They are the host's own diagnostics and are told to no window. What a window is told of its own views, that its budget holds them back (HostSourceStatus.Degraded), is told on the
// events of those views, and describes those views only: nothing here is a total that another window's or another audience's sessions add to.

// viewState samples the sessions and the deliveries. It takes the coordinator's lock and then each window's, one at a time, and no lock of a session: what it reads of a session is
// fixed when the session is made, or is read without one (the owner set).
func (sc *sourceCoordinator) viewState() telemetry.SourceViewState {
	state := telemetry.SourceViewState{
		Upstreams: make(map[string]int64), Lingering: make(map[string]int64), Readers: 0, MostReaders: 0, Windows: 0, Degraded: 0,
		HeldBytes: 0, MostHeldBytes: 0, UsedBytes: 0, MostUsedBytes: 0, Coalesced: 0, Dropped: 0, Resyncs: 0,
	}
	sc.mu.Lock()
	for _, s := range sc.sessions {
		class := string(s.audience.Class())
		if s.lingering != nil {
			state.Lingering[class]++
			continue
		}
		// A session with no reader that does not linger is being closed.
		if readers := int64(len(s.ownerSet())); readers > 0 {
			state.Upstreams[class]++
			state.Readers += readers
			state.MostReaders = max(state.MostReaders, readers)
		}
	}
	sc.mu.Unlock()
	delivery := sc.delivery.Stats()
	state.Windows, state.Degraded = delivery.Windows, delivery.Degraded
	state.HeldBytes, state.MostHeldBytes, state.UsedBytes, state.MostUsedBytes = delivery.Held, delivery.HeldMost, delivery.Used, delivery.UsedMost
	state.Coalesced, state.Dropped, state.Resyncs = delivery.Coalesced, delivery.Dropped, delivery.Rebuilds
	return state
}

// observeSourceViews registers the sampling with the metrics, and returns the end of it.
func (sc *sourceCoordinator) observeSourceViews() func() {
	return telemetry.RegisterSourceViewState(sc.viewState)
}
