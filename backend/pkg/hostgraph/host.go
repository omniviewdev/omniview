package hostgraph

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	logging "github.com/omniviewdev/plugin-sdk/log"
)

// RetryAfter is how long the host waits before it tries again what the history refused or could not do. Nothing else makes a writer list again than a wake, a request of the
// history and this wait after a failure: no timer lists a population that nothing changed.
const RetryAfter = 10 * time.Second

// errNotHeld says that the history does not hold the environment the host was just given: it is being cleared, so the cap could not be given.
var errNotHeld = errors.New("hostgraph: the history does not hold the environment")

// Gate is what the host says of the history around its writers: the switches of the person, the clearing of a history, the size cap, the wait before a retry and the end of
// a history that cannot be used any more. The ingest of the history implements it, so that the writers of the host environment follow the same switches as everything it
// records.
type Gate interface {
	// Active says whether the history is on as a whole: the person's first switch. Off, nothing is written and the history is not asked for anything.
	Active() bool
	// Clearing says whether the history of the environment is being cleared. A history that is being cleared is not written to.
	Clearing(environment graphhistory.Environment) bool
	// Capped gives an environment that is new to the host the size cap the person allows, before anything is written into it. It answers [graphhistory.ErrNotFound]
	// for an environment that the history does not hold because it is being cleared: the host then writes nothing, and names the environment again after a wait.
	Capped(ctx context.Context, environment graphhistory.Environment) error
	// After returns a channel that receives when the delay has passed.
	After(delay time.Duration) <-chan time.Time
	// Failed says that the history cannot be used any more: the host ends its work, as the ingest does, and the history is unavailable until it is opened again.
	Failed(err error)
}

// Observed is a type of the host environment that the host observes now, and the scopes of it that it listed.
type Observed struct {
	Type   string
	Scopes []string
}

// state is what the host holds of one writer: the scopes of its populations that it queued a frame of since they were last reset, the ones it listed completely, and, for
// each scope it listed, how many members the history could not hold.
type state struct {
	touched map[string]struct{}
	listed  map[string]struct{}
	invalid map[string]int
}

// stopRequest asks the loop to end what it wrote into an environment, and says when it has.
type stopRequest struct {
	environment graphhistory.Environment
	served      chan struct{}
}

// Host writes the populations of the host environment, one writer for each type, from one goroutine of its own: a population has one writer, and the frames of a population are
// queued in order. It is made with [New] and run with [Host.Run], and told of what changes with [Host.Wake], [Host.WakeTopic], [Host.Relist] and [Host.Forget].
type Host struct {
	sink    graphhistory.Sink
	gate    Gate
	log     logging.Logger
	writers []Writer

	poke     chan struct{}
	stops    chan stopRequest
	finished chan struct{}

	// mu guards the fields below and nothing else: it is a leaf lock, never held across a call into the sink, the gate or a writer.
	mu    sync.Mutex
	env   graphhistory.Environment
	state []state
	// pendingAll says that the whole of every type is to be listed, and pending holds the topics that are to be listed when it is not: what the next pass lists. A host that
	// has written nothing, or that reset what it wrote, lists the whole.
	pendingAll bool
	pending    map[string]struct{}
	// closing holds, for each writer, the scopes it ended and that the history has not taken the closing of yet. A writer forgets a scope when it ends it, so the host owes
	// the history the closing until it has it: it survives a pass that failed, a reset and an environment that was forgotten, which empty what the host observes and no more.
	closing []map[string]struct{}
}

// New returns the host of the writers, recording into sink. It refuses writers that cannot be written together: a name that is not "omniview/" and a word, no
// sensitivity, or two writers of one type.
func New(sink graphhistory.Sink, gate Gate, log logging.Logger, writers ...Writer) (*Host, error) {
	if err := validate(writers); err != nil {
		return nil, err
	}
	return &Host{
		sink: sink, gate: gate, log: log, writers: slices.Clone(writers),
		poke: make(chan struct{}, 1), stops: make(chan stopRequest), finished: make(chan struct{}),
		mu: sync.Mutex{}, env: "", state: make([]state, len(writers)), pendingAll: true, pending: make(map[string]struct{}), closing: make([]map[string]struct{}, len(writers)),
	}, nil
}

// Wake says that what a writer lists, or what decides whether it is written, may have changed in a way no topic names: the host lists every type again. It never waits, and
// wakes that come together are one.
func (h *Host) Wake() {
	h.mu.Lock()
	h.pendingAll = true
	h.mu.Unlock()
	h.signal()
}

// WakeTopic says that one part of what the writers list may have changed, as a writer names its parts: the host asks each writer for that topic only. A wake of the whole
// that is waiting takes it in.
func (h *Host) WakeTopic(topic string) {
	h.mu.Lock()
	if !h.pendingAll {
		h.pending[topic] = struct{}{}
	}
	h.mu.Unlock()
	h.signal()
}

func (h *Host) signal() {
	select {
	case h.poke <- struct{}{}:
	default:
	}
}

// takePending returns the topics the next pass lists, the empty topic standing for the whole, and says that nothing is waiting any more.
func (h *Host) takePending() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.pendingAll {
		h.pendingAll = false
		clear(h.pending)
		return []string{""}
	}
	topics := slices.Sorted(maps.Keys(h.pending))
	clear(h.pending)
	return topics
}

// Relist says that the history asked for a population to be listed again. A population that is none of the host's is not.
func (h *Host) Relist(population graphhistory.Population) {
	if h.Covers(population) {
		h.Wake()
	}
}

// Forget says that the history no longer knows the environment the host named: the host names it again and lists every population, for what it queued under the old
// handle is not in the history.
func (h *Host) Forget() {
	h.mu.Lock()
	h.env = ""
	h.state = make([]state, len(h.writers))
	h.mu.Unlock()
	h.Wake()
}

// Covers reports whether the population is one the host writes: the host environment, and a type of a writer.
func (h *Host) Covers(population graphhistory.Population) bool {
	h.mu.Lock()
	environment := h.env
	h.mu.Unlock()
	if environment == "" || population.Environment != environment {
		return false
	}
	return slices.ContainsFunc(h.writers, func(w Writer) bool { return w.Name() == population.Type })
}

// Environment returns the handle the history gave the host environment, and the empty handle before it did and after it forgot it.
func (h *Host) Environment() graphhistory.Environment {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.env
}

// Observed returns the host environment and the types the host observes now, sorted by type, each with the scopes of it that the host listed completely and has not reset
// since. It returns none when it observes none.
func (h *Host) Observed() (graphhistory.Environment, []Observed) {
	h.mu.Lock()
	defer h.mu.Unlock()
	var observed []Observed
	for i, held := range h.state {
		if len(held.listed) > 0 {
			observed = append(observed, Observed{Type: h.writers[i].Name(), Scopes: slices.Sorted(maps.Keys(held.listed))})
		}
	}
	if len(observed) == 0 || h.env == "" {
		return "", nil
	}
	slices.SortFunc(observed, func(a, b Observed) int { return cmp.Compare(a.Type, b.Type) })
	return h.env, observed
}

// Marks counts what the host's record of itself leaves out, by why: what the writers say they left out, and the members the history could not hold. It tells no name and no
// value.
func (h *Host) Marks() Marks {
	var total Marks
	for _, w := range h.writers {
		if marked, ok := w.(Marked); ok {
			marks := marked.Marks()
			total.OverCap += marks.OverCap
			total.Withheld += marks.Withheld
		}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, held := range h.state {
		for _, count := range held.invalid {
			total.Invalid += count
		}
	}
	return total
}

// Stop ends what the host writes into the environment and returns when it has: the populations it wrote are reset as stopped, and no frame of the host is in the sink
// after it returns. It is what a clearing of the history of the environment asks before it takes its cutoff. It writes nothing of its own: the host lists again when it
// is woken, and not while [Gate.Clearing] says the history is being cleared. An environment that is not the host's is none of its business. It returns when ctx ends, or
// when the host has ended, which has reset what it wrote.
func (h *Host) Stop(ctx context.Context, environment graphhistory.Environment) {
	request := stopRequest{environment: environment, served: make(chan struct{})}
	select {
	case h.stops <- request:
	case <-h.finished:
		return
	case <-ctx.Done():
		return
	}
	select {
	case <-request.served:
	case <-h.finished:
	case <-ctx.Done():
	}
}

// Run writes the populations until ctx ends, and resets what it wrote before it returns. It lists once when it begins, and again for every wake, every request of the
// history and every wait after a failure. It is called once.
func (h *Host) Run(ctx context.Context) {
	defer close(h.finished)
	defer h.reset(graphhistory.ResetStopped)
	for {
		retry := h.reconcile(ctx)
		for waiting := true; waiting; {
			select {
			case <-ctx.Done():
				return
			case <-h.poke:
				waiting = false
			case <-retry:
				waiting = false
			case request := <-h.stops:
				if h.Environment() == request.environment {
					h.reset(graphhistory.ResetStopped)
				}
				close(request.served)
			}
		}
	}
}

// reconcile brings what the history holds of the host in line with what the writers list now. It returns a channel that receives when it should be tried again, or nil.
func (h *Host) reconcile(ctx context.Context) <-chan time.Time {
	if !h.gate.Active() {
		h.reset(graphhistory.ResetStopped)
		return nil
	}
	environment, err := h.name(ctx)
	switch {
	case errors.Is(err, errNotHeld):
		// The history is being cleared: the pass writes nothing, so that no frame goes into an environment that has no cap, and the environment is named again after a wait
		// or when something wakes the host, whichever is first.
		return h.gate.After(RetryAfter)
	case err != nil:
		return h.retry(ctx, "graph history could not name the host environment", err)
	}
	// A history that is being cleared is written to by nobody, and the host lists again when the clearing has ended and something wakes it.
	if h.gate.Clearing(environment) {
		h.reset(graphhistory.ResetStopped)
		return nil
	}
	if err = h.pass(ctx, environment); err != nil {
		// What was queued of the listing that failed is an open listing, and what the host observes of the populations is not known now.
		h.reset(graphhistory.ResetContinuityLost)
		return h.retry(ctx, "graph history could not take what the host records of itself", err)
	}
	return nil
}

// pass closes what the host owes the history, and then asks each writer for each topic that is waiting. What was owed is closed first, so that a scope that a writer lists
// again, as when the plugin of its connections came back, is a new listing of the scope and not one the closing comes after.
func (h *Host) pass(ctx context.Context, environment graphhistory.Environment) error {
	for i, w := range h.writers {
		h.mu.Lock()
		owed := slices.Sorted(maps.Keys(h.closing[i]))
		h.mu.Unlock()
		for _, scope := range owed {
			if err := h.end(i, graphhistory.Population{Environment: environment, Type: w.Name(), Scope: scope}); err != nil {
				return err
			}
		}
	}
	for _, topic := range h.takePending() {
		for i, w := range h.writers {
			if err := h.list(ctx, i, environment, w, topic); err != nil {
				return err
			}
		}
	}
	return nil
}

// name returns the handle of the host environment, which the history is asked for once, and gives the environment its size cap when it is new. An environment that the
// history does not hold when the cap is given is errNotHeld, and is forgotten: nothing may be written into it before it has its cap.
func (h *Host) name(ctx context.Context) (graphhistory.Environment, error) {
	if known := h.Environment(); known != "" {
		return known, nil
	}
	handle, err := h.sink.EnsureEnvironment(ctx, EnvironmentSpec())
	if err != nil {
		return "", err
	}
	// The handle is held while the cap is given, so that a change of the limit that comes meanwhile gives its cap to this environment too.
	h.mu.Lock()
	h.env = handle
	h.mu.Unlock()
	if err = h.gate.Capped(ctx, handle); err != nil {
		h.mu.Lock()
		h.env = ""
		h.mu.Unlock()
		if errors.Is(err, graphhistory.ErrNotFound) {
			return "", errNotHeld
		}
		return "", err
	}
	return handle, nil
}

// list records what a writer says of a topic: each [Ended] scope as a listing of nothing and then as an observation that stopped, each [Unvouched] scope as an observation
// that stopped, and then each [Listed] scope as a complete listing of its population, in which the members it names are the population and the history closes the ones it
// does not. What ends is withdrawn before anything is published, whatever order the writer names the scopes in, so that a scope is never observed together with the one that
// replaces it, and a bound the writer keeps is never exceeded for a moment.
func (h *Host) list(ctx context.Context, index int, environment graphhistory.Environment, w Writer, topic string) error {
	listings, err := w.Lists(ctx, topic)
	if err != nil {
		return err
	}
	ready, left := accepted(w.Sensitivity(), listings)
	// The closings are owed before any frame is queued, so that a pass that fails part of the way loses none of them.
	h.owe(index, ready)
	for _, withdrawn := range []bool{true, false} {
		for _, listing := range ready {
			population := graphhistory.Population{Environment: environment, Type: w.Name(), Scope: listing.Scope}
			switch {
			case listing.Fate == Ended && withdrawn:
				err = h.end(index, population)
			case listing.Fate == Unvouched && withdrawn:
				h.unvouch(index, population)
			case listing.Fate == Listed && !withdrawn:
				err = h.write(index, population, listing.Members)
			}
			if err != nil {
				return err
			}
		}
	}
	for _, scope := range slices.Sorted(maps.Keys(left)) {
		h.noteInvalid(ctx, index, w.Name(), scope, left[scope])
	}
	return nil
}

// accepted holds what a writer listed to what the history takes: the listings it can hold, in the order they were given, and for each scope how many members were left out.
// A scope that a call lists twice is one listing: the second is left out and counted. A scope that is ended and listed in one call is both, in that order.
func accepted(sensitivity Sensitivity, listings []Listing) ([]Listing, map[string]int) {
	ready := make([]Listing, 0, len(listings))
	left := make(map[string]int, len(listings))
	listed := make(map[string]struct{}, len(listings))
	for _, listing := range listings {
		prepared, leftOut, valid := prepare(sensitivity, listing)
		if _, twice := listed[listing.Scope]; valid && prepared.Fate == Listed && twice {
			leftOut, valid = leftOut+max(1, len(listing.Members)), false
		}
		if valid && prepared.Fate == Listed {
			listed[listing.Scope] = struct{}{}
		}
		left[prepared.Scope] += leftOut
		if valid {
			ready = append(ready, prepared)
		}
	}
	return ready, left
}

// owe says that the host owes the history the closing of each scope the listings end.
func (h *Host) owe(index int, listings []Listing) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, listing := range listings {
		if listing.Fate == Ended {
			add(&h.closing[index], listing.Scope)
		}
	}
}

// write queues one listing: a snapshot of the population in parts of a bounded size, which is complete.
func (h *Host) write(index int, population graphhistory.Population, members []graphhistory.Upsert) error {
	h.mu.Lock()
	add(&h.state[index].touched, population.Scope)
	h.mu.Unlock()
	if err := h.sink.BeginSnapshot(population); err != nil {
		return err
	}
	for part := range slices.Chunk(members, batch) {
		if err := h.sink.SnapshotPart(population, part); err != nil {
			return err
		}
	}
	if err := h.sink.EndSnapshot(population, true); err != nil {
		return err
	}
	h.mu.Lock()
	add(&h.state[index].listed, population.Scope)
	h.mu.Unlock()
	return nil
}

func add(set *map[string]struct{}, scope string) {
	if *set == nil {
		*set = make(map[string]struct{})
	}
	(*set)[scope] = struct{}{}
}

// end closes every member the history holds of a population, with a complete listing of nothing, and stops observing it. The host owes the history no more closing of it once
// the history has taken the listing.
func (h *Host) end(index int, population graphhistory.Population) error {
	if err := h.write(index, population, nil); err != nil {
		return err
	}
	h.mu.Lock()
	delete(h.closing[index], population.Scope)
	h.mu.Unlock()
	h.forget(index, population.Scope)
	h.resetPopulation(population, graphhistory.ResetStopped)
	return nil
}

// unvouch stops observing a population that the host wrote, and says nothing of what it holds: the members stay as they were last seen.
func (h *Host) unvouch(index int, population graphhistory.Population) {
	if h.forget(index, population.Scope) {
		h.resetPopulation(population, graphhistory.ResetStopped)
	}
}

// forget drops what the host holds of a scope, and says whether it had written to it.
func (h *Host) forget(index int, scope string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	_, touched := h.state[index].touched[scope]
	delete(h.state[index].touched, scope)
	delete(h.state[index].listed, scope)
	delete(h.state[index].invalid, scope)
	return touched
}

// noteInvalid keeps how many members of a scope the history could not hold, and says once for each change of the count that a writer gave members it cannot hold. It never
// says what they are.
func (h *Host) noteInvalid(ctx context.Context, index int, name, scope string, leftOut int) {
	h.mu.Lock()
	previous := h.state[index].invalid[scope]
	switch {
	case leftOut == 0:
		delete(h.state[index].invalid, scope)
	case h.state[index].invalid == nil:
		h.state[index].invalid = map[string]int{scope: leftOut}
	default:
		h.state[index].invalid[scope] = leftOut
	}
	h.mu.Unlock()
	if leftOut > 0 && leftOut != previous {
		h.log.Warnw(ctx, "graph history left out members that the host records of itself", "writer", name, "leftOut", leftOut)
	}
}

// reset tells the history that the host stopped observing every population it wrote. What it recorded stays: a reset ends coverage and no fact, and the members are still
// the last state that was seen. The host stops saying that it observes them before the history is told, so that no reader claims what it reads from members that may be
// gone, and lists the whole of every type when it writes again.
func (h *Host) reset(reason graphhistory.ResetReason) {
	h.mu.Lock()
	environment := h.env
	var touched []graphhistory.Population
	for i, held := range h.state {
		for _, scope := range slices.Sorted(maps.Keys(held.touched)) {
			touched = append(touched, graphhistory.Population{Environment: environment, Type: h.writers[i].Name(), Scope: scope})
		}
	}
	h.state = make([]state, len(h.writers))
	h.pendingAll = true
	h.mu.Unlock()
	for _, population := range touched {
		h.resetPopulation(population, reason)
	}
}

func (h *Host) resetPopulation(population graphhistory.Population, reason graphhistory.ResetReason) {
	if err := h.sink.Reset(population, reason); err != nil {
		h.log.Warnw(context.Background(), "graph history could not take a reset", "errorClass", telemetryutil.ErrorClass(err))
	}
}

// retry says why the host could not do what it set out to, and when to try again. A history that is gone ends the host's work, as it ends the ingest's.
func (h *Host) retry(ctx context.Context, message string, err error) <-chan time.Time {
	switch {
	case ctx.Err() != nil:
		return nil
	case errors.Is(err, graphhistory.ErrClosed), errors.Is(err, graphhistory.ErrUnavailable):
		h.gate.Failed(err)
		return nil
	}
	h.log.Warnw(ctx, message, "errorClass", telemetryutil.ErrorClass(err))
	return h.gate.After(RetryAfter)
}
