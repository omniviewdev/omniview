package graphhistorytest

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

const (
	// referenceStart is the first instant of the clock of a reference, in microseconds.
	referenceStart = 1_700_000_000_000_000
	// referenceStep is how far [Reference.Pass] moves the clock.
	referenceStep = time.Millisecond
	// eventQueueSize is how many events a reference holds for a handler that has not taken them yet, and brokenQueueSize how many it
	// holds when it is broken to drop what comes past a bound or to wait for the handler: a reference that holds as many as it may keeps the
	// environments of the commits that come after as overflowed, and never waits.
	eventQueueSize  = 1 << 10
	brokenQueueSize = 4
	// settledSlip is how far a broken reference moves the instant an answer is complete up to.
	settledSlip = 5000
	// notCanonical is text that is not an instant in canonical form, which a broken reference answers for the instant of a read.
	notCanonical = "007"
	// referenceTimeout is how long the kit waits for what a reference does on goroutines of its own, and for a reference to tell its handler of what it
	// announced.
	referenceTimeout = 400 * time.Millisecond
)

// Reference is an in-memory graph history that keeps the contract of the seam. It records the frames it is given as versions of
// resources, relationships between them and the periods in which each population was observed, and answers every read of
// [graphhistory.Reader] from them: History, ActionRuns, Neighbourhood, Find, Changes, Coverage, Statement and Catalog. The kit runs
// against it and so do the tests and the benchmarks of the host that need a history to read.
//
// It is a reference and not a store: a read takes one lock and walks maps, and nothing is written to a file. Its clock is logical: each
// frame is stamped one microsecond after the one before it, and [Reference.Advance] moves the clock on. It holds nothing the seam cannot
// say, so keys, paths and diffs come with the seam that has them. It keeps [Reference.Redact], for what a removal of details does to a version
// and to the attributes of an edge. The calls of maintenance that the kit does not test (Usage and Compact) answer as a history that is
// unavailable does.
//
// A listing is open from BeginSnapshot to its end or to a reset. While it is open, named holds the resources that it names: those of its
// parts, which commit as frames of their own, and those of the changes that arrive meanwhile. A reference that is broken to commit a listing
// whole at its end keeps the parts in staged until then.
type Reference struct {
	// Backend answers the calls of maintenance that the reference does not keep.
	graphhistory.Backend

	mu       sync.Mutex
	mutation mutation
	level    graphhistory.Promptness
	now      int64
	last     map[graphhistory.Population]int64
	held     []frame
	holding  map[graphhistory.Population]int
	staged   map[graphhistory.Population][]graphhistory.Upsert
	named    map[graphhistory.Population]map[graphhistory.Ref]struct{}
	graph    graph
	actions  actionHistory
	rules    []graphhistory.KeyLinkRule
	ruleBy   rulesIn
	caps     map[graphhistory.Environment]int64
	closed   bool
	closing  bool
	reads    int
	given    int
	// planned are the statements that a reference broken to reuse a plan keeps.
	planned map[string]bool

	handler atomic.Pointer[func(graphhistory.Event)]
	queue   chan graphhistory.Event
	stop    chan struct{}
	done    chan struct{}
	started bool
	// owing counts the events that the handler is owed, which Drain waits for.
	owing *tally
	// spilled are the environments of the commits that came while the queue of events was full, each once, which spillMu guards: the handler is told that they
	// overflowed when it has taken the events that it was given, and no commit is dropped or waits for it.
	spillMu sync.Mutex
	spilled []graphhistory.Environment
}

// frame is what the sink was given for one population, stamped when it was given.
type frame struct {
	population graphhistory.Population
	stamp      int64
	kind       frameKind
	// complete says that a snapshot was exhaustive.
	complete bool
	upserts  []graphhistory.Upsert
	removes  []graphhistory.Remove
	// named are the resources that the listing a frame ends names: its parts and the changes that arrived while it was open.
	named map[graphhistory.Ref]struct{}
}

// frameKind says what a frame is.
type frameKind int

const (
	// frameUpdate is a change that a source reported.
	frameUpdate frameKind = iota
	// framePart is a part of a listing, which commits as it comes, in order with the changes that arrive while the listing is open.
	framePart
	// frameSnapshot is the end of a listing: it closes the resources that no part and no change named when the listing was exhaustive, and
	// begins the observation of the population.
	frameSnapshot
	// frameReset ends the observation of a population, and the listing that is open.
	frameReset
)

// NewReference returns an empty reference that commits what it is given as it comes, as a live sink does.
func NewReference() *Reference { return newReference(mutNone) }

func newReference(m mutation) *Reference {
	capacity := eventQueueSize
	if m == mutDropsPastBound || m == mutWaitsForHandler {
		capacity = brokenQueueSize
	}
	// A sink is live until it is told another level. A reference that is broken to start economical holds what it is given until it is flushed.
	level := graphhistory.PromptnessLive
	if m == mutDefaultsToEconomy {
		level = graphhistory.PromptnessEconomy
	}
	return &Reference{
		Backend: graphhistory.NewUnavailable(graphhistory.ReasonFile), mu: sync.Mutex{}, mutation: m,
		level: level, now: referenceStart,
		last: make(map[graphhistory.Population]int64), held: nil, holding: make(map[graphhistory.Population]int),
		staged: make(map[graphhistory.Population][]graphhistory.Upsert),
		named:  make(map[graphhistory.Population]map[graphhistory.Ref]struct{}),
		graph:  newGraph(m), actions: newActionHistory(), rules: nil, ruleBy: newRules(nil), caps: make(map[graphhistory.Environment]int64),
		closed: false, reads: 0, given: 0,
		handler: atomic.Pointer[func(graphhistory.Event)]{}, queue: make(chan graphhistory.Event, capacity),
		stop: make(chan struct{}), done: make(chan struct{}), started: false, closing: false, spillMu: sync.Mutex{}, spilled: nil, owing: newTally(),
	}
}

func instant(micros int64) graphhistory.Instant { return graphhistory.InstantFromMicros(micros) }

// tickLocked returns the stamp of the next thing that happens.
func (r *Reference) tickLocked() int64 {
	r.now++
	return r.now
}

// Advance makes time pass: the next frame is stamped later by d, to the microsecond. A duration that is not positive passes none: the clock never goes back,
// so that the stamps of the frames and the fences that Clock gives stay in the order they were given in.
func (r *Reference) Advance(d time.Duration) {
	r.mu.Lock()
	r.now += max(0, d.Microseconds())
	r.mu.Unlock()
}

// Pass makes a little time pass, so that two frames given one after the other are stamped apart.
func (r *Reference) Pass() { r.Advance(referenceStep) }

// Hold holds back the frames of populations until the function that is returned is called. A population that is held commits nothing,
// whatever the promptness, and the frames of every other commit as they would. A population that two calls hold is held until both of them have been released,
// and a function that is called again releases nothing more. What a release lets commit is what the promptness commits: a live reference writes the frames that were
// held back, and an economical one keeps them, with every other, until it is flushed.
func (r *Reference) Hold(populations ...graphhistory.Population) func() {
	r.mu.Lock()
	for _, population := range populations {
		r.holding[population]++
	}
	r.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			r.mu.Lock()
			for _, population := range populations {
				if r.holding[population] > 1 {
					r.holding[population]--
				} else {
					delete(r.holding, population)
				}
			}
			live := r.level == graphhistory.PromptnessLive && !r.is(mutLiveNeedsFlush)
			r.mu.Unlock()
			if live {
				_ = r.Flush(context.Background())
			}
		})
	}
}

// SetEventHandler installs the function that hears of the commits. The handler is called from a goroutine of the reference.
func (r *Reference) SetEventHandler(handler func(graphhistory.Event)) {
	r.handler.Store(&handler)
	r.mu.Lock()
	start := !r.started && !r.closed
	r.started = r.started || start
	r.mu.Unlock()
	if start {
		go r.deliver()
	}
}

// deliver calls the handler for every event, in the order they were queued, and then for the environments of the commits that did not fit in the queue, and ends
// when the reference is closed.
func (r *Reference) deliver() {
	defer close(r.done)
	defer r.owing.end()
	for {
		select {
		case event := <-r.queue:
			r.tell(event)
			r.owing.owe(-1)
			r.tellSpilled()
		case <-r.stop:
			for {
				select {
				case event := <-r.queue:
					r.tell(event)
					r.owing.owe(-1)
				default:
					r.tellSpilled()
					return
				}
			}
		}
	}
}

// tellSpilled tells the handler that the environments of the commits that came while its queue was full overflowed: it names no population of them. The overflow of
// all of them is one event, and is owed until the handler has been told of it.
func (r *Reference) tellSpilled() {
	r.spillMu.Lock()
	spilled := r.spilled
	r.spilled = nil
	r.spillMu.Unlock()
	if len(spilled) > 0 {
		r.tell(committed(nil, spilled))
		r.owing.owe(-1)
	}
}

func (r *Reference) tell(event graphhistory.Event) {
	if handler := r.handler.Load(); handler != nil && *handler != nil {
		(*handler)(event)
	}
}

// wait returns when the goroutine that calls the handler has ended, after Close.
func (r *Reference) wait() {
	r.mu.Lock()
	started := r.started
	r.mu.Unlock()
	if started {
		<-r.done
	}
}

// Clock returns an instant later than the stamp of every frame given so far, and earlier than the stamp of every frame given after.
func (r *Reference) Clock() graphhistory.Instant {
	r.mu.Lock()
	defer r.mu.Unlock()
	return instant(r.tickLocked())
}

// checkFrameLocked refuses a call about a population that no frame can carry or that the reference has not been told of.
func (r *Reference) checkFrameLocked(population graphhistory.Population) error {
	if r.closed || r.closing {
		return graphhistory.ErrClosed
	}
	if err := population.Validate(); err != nil {
		return err
	}
	if r.graph.environments[population.Environment] == nil {
		r.sendLocked(graphhistory.Event{
			Kind: graphhistory.EventRelist, Population: population, Relist: graphhistory.RelistUnknownEnvironment,
			Err: nil, Populations: nil, Overflow: nil,
		})
		return graphhistory.ErrRelist
	}
	return nil
}

// BeginSnapshot opens a listing of the population. The listing that was open, if one was, is left: what its parts gave is recorded, and the
// resources that it named are not named by the new one.
func (r *Reference) BeginSnapshot(population graphhistory.Population) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.checkFrameLocked(population); err != nil {
		return err
	}
	delete(r.staged, population)
	r.named[population] = make(map[graphhistory.Ref]struct{})
	return nil
}

// SnapshotPart commits the resources of a part as a frame of their own, in the order of the frames before and after it, and names them for
// the listing. A part of a listing that is not open is not recorded.
func (r *Reference) SnapshotPart(population graphhistory.Population, upserts []graphhistory.Upsert) error {
	if err := r.validateUpserts(upserts); err != nil {
		return err
	}
	if err := r.inScope(population, upserts, nil); err != nil {
		return err
	}
	return r.accept(frame{
		population: population, stamp: 0, kind: framePart, complete: false, upserts: upserts, removes: nil, named: nil,
	}, func(f *frame) bool {
		if r.named[population] == nil {
			return false
		}
		if r.is(mutPartsWaitForEnd) {
			// The parts wait for the end of the listing, and are committed with its stamp, after what came while it was open.
			r.staged[population] = append(r.staged[population], f.upserts...)
			return false
		}
		return true
	})
}

// EndSnapshot ends the listing that is open. When the listing was exhaustive, the resources that no part and no change of it named are
// closed, and the population is observed from the stamp of the end. An end with no listing open is not recorded: it names nothing, and so
// would close everything the population holds.
func (r *Reference) EndSnapshot(population graphhistory.Population, complete bool) error {
	return r.accept(frame{
		population: population, stamp: 0, kind: frameSnapshot, complete: complete, upserts: nil, removes: nil, named: nil,
	}, func(f *frame) bool {
		open := r.named[population]
		if open == nil && !r.is(mutEndWithNothingOpenCloses) {
			return false
		}
		f.named = open
		if parts := r.staged[population]; len(parts) > 0 {
			f.upserts = parts
			for i := range parts {
				open[graphhistory.Ref{Environment: population.Environment, Type: population.Type, Scope: parts[i].Scope, Name: parts[i].Name}] = struct{}{}
			}
		}
		delete(r.staged, population)
		delete(r.named, population)
		return true
	})
}

func (r *Reference) Update(population graphhistory.Population, upserts []graphhistory.Upsert, removes []graphhistory.Remove) error {
	if err := r.validateUpserts(upserts); err != nil {
		return err
	}
	for _, remove := range removes {
		if err := remove.Validate(); err != nil {
			return err
		}
	}
	if err := r.inScope(population, upserts, removes); err != nil {
		return err
	}
	return r.accept(frame{
		population: population, stamp: 0, kind: frameUpdate, complete: false, upserts: upserts, removes: removes, named: nil,
	}, nil)
}

// Reset ends the observation of the population, and the listing that is open: what its parts gave is recorded, and the end that follows is
// the end of no listing.
func (r *Reference) Reset(population graphhistory.Population, _ graphhistory.ResetReason) error {
	return r.accept(frame{
		population: population, stamp: 0, kind: frameReset, complete: false, upserts: nil, removes: nil, named: nil,
	}, func(*frame) bool {
		if !r.is(mutResetKeepsListingOpen) {
			delete(r.staged, population)
			delete(r.named, population)
		}
		return true
	})
}

func (r *Reference) validateUpserts(upserts []graphhistory.Upsert) error {
	for i := range upserts {
		checked := upserts[i]
		if r.is(mutKeysUnbounded) {
			// A reference that is broken to carry as many keys as it is given reads none of the keys of a resource, and so holds no bound on them.
			checked.Keys = nil
		}
		if r.is(mutEdgeAttributesUnbounded) {
			// A reference that is broken to hold the attributes of an edge to no bound reads none of them, so that more facts than an edge holds, or a text that is no object of facts, are valid.
			checked.Edges = slices.Clone(checked.Edges)
			for j := range checked.Edges {
				checked.Edges[j].Attributes = nil
			}
		}
		if r.is(mutEdgeAttributesAnyValue) {
			// A reference that is broken to take any value for a fact of an edge holds the bounds of an edge to its facts, and nothing of what they are made of.
			checked.Edges = slices.Clone(checked.Edges)
			for j := range checked.Edges {
				if lenientEdgeAttributes(checked.Edges[j].Attributes) {
					checked.Edges[j].Attributes = nil
				}
			}
		}
		if err := checked.Validate(); err != nil {
			return err
		}
	}
	return nil
}

// inScope refuses a frame that holds a resource of another scope than the population that holds it, when the population has one: a population with an empty
// scope holds every scope of its type. No frame can carry such a resource, so that the graph never writes in a scope that the event of its commit does not name.
func (r *Reference) inScope(population graphhistory.Population, upserts []graphhistory.Upsert, removes []graphhistory.Remove) error {
	if population.Scope == "" || r.is(mutFramesIgnoreScope) {
		return nil
	}
	if slices.ContainsFunc(upserts, func(u graphhistory.Upsert) bool { return u.Scope != population.Scope }) ||
		slices.ContainsFunc(removes, func(rm graphhistory.Remove) bool { return rm.Scope != population.Scope }) {
		return invalid("the scope of a resource is the scope of the population that holds it")
	}
	return nil
}

// accept stamps a frame and commits it when the sink commits as it comes, or holds it. A frame that continues or ends a listing is checked,
// and filled in, by prepare, which runs under the lock and says whether the frame is recorded: one of a listing that is not open is not.
func (r *Reference) accept(f frame, prepare func(*frame) bool) error {
	r.mu.Lock()
	if err := r.checkFrameLocked(f.population); err != nil {
		r.mu.Unlock()
		return err
	}
	if prepare != nil && !prepare(&f) {
		r.mu.Unlock()
		return nil
	}
	if r.capRefusesLocked(&f) {
		r.mu.Unlock()
		return graphhistory.ErrLimit
	}
	f.stamp = r.tickLocked()
	r.given++
	r.last[f.population] = f.stamp
	r.noteNamedLocked(&f)
	commits := r.level == graphhistory.PromptnessLive && r.holding[f.population] == 0 && !r.is(mutLiveNeedsFlush)
	if !commits {
		r.held = append(r.held, f)
		r.mu.Unlock()
		return nil
	}
	if r.is(mutEventBeforeCommit) {
		// The handler is called before the frame is committed, on the goroutine of the frame call, which is two ways of breaking the contract.
		handler := r.handler.Load()
		r.mu.Unlock()
		if handler != nil && *handler != nil {
			(*handler)(committed([]graphhistory.Population{f.population}, nil))
		}
		r.mu.Lock()
	}
	done := r.applyLocked([]frame{f})
	r.mu.Unlock()
	if !r.is(mutEventBeforeCommit) {
		r.announce(done)
	}
	return nil
}

// noteNamedLocked records that a part of a listing, and a change that arrives while the listing of its population is open, are named by it.
func (r *Reference) noteNamedLocked(f *frame) {
	open := r.named[f.population]
	if open == nil || (f.kind != frameUpdate && f.kind != framePart) || (f.kind == framePart && r.is(mutPartsNotNamed)) ||
		(f.kind == frameUpdate && r.is(mutChangesNotNamed)) {
		return
	}
	for i := range f.upserts {
		open[graphhistory.Ref{Environment: f.population.Environment, Type: f.population.Type, Scope: f.upserts[i].Scope, Name: f.upserts[i].Name}] = struct{}{}
	}
	for _, remove := range f.removes {
		open[graphhistory.Ref{Environment: f.population.Environment, Type: f.population.Type, Scope: remove.Scope, Name: remove.Name}] = struct{}{}
	}
}

// commit is what a commit changed: the populations whose reads differ, the environments that changed in a way that no population can name, and the
// instant that the commit is complete up to.
type commit struct {
	populations []graphhistory.Population
	overflow    []graphhistory.Environment
	at          int64
}

// commitAtLocked is the instant that the event of a commit says it is complete up to, given the stamp of the latest frame it holds: a reference
// that is broken to say another instant says it.
func (r *Reference) commitAtLocked(stamp int64) int64 {
	switch {
	case r.is(mutEventNoAt):
		return 0
	case r.is(mutEventAtBeforeChange):
		return referenceStart
	case r.is(mutEventAtAfterClock):
		return r.now + settledSlip
	}
	return stamp
}

// applyLocked commits frames in order and says what changed: the populations whose reads changed, and the environments whose history gave way to
// the cap that was set for them.
func (r *Reference) applyLocked(frames []frame) commit {
	var done commit
	var latest int64
	for i := range frames {
		f := &frames[i]
		environment := r.graph.environments[f.population.Environment]
		if r.refusedLocked(f, environment) {
			continue
		}
		if environment.start == 0 {
			environment.start = f.stamp
		}
		resources, observation := r.graph.apply(f)
		latest = max(latest, f.stamp)
		if (resources || (observation && !r.is(mutObservationNotNamed)) || r.is(mutNamesNoChange)) && !slices.Contains(done.populations, f.population) {
			done.populations = append(done.populations, f.population)
		}
	}
	for _, environment := range r.enforceCapsLocked() {
		done.overflow = append(done.overflow, environment)
		latest = max(latest, r.tickLocked())
	}
	done.at = r.commitAtLocked(latest)
	return done
}

// refusedLocked reports whether the frame of a commit is refused: a horizon moved past its stamp, so that it would give back a version of the history that expired. The
// population is told to list again, as the seam says of a frame that the history has expired the time of. A reference that is broken to write it anyway gives the
// version back.
func (r *Reference) refusedLocked(f *frame, held *environment) bool {
	if f.stamp > held.cut || r.is(mutExpireAdmitsQueuedFrames) {
		return false
	}
	r.sendLocked(graphhistory.Event{
		Kind: graphhistory.EventRelist, Population: f.population, Relist: graphhistory.RelistStale, Err: nil, Populations: nil, Overflow: nil,
	})
	return true
}

func committed(populations []graphhistory.Population, overflow []graphhistory.Environment) graphhistory.Event {
	return graphhistory.Event{
		Kind: graphhistory.EventCommitted, Population: graphhistory.Population{Environment: "", Type: "", Scope: ""}, Relist: "",
		Err: nil, At: "", Populations: populations, Overflow: overflow,
	}
}

// announce sends the event of a commit: the populations it changed, or the environments of them when they are more than an event holds, and the
// environments that it changed without naming a population.
func (r *Reference) announce(done commit) {
	if (len(done.populations) == 0 && len(done.overflow) == 0) || r.is(mutNoEvent) || r.handler.Load() == nil {
		return
	}
	event := r.eventOf(done)
	// An event is owed from before it can be taken from the queue, so that what is owed is never less than what has not been told.
	r.owing.owe(1)
	if r.is(mutDropsPastBound) {
		// A sink that cannot keep up with its handler drops what comes past a bound, and says nothing of it.
		select {
		case r.queue <- event:
		default:
			r.owing.owe(-1)
		}
		return
	}
	if r.is(mutWaitsForHandler) {
		// A sink that waits for room in the queue of its events holds a frame call up for a handler that does not return.
		select {
		case r.queue <- event:
		case <-r.stop:
			r.owing.owe(-1)
		}
		return
	}
	r.spillMu.Lock()
	defer r.spillMu.Unlock()
	select {
	case r.queue <- event:
	default:
		r.owing.owe(-1)
		r.spillLocked(&event)
	}
}

// eventOf builds the event of a commit.
func (r *Reference) eventOf(done commit) graphhistory.Event {
	changed := done.populations
	event := committed(nil, nil)
	event.At = instant(done.at)
	switch {
	case r.is(mutMissesPopulation) && len(changed) > 0:
		event.Populations = changed[:1]
	case len(changed) > graphhistory.MaxAllow && !r.is(mutNoOverflow):
		for _, population := range changed {
			if !slices.Contains(event.Overflow, population.Environment) {
				event.Overflow = append(event.Overflow, population.Environment)
			}
		}
	default:
		event.Populations = changed
	}
	for _, environment := range done.overflow {
		if !slices.Contains(event.Overflow, environment) {
			event.Overflow = append(event.Overflow, environment)
		}
	}
	return event
}

// spillLocked keeps the environments of a commit that did not fit in the queue of events, each once, for the handler to be told that they overflowed: a commit is
// never lost and never waits.
func (r *Reference) spillLocked(event *graphhistory.Event) {
	empty := len(r.spilled) == 0
	for _, population := range event.Populations {
		if !slices.Contains(r.spilled, population.Environment) {
			r.spilled = append(r.spilled, population.Environment)
		}
	}
	for _, handle := range event.Overflow {
		if !slices.Contains(r.spilled, handle) {
			r.spilled = append(r.spilled, handle)
		}
	}
	if empty && len(r.spilled) > 0 {
		r.owing.owe(1)
	}
}

// sendLocked queues an event that is not a commit, without waiting for the handler.
func (r *Reference) sendLocked(event graphhistory.Event) {
	if r.handler.Load() == nil {
		return
	}
	r.owing.owe(1)
	select {
	case r.queue <- event:
	default:
		r.owing.owe(-1)
	}
}

func (r *Reference) Flush(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return graphhistory.ErrClosed
	}
	frames := r.releaseLocked()
	done := r.applyLocked(frames)
	r.mu.Unlock()
	r.announce(done)
	return nil
}

// releaseLocked takes the frames that no hold keeps back out of the queue of held frames.
func (r *Reference) releaseLocked() []frame {
	var keep, commit []frame
	for i := range r.held {
		if r.holding[r.held[i].population] > 0 {
			keep = append(keep, r.held[i])
		} else {
			commit = append(commit, r.held[i])
		}
	}
	r.held = keep
	return commit
}

// Close refuses new frames, commits what was accepted, whatever a hold keeps back, ends the observation of every population that is observed, and ends the
// reference: every call after it is [graphhistory.ErrClosed]. A call whose context has ended changes nothing and says so, and the call that follows it goes
// on, so that a close that returns nil has committed every frame that it was given.
func (r *Reference) Close(ctx context.Context) error {
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return nil
	}
	if err := ctx.Err(); err != nil {
		r.mu.Unlock()
		return err
	}
	r.closing = true
	held := make(map[graphhistory.Population]int, len(r.holding))
	for population, count := range r.holding {
		held[population] = count
	}
	clear(r.holding)
	r.mu.Unlock()
	if err := r.Flush(ctx); err != nil {
		if r.closedNow() {
			return nil
		}
		// A close whose context ended changes nothing: frames are admitted again, and the holds that it set aside stand as they were.
		r.mu.Lock()
		r.closing = false
		for population, count := range held {
			r.holding[population] += count
		}
		r.mu.Unlock()
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return nil
	}
	r.closed = true
	stamp := r.tickLocked()
	for _, population := range r.graph.populations {
		population.close(stamp)
	}
	close(r.stop)
	return nil
}

func (r *Reference) closedNow() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.closed
}

func (r *Reference) Info(ctx context.Context) (graphhistory.Info, error) {
	if err := ctx.Err(); err != nil {
		return emptyInfo(), err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return emptyInfo(), graphhistory.ErrClosed
	}
	level := r.level
	if r.is(mutPromptnessIgnored) {
		level = graphhistory.PromptnessLive
	}
	info := emptyInfo()
	info.Available, info.Version, info.Promptness = true, "reference", level
	info.EdgeAttributes = !r.is(mutEdgeAttributesNotSaid)
	info.Horizons = append(info.Horizons, r.horizonsLocked()...)
	info.Environments = r.environmentsUsageLocked()
	info.Usage.HistoryStart = r.historyStartLocked()
	return info, nil
}

func emptyInfo() graphhistory.Info {
	return graphhistory.Info{
		Available: false, Reason: "", Version: "", Usage: graphhistory.Usage{FileBytes: 0, LogBytes: 0, UsedBytes: 0, FreeBytes: 0, HistoryStart: ""},
		Horizons: []graphhistory.Horizon{}, Environments: []graphhistory.EnvironmentUsage{}, Settings: []graphhistory.Setting{}, Promptness: "", EdgeAttributes: false,
	}
}

func (r *Reference) SetPromptness(level graphhistory.Promptness) error {
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return graphhistory.ErrClosed
	}
	if !level.Valid() && !r.is(mutInvalidAccepted) {
		r.mu.Unlock()
		return fmt.Errorf("%w: %q is not a level", graphhistory.ErrInvalid, level)
	}
	if r.is(mutPromptnessIgnored) {
		r.mu.Unlock()
		return nil
	}
	r.level = level
	var done commit
	if level == graphhistory.PromptnessLive && !r.is(mutLiveNeedsFlush) {
		frames := r.releaseLocked()
		if r.is(mutDropsHeldOnSwitch) {
			frames = nil
		}
		done = r.applyLocked(frames)
	}
	r.mu.Unlock()
	r.announce(done)
	return nil
}

// covered reports whether an allow list admits every resource of a population: an entry of the same environment and type that holds the
// scope of the population, or every scope.
func covered(allow []graphhistory.Population, population graphhistory.Population) bool {
	return slices.ContainsFunc(allow, func(admitted graphhistory.Population) bool {
		return admitted.Environment == population.Environment && admitted.Type == population.Type && (admitted.Scope == "" || admitted.Scope == population.Scope)
	})
}

// admits reports whether an allow list admits a resource.
func admits(allow []graphhistory.Population, ref graphhistory.Ref) bool {
	return slices.ContainsFunc(allow, func(admitted graphhistory.Population) bool { return admitted.Covers(ref) })
}

// settledLocked is the instant an answer for a list is complete up to, taken before the read begins.
func (r *Reference) settledLocked(allow []graphhistory.Population) graphhistory.Instant {
	r.reads++
	if wrong, broken := r.brokenSettled(); broken {
		return wrong
	}
	settled := r.settledAtLocked(allow)
	if r.is(mutNoFrameBeforeSettled) {
		settled = referenceStart
	}
	if r.is(mutSettledGoesBack) && r.given%2 == 0 {
		// The instant goes back with every second frame that is given, whatever the reads between them.
		settled -= settledSlip
	}
	return instant(settled)
}

// brokenSettled is the instant that a reference that is broken to answer a wrong one gives, and whether it is broken so.
func (r *Reference) brokenSettled() (graphhistory.Instant, bool) {
	switch {
	case r.is(mutSettledNotCanonical):
		return notCanonical, true
	case r.is(mutSettledIsClock):
		return instant(r.now), true
	case r.is(mutSettledAfterClock):
		return instant(r.now + settledSlip), true
	}
	return "", false
}

// settledAtLocked is the instant before the oldest frame that is held back for the populations of the list, or the stamp of the last frame
// of them when none is held, or the clock when they have none.
func (r *Reference) settledAtLocked(allow []graphhistory.Population) int64 {
	var oldest int64
	for i := range r.held {
		if (r.is(mutSettledOverAll) || covered(allow, r.held[i].population)) && (oldest == 0 || r.held[i].stamp < oldest) {
			oldest = r.held[i].stamp
		}
	}
	if oldest != 0 {
		return oldest - 1
	}
	var latest int64
	for population, stamp := range r.last {
		if covered(allow, population) {
			latest = max(latest, stamp)
		}
	}
	if latest != 0 {
		return latest
	}
	return r.now
}

// settledForReadLocked is the Settled of a read other than History: the same, unless the reference is broken to take one of them back.
func (r *Reference) settledForReadLocked(allow []graphhistory.Population) graphhistory.Instant {
	settled := r.settledLocked(allow)
	if r.is(mutSettledGoesBackInReads) && r.reads%2 == 0 {
		return behind(settled)
	}
	return settled
}

// behind is an instant a little before the one it is given: what a reference that is broken to answer a read with an earlier instant than the
// others of the same list gives.
func behind(settled graphhistory.Instant) graphhistory.Instant {
	micros, err := settled.Micros()
	if err != nil {
		return settled
	}
	return instant(micros - settledSlip)
}

// readLocked is what a read does before it looks at the history: it refuses a reference that is closed and a context that has ended, takes
// the instant the answer will be complete up to from the list of the call, and says which populations of the list the read may reach. An
// environment that is being cleared reads as one that the history does not hold, so a list that holds no other is not found.
func (r *Reference) readLocked(ctx context.Context, allow []graphhistory.Population) (graphhistory.Instant, []graphhistory.Population, error) {
	if err := ctx.Err(); err != nil {
		return "", nil, err
	}
	if r.closed {
		return "", nil, graphhistory.ErrClosed
	}
	settled := r.settledForReadLocked(allow)
	reachable := r.reachableLocked(allow)
	if len(reachable) == 0 {
		return "", nil, graphhistory.ErrNotFound
	}
	return settled, reachable, nil
}

// referenceHarness is the kit's harness for a reference with a mutation. Every history it opens is closed when the test ends.
func referenceHarness(m mutation) Harness {
	var opened []*Reference
	forget := func(ref *Reference) {
		// A reference that is closed is no fixture any more: Pass does not move its clock, and the harness does not keep its graph.
		opened = slices.DeleteFunc(opened, func(known *Reference) bool { return known == ref })
	}
	adopt := func(t T, ref *Reference) *Reference {
		opened = append(opened, ref)
		if test, ok := t.(interface{ Cleanup(func()) }); ok {
			test.Cleanup(func() {
				_ = ref.Close(context.Background())
				ref.wait()
				forget(ref)
			})
		}
		return ref
	}
	return Harness{
		Open: func(t T) graphhistory.Backend { return adopt(t, newReference(m)) },
		Reopen: func(t T, backend graphhistory.Backend) graphhistory.Backend {
			ref, ok := backend.(*Reference)
			if !ok {
				t.Fatalf("Reopen was given a history that is not a reference")
			}
			if err := ref.Close(context.Background()); err != nil {
				t.Fatalf("Close: %v", err)
			}
			ref.wait()
			forget(ref)
			return adopt(t, ref.reopen())
		},
		Pass: func() {
			for _, ref := range opened {
				ref.Pass()
			}
		},
		Hold: func(t T, backend graphhistory.Backend, populations ...graphhistory.Population) func() {
			ref, ok := backend.(*Reference)
			if !ok {
				t.Fatalf("Hold was given a history that is not a reference")
			}
			return ref.Hold(populations...)
		},
		Drain: func(t T, backend graphhistory.Backend) {
			ref, ok := backend.(*Reference)
			if !ok {
				t.Fatalf("Drain was given a history that is not a reference")
			}
			if !ref.Drain(referenceTimeout) {
				t.Fatalf("a reference did not tell its handler of every commit in %v", referenceTimeout)
			}
		},
		Quiet:   0,
		Timeout: referenceTimeout,
	}
}

// ReferenceHarness is the harness of the kit for the reference: it opens an empty reference for every sentence. The kit passes it, so
// a test of what builds on the kit can tell a failure of its own from one of the kit.
func ReferenceHarness() Harness { return referenceHarness(mutNone) }
