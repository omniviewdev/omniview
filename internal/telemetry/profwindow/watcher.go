// Package profwindow runs the triggered profiling windows of plan 06 section 2.5: a 30 s window
// in which the host, and the plugin whose spans dominate the trigger, are profiled with mutex
// and block profiling on. A [Watcher] reads every ended span and the stall monitor's stalls and
// raises the triggers; a [Manager] applies the level, the policy and the rate limits, runs the
// window and keeps its profiles in the local profiles directory.
package profwindow

import (
	"context"
	"slices"
	"sync"
	"time"

	sdktrace "go.opentelemetry.io/otel/sdk/trace"

	"github.com/omniviewdev/omniview/telemetry/gen/go/telemetrykeys"
)

// Reason is why a window was asked for. The values are written to the window's record.
type Reason string

// Reasons of a window (plan 06 section 2.5). A user's Record is the slowness capture's own
// window (package capture), which is not rate limited and is kept in the bundle, so it is not a
// reason here.
const (
	// ReasonStall: the stall monitor saw a stall.
	ReasonStall Reason = "stall"
	// ReasonBindingSlow: the p95 of binding calls over the last minute is over the tier's budget.
	ReasonBindingSlow Reason = "binding_slow"
	// ReasonInteractionSlow: three interactions over 500 ms within 60 s.
	ReasonInteractionSlow Reason = "interaction_slow"
)

// Trigger is a request for a window.
type Trigger struct {
	Reason Reason
	// Plugin is the plugin whose spans dominated the last minute; empty when the host alone is to be profiled.
	Plugin string
	At     time.Time
}

// Thresholds of the triggers (plan 06 section 2.5).
const (
	// Horizon is how far back the triggers and the dominant plugin look.
	Horizon = time.Minute
	// SlowInteraction is the length over which an interaction counts as slow.
	SlowInteraction = 500 * time.Millisecond
	// SlowInteractions is how many slow interactions within Horizon raise a trigger.
	SlowInteractions = 3
	// MinBindingSamples is the fewest binding calls within Horizon that a p95 is taken from.
	MinBindingSamples = 20
	// maxBindingSamples bounds the binding calls kept; the oldest go first.
	maxBindingSamples = 4096
	// percentile and percentDiv make 95 %: the rank is the ceiling of n * percentile / percentDiv.
	percentile = 95
	percentDiv = 100
	// evalEvery is the least time between two p95 evaluations.
	evalEvery = 5 * time.Second
)

// Slot size of the per-plugin tally: Horizon holds this many slots.
const (
	slotLength = 5 * time.Second
	slotCount  = int(Horizon / slotLength)
)

// WatcherOptions configures a [Watcher].
type WatcherOptions struct {
	// BindingBudget is the p95 budget of binding calls on this machine's tier (budget binding-p95
	// of perf/budgets.yaml); zero or nil means none, and then no binding trigger is raised.
	BindingBudget func() time.Duration
	// Now is the clock. Default time.Now.
	Now func() time.Time
}

type bindingSample struct {
	at time.Time
	ms float64
}

type tallySlot struct {
	start  time.Time
	byPlug map[string]time.Duration
}

// Watcher is a span processor that raises the triggers of the windows. OnEnd takes a lock for a
// few array writes and allocates only for a new plugin id; it does nothing for a span that is
// neither a binding call, an interaction nor a plugin's.
type Watcher struct {
	budget func() time.Duration
	now    func() time.Time

	mu           sync.Mutex
	sink         func(Trigger)
	bindings     []bindingSample // oldest first from bindHead; spans before bindHead are pruned
	bindHead     int
	lastEval     time.Time
	quietUntil   time.Time
	interactions []time.Time
	slots        [slotCount]tallySlot
}

// NewWatcher returns a Watcher that raises no trigger until [Watcher.SetSink] is called.
func NewWatcher(o WatcherOptions) *Watcher {
	w := &Watcher{budget: o.BindingBudget, now: o.Now} //nolint:exhaustruct // the other fields start at their zero values
	if w.now == nil {
		w.now = time.Now
	}
	return w
}

// SetSink sets where the triggers go. The sink runs on the goroutine that ended the span, with no
// lock held, so it must not block. Nil stops the triggers.
func (w *Watcher) SetSink(sink func(Trigger)) {
	w.mu.Lock()
	w.sink = sink
	w.mu.Unlock()
}

// OnStart implements sdktrace.SpanProcessor.
func (*Watcher) OnStart(context.Context, sdktrace.ReadWriteSpan) {}

// Shutdown implements sdktrace.SpanProcessor.
func (*Watcher) Shutdown(context.Context) error { return nil }

// ForceFlush implements sdktrace.SpanProcessor.
func (*Watcher) ForceFlush(context.Context) error { return nil }

// OnEnd implements sdktrace.SpanProcessor.
func (w *Watcher) OnEnd(s sdktrace.ReadOnlySpan) {
	name := s.Name()
	plugin := pluginOf(s)
	if plugin == "" && name != telemetrykeys.SpanBindingHandle && !isInteraction(name) {
		return
	}
	d := s.EndTime().Sub(s.StartTime())
	now := w.now()
	var fire *Trigger
	w.mu.Lock()
	if plugin != "" {
		w.tallyLocked(now, plugin, d)
	}
	switch {
	case name == telemetrykeys.SpanBindingHandle:
		fire = w.bindingLocked(now, d)
	case isInteraction(name):
		fire = w.interactionLocked(now, d)
	}
	sink := w.sink
	w.mu.Unlock()
	if fire != nil && sink != nil {
		sink(*fire)
	}
}

// isInteraction reports whether name is a page interaction span: ui-next's, or the old page's.
func isInteraction(name string) bool {
	return name == telemetrykeys.SpanUIInteraction || name == telemetrykeys.SpanFrontendInteraction
}

// Stall reports a stall of the named detector that ended with a duration of d. It is the stall
// monitor's OnStall.
func (w *Watcher) Stall(string, time.Duration) {
	now := w.now()
	w.mu.Lock()
	t := Trigger{Reason: ReasonStall, Plugin: w.dominantLocked(now), At: now}
	sink := w.sink
	w.mu.Unlock()
	if sink != nil {
		sink(t)
	}
}

// Dominant returns the plugin whose spans took the most time in the last minute, or "" when no
// plugin ran a span.
func (w *Watcher) Dominant() string {
	now := w.now()
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.dominantLocked(now)
}

func (w *Watcher) tallyLocked(now time.Time, plugin string, d time.Duration) {
	start := now.Truncate(slotLength)
	slot := &w.slots[int(start.UnixNano()/int64(slotLength))%slotCount]
	if !slot.start.Equal(start) {
		slot.start = start
		clear(slot.byPlug)
	}
	if slot.byPlug == nil {
		slot.byPlug = map[string]time.Duration{}
	}
	slot.byPlug[plugin] += d
}

func (w *Watcher) dominantLocked(now time.Time) string {
	total := map[string]time.Duration{}
	for i := range w.slots {
		if s := &w.slots[i]; !s.start.IsZero() && now.Sub(s.start) < Horizon+slotLength && !s.start.After(now) {
			for id, d := range s.byPlug {
				total[id] += d
			}
		}
	}
	best, most := "", time.Duration(0)
	for id, d := range total {
		if d > most || (d == most && id < best) {
			best, most = id, d
		}
	}
	return best
}

// bindingLocked records a binding call and returns a trigger when the p95 of the last minute is
// over the budget.
func (w *Watcher) bindingLocked(now time.Time, d time.Duration) *Trigger {
	w.bindings = append(w.bindings, bindingSample{at: now, ms: float64(d) / float64(time.Millisecond)})
	// Prune on every append: by age, and by count. Moving the head costs nothing; the slice is
	// compacted only when the pruned part is the larger half, so a span pays O(1) on average.
	for w.bindHead < len(w.bindings) &&
		(now.Sub(w.bindings[w.bindHead].at) > Horizon || len(w.bindings)-w.bindHead > maxBindingSamples) {
		w.bindHead++
	}
	if w.bindHead > maxBindingSamples/2 && w.bindHead*2 > len(w.bindings) {
		w.bindings = slices.Delete(w.bindings, 0, w.bindHead)
		w.bindHead = 0
	}
	if now.Sub(w.lastEval) < evalEvery || now.Before(w.quietUntil) || w.budget == nil {
		return nil
	}
	w.lastEval = now
	budget := w.budget()
	if budget <= 0 {
		return nil
	}
	live := w.bindings[w.bindHead:]
	if len(live) < MinBindingSamples {
		return nil
	}
	ms := make([]float64, len(live))
	for i, b := range live {
		ms[i] = b.ms
	}
	slices.Sort(ms)
	// Nearest rank: the smallest value with at least 95 % of the samples at or below it.
	p95 := ms[(len(ms)*percentile+percentDiv-1)/percentDiv-1]
	if p95 <= float64(budget)/float64(time.Millisecond) {
		return nil
	}
	w.quietUntil = now.Add(Horizon)
	return &Trigger{Reason: ReasonBindingSlow, Plugin: w.dominantLocked(now), At: now}
}

// interactionLocked records an interaction and returns a trigger on the third slow one within
// the last minute.
func (w *Watcher) interactionLocked(now time.Time, d time.Duration) *Trigger {
	if d <= SlowInteraction {
		return nil
	}
	cut := 0
	for cut < len(w.interactions) && now.Sub(w.interactions[cut]) > Horizon {
		cut++
	}
	w.interactions = append(slices.Delete(w.interactions, 0, cut), now)
	if len(w.interactions) < SlowInteractions {
		return nil
	}
	w.interactions = w.interactions[:0]
	return &Trigger{Reason: ReasonInteractionSlow, Plugin: w.dominantLocked(now), At: now}
}

// pluginOf returns the plugin a span belongs to: its own omniview.plugin.id attribute, or the
// plugin id of its resource (the spans a plugin sends), else "".
func pluginOf(s sdktrace.ReadOnlySpan) string {
	for _, kv := range s.Attributes() {
		if kv.Key == telemetrykeys.AttrPluginID {
			return kv.Value.AsString()
		}
	}
	if r := s.Resource(); r != nil {
		if v, ok := r.Set().Value(telemetrykeys.AttrPluginID); ok {
			return v.AsString()
		}
	}
	return ""
}
