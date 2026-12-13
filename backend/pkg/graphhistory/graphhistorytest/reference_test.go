package graphhistorytest_test

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory/graphhistorytest"
)

// mutation is a way for the reference to break one sentence of the contract. The kit is tested by running it against the reference as it is,
// which must pass every sentence, and against each mutation, which must fail the sentence that it breaks: a sentence that nothing can make
// fail tests nothing.
type mutation int

const (
	mutNone mutation = iota
	mutNoEvent
	mutEventBeforeCommit
	mutMissesPopulation
	mutNamesNoChange
	mutNoOverflow
	mutSettledIsClock
	mutSettledGoesBack
	mutSettledAfterClock
	mutSettledOverAll
	mutSettledNotCanonical
	mutPromptnessIgnored
	mutInvalidAccepted
	mutDropsHeldOnSwitch
	mutLiveNeedsFlush
	mutNoFrameBeforeSettled
	mutDropsPastBound
	mutObservationNotNamed
	mutActionSkipDenied
	mutActionLeakyLinks
	mutActionForgetOnReconnect
	mutActionPageTiesReverse
	mutActionKeepsExpired
	mutActionClearExposesPartial
	mutActionClearAcceptsOldFence
	mutActionUsesWallStart
	mutActionIgnoresPageBytes
)

const referenceStart = 1_700_000_000_000_000

// reference is an in-memory history that records the frames it is given and keeps the versions of what they say, and follows the contract
// of the commit event, the instant an answer is complete up to and the promptness, so that the kit has an implementation to pass.
type reference struct {
	graphhistory.Backend
	mu       sync.Mutex
	mutation mutation
	level    graphhistory.Promptness
	now      int64
	last     map[graphhistory.Population]int64
	held     []frame
	holding  map[graphhistory.Population]bool
	staged   map[graphhistory.Population][]graphhistory.Upsert
	versions map[graphhistory.Ref][]refVersion
	actions  referenceActionHistory
	handler  func(graphhistory.Event)
	queue    chan graphhistory.Event
	done     chan struct{}
	closed   bool
	reads    int
}

type frame struct {
	population graphhistory.Population
	stamp      int64
	upserts    []graphhistory.Upsert
	removes    []graphhistory.Remove
	empty      bool
	// observes says that the frame began or ended the observation of the population: a reset, or a complete snapshot.
	observes bool
}

type refVersion struct {
	from   int64
	labels map[string]string
	closed bool
}

func newReference(mutation mutation) *reference {
	capacity := 1 << 16
	if mutation == mutDropsPastBound {
		capacity = 4
	}
	r := &reference{
		Backend: graphhistory.NewUnavailable(graphhistory.ReasonFile), mutation: mutation, level: graphhistory.PromptnessLive, now: referenceStart,
		last: make(map[graphhistory.Population]int64), holding: make(map[graphhistory.Population]bool), staged: make(map[graphhistory.Population][]graphhistory.Upsert),
		versions: make(map[graphhistory.Ref][]refVersion), actions: newReferenceActionHistory(),
		queue: make(chan graphhistory.Event, capacity), done: make(chan struct{}),
	}
	go r.deliver()
	return r
}

func (r *reference) deliver() {
	defer close(r.done)
	for event := range r.queue {
		r.mu.Lock()
		handler := r.handler
		r.mu.Unlock()
		if handler != nil {
			handler(event)
		}
	}
}

func instant(micros int64) graphhistory.Instant { return graphhistory.InstantFromMicros(micros) }

func (r *reference) tickLocked() int64 {
	r.now++
	return r.now
}

// pass makes time pass for the reference.
func (r *reference) pass() {
	r.mu.Lock()
	r.now += 1000
	r.mu.Unlock()
}

func (r *reference) SetEventHandler(handler func(graphhistory.Event)) {
	r.mu.Lock()
	r.handler = handler
	r.mu.Unlock()
}

func (r *reference) Clock() graphhistory.Instant {
	r.mu.Lock()
	defer r.mu.Unlock()
	return instant(r.now)
}

func (r *reference) BeginSnapshot(population graphhistory.Population) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.staged[population] = nil
	return nil
}

func (r *reference) SnapshotPart(population graphhistory.Population, upserts []graphhistory.Upsert) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.staged[population] = append(r.staged[population], upserts...)
	return nil
}

func (r *reference) EndSnapshot(population graphhistory.Population, complete bool) error {
	r.mu.Lock()
	upserts := r.staged[population]
	delete(r.staged, population)
	r.mu.Unlock()
	return r.accept(frame{population: population, upserts: upserts, observes: complete})
}

func (r *reference) Update(population graphhistory.Population, upserts []graphhistory.Upsert, removes []graphhistory.Remove) error {
	return r.accept(frame{population: population, upserts: upserts, removes: removes, empty: len(upserts) == 0 && len(removes) == 0})
}

func (r *reference) Reset(population graphhistory.Population, _ graphhistory.ResetReason) error {
	return r.accept(frame{population: population, empty: true, observes: true})
}

// accept stamps a frame and commits it when the sink commits as it comes, or holds it.
func (r *reference) accept(f frame) error {
	r.mu.Lock()
	f.stamp = r.tickLocked()
	r.last[f.population] = f.stamp
	commits := r.level == graphhistory.PromptnessLive && !r.holding[f.population] && r.mutation != mutLiveNeedsFlush
	if !commits {
		r.held = append(r.held, f)
		r.mu.Unlock()
		return nil
	}
	if r.mutation == mutEventBeforeCommit {
		// The handler is called before the frame is committed, on the goroutine of the frame call, which is two ways of breaking the contract.
		handler := r.handler
		r.mu.Unlock()
		if handler != nil {
			handler(graphhistory.Event{Kind: graphhistory.EventCommitted, Populations: []graphhistory.Population{f.population}})
		}
		r.mu.Lock()
	}
	changed := r.applyLocked([]frame{f})
	r.mu.Unlock()
	if r.mutation != mutEventBeforeCommit {
		r.announce(changed)
	}
	return nil
}

// applyLocked commits frames in order and lists the populations whose reads changed.
func (r *reference) applyLocked(frames []frame) []graphhistory.Population {
	var changed []graphhistory.Population
	note := func(population graphhistory.Population) {
		if !slices.Contains(changed, population) {
			changed = append(changed, population)
		}
	}
	for _, f := range frames {
		if f.empty && r.mutation == mutNamesNoChange || f.observes && r.mutation != mutObservationNotNamed {
			note(f.population)
		}
		for _, upsert := range f.upserts {
			if r.applyUpsertLocked(f, upsert) || r.mutation == mutNamesNoChange {
				note(f.population)
			}
		}
		for _, remove := range f.removes {
			if r.applyRemoveLocked(f, remove) {
				note(f.population)
			}
		}
	}
	return changed
}

// applyUpsertLocked gives a resource the content of an upsert, and says whether that opened a version: content that the live version has opens none.
func (r *reference) applyUpsertLocked(f frame, upsert graphhistory.Upsert) bool {
	key := graphhistory.Ref{Environment: f.population.Environment, Type: f.population.Type, Scope: upsert.Scope, Name: upsert.Name}
	history := r.versions[key]
	if n := len(history); n > 0 && !history[n-1].closed && slices.Equal(labelPairs(history[n-1].labels), labelPairs(upsert.Labels)) {
		return false
	}
	r.versions[key] = append(history, refVersion{from: f.stamp, labels: upsert.Labels, closed: false})
	return true
}

// applyRemoveLocked ends a resource, and says whether it had a version to end.
func (r *reference) applyRemoveLocked(f frame, remove graphhistory.Remove) bool {
	key := graphhistory.Ref{Environment: f.population.Environment, Type: f.population.Type, Scope: remove.Scope, Name: remove.Name}
	history := r.versions[key]
	if len(history) == 0 {
		return false
	}
	history[len(history)-1].closed = true
	return true
}

func labelPairs(labels map[string]string) []string {
	pairs := make([]string, 0, len(labels))
	for key, value := range labels {
		pairs = append(pairs, key+"="+value)
	}
	slices.Sort(pairs)
	return pairs
}

// announce sends the event of a commit: the populations it changed, or the environments of them when they are more than an event holds.
func (r *reference) announce(changed []graphhistory.Population) {
	if len(changed) == 0 || r.mutation == mutNoEvent {
		return
	}
	event := graphhistory.Event{Kind: graphhistory.EventCommitted}
	switch {
	case r.mutation == mutMissesPopulation:
		event.Populations = changed[:1]
	case len(changed) > graphhistory.MaxAllow && r.mutation != mutNoOverflow:
		for _, population := range changed {
			if !slices.Contains(event.Overflow, population.Environment) {
				event.Overflow = append(event.Overflow, population.Environment)
			}
		}
	default:
		event.Populations = changed
	}
	if r.mutation == mutDropsPastBound {
		// A sink that cannot keep up with its handler drops what comes past a bound, and says nothing of it.
		select {
		case r.queue <- event:
		default:
		}
		return
	}
	r.queue <- event
}

func (r *reference) Flush(context.Context) error {
	r.mu.Lock()
	var keep, commit []frame
	for _, f := range r.held {
		if r.holding[f.population] {
			keep = append(keep, f)
		} else {
			commit = append(commit, f)
		}
	}
	r.held = keep
	changed := r.applyLocked(commit)
	r.mu.Unlock()
	r.announce(changed)
	return nil
}

func (r *reference) Close(context.Context) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.closed {
		r.closed = true
		close(r.queue)
	}
	return nil
}

func (r *reference) Info(context.Context) (graphhistory.Info, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	level := r.level
	if r.mutation == mutPromptnessIgnored {
		level = graphhistory.PromptnessLive
	}
	return graphhistory.Info{Available: true, Version: "reference", Promptness: level}, nil
}

func (r *reference) SetPromptness(level graphhistory.Promptness) error {
	r.mu.Lock()
	if !level.Valid() && r.mutation != mutInvalidAccepted {
		r.mu.Unlock()
		return fmt.Errorf("%w: %q is not a level", graphhistory.ErrInvalid, level)
	}
	if r.mutation == mutPromptnessIgnored {
		r.mu.Unlock()
		return nil
	}
	r.level = level
	var changed []graphhistory.Population
	if level == graphhistory.PromptnessLive && r.mutation != mutLiveNeedsFlush {
		var keep, commit []frame
		for _, f := range r.held {
			if r.holding[f.population] {
				keep = append(keep, f)
			} else {
				commit = append(commit, f)
			}
		}
		r.held = keep
		if r.mutation == mutDropsHeldOnSwitch {
			commit = nil
		}
		changed = r.applyLocked(commit)
	}
	r.mu.Unlock()
	r.announce(changed)
	return nil
}

// hold holds back the frames of populations until the function that is returned is called.
func (r *reference) hold(populations ...graphhistory.Population) func() {
	r.mu.Lock()
	for _, population := range populations {
		r.holding[population] = true
	}
	r.mu.Unlock()
	return func() {
		r.mu.Lock()
		for _, population := range populations {
			delete(r.holding, population)
		}
		r.mu.Unlock()
		_ = r.Flush(context.Background())
	}
}

func covered(allow []graphhistory.Population, population graphhistory.Population) bool {
	return slices.ContainsFunc(allow, func(admitted graphhistory.Population) bool {
		return admitted.Environment == population.Environment && admitted.Type == population.Type && (admitted.Scope == "" || admitted.Scope == population.Scope)
	})
}

// settledLocked is the instant an answer for a list is complete up to, taken before the read begins.
func (r *reference) settledLocked(allow []graphhistory.Population) graphhistory.Instant {
	r.reads++
	switch r.mutation {
	case mutSettledNotCanonical:
		return "007"
	case mutSettledIsClock:
		return instant(r.now)
	case mutSettledAfterClock:
		return instant(r.now + 5000)
	case mutNone, mutNoEvent, mutEventBeforeCommit, mutMissesPopulation, mutNamesNoChange, mutNoOverflow, mutSettledGoesBack, mutSettledOverAll,
		mutPromptnessIgnored, mutInvalidAccepted, mutDropsHeldOnSwitch, mutLiveNeedsFlush, mutNoFrameBeforeSettled, mutDropsPastBound, mutObservationNotNamed,
		mutActionSkipDenied, mutActionLeakyLinks, mutActionForgetOnReconnect, mutActionPageTiesReverse, mutActionKeepsExpired, mutActionClearExposesPartial,
		mutActionClearAcceptsOldFence, mutActionUsesWallStart, mutActionIgnoresPageBytes:
	}
	settled := r.now
	oldest := int64(0)
	for _, f := range r.held {
		if (r.mutation == mutSettledOverAll || covered(allow, f.population)) && (oldest == 0 || f.stamp < oldest) {
			oldest = f.stamp
		}
	}
	if oldest != 0 {
		settled = oldest - 1
	} else {
		var latest int64
		for population, stamp := range r.last {
			if covered(allow, population) {
				latest = max(latest, stamp)
			}
		}
		if latest != 0 {
			settled = latest
		}
	}
	if r.mutation == mutNoFrameBeforeSettled {
		settled = referenceStart
	}
	if r.mutation == mutSettledGoesBack && r.reads%2 == 0 {
		settled -= 5000
	}
	return instant(settled)
}

func (r *reference) History(_ context.Context, query graphhistory.HistoryQuery) (graphhistory.HistoryResult, error) {
	if err := graphhistory.ValidateAllow(query.Allow); err != nil {
		return graphhistory.HistoryResult{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	settled := r.settledLocked(query.Allow)
	var result graphhistory.HistoryResult
	result.Settled = settled
	if !covered(query.Allow, graphhistory.Population{Environment: query.Node.Environment, Type: query.Node.Type, Scope: query.Node.Scope}) {
		return result, nil
	}
	history := r.versions[query.Node]
	for i := len(history) - 1; i >= 0; i-- {
		result.Versions = append(result.Versions, graphhistory.Version{From: instant(history[i].from), Labels: history[i].labels})
	}
	return result, nil
}

func (r *reference) Neighbourhood(_ context.Context, query graphhistory.NeighbourhoodQuery) (graphhistory.NeighbourhoodResult, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return graphhistory.NeighbourhoodResult{Settled: r.settledLocked(query.Allow)}, nil
}

func (r *reference) Find(_ context.Context, query graphhistory.FindQuery) (graphhistory.FindResult, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return graphhistory.FindResult{Settled: r.settledLocked(query.Allow)}, nil
}

func (r *reference) Changes(_ context.Context, query graphhistory.ChangesQuery) (graphhistory.ChangesResult, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return graphhistory.ChangesResult{Settled: r.settledLocked(query.Allow)}, nil
}

func (r *reference) Coverage(_ context.Context, query graphhistory.CoverageQuery) (graphhistory.CoverageResult, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return graphhistory.CoverageResult{Settled: r.settledLocked(query.Allow)}, nil
}

func (r *reference) Catalog(_ context.Context, query graphhistory.CatalogQuery) (graphhistory.CatalogResult, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return graphhistory.CatalogResult{Settled: r.settledLocked(query.Allow)}, nil
}

// harness is the kit's harness for a reference with a mutation.
func harness(mutation mutation) graphhistorytest.Harness {
	var opened *reference
	return graphhistorytest.Harness{
		Open: func(t graphhistorytest.T) graphhistory.Backend {
			ref := newReference(mutation)
			opened = ref
			if test, ok := t.(interface{ Cleanup(func()) }); ok {
				test.Cleanup(func() {
					_ = ref.Close(context.Background())
					<-ref.done
				})
			}
			return ref
		},
		Pass: func() { opened.pass() },
		Hold: func(_ graphhistorytest.T, _ graphhistory.Backend, populations ...graphhistory.Population) func() {
			return opened.hold(populations...)
		},
		Quiet:   10 * time.Millisecond,
		Timeout: 400 * time.Millisecond,
	}
}
