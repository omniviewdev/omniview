package hostgraph

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	logging "github.com/omniviewdev/plugin-sdk/log"
)

// RetryAfter is how long the host waits before it tries again what the history refused or could not do. Nothing else makes a writer list again than a wake, a request of the
// history and this wait after a failure: no timer lists a population that nothing changed.
const RetryAfter = 10 * time.Second

// The bound on how often an owner changes what the history holds of its scopes. A version is what a change costs, every owner of a writer shares the cap of the environment, and a plugin
// that lists its connections again and again, or whose names and keys flap, would otherwise write a version of each for every listing and age out the history of the others. The host writes a
// scope again only when what it lists differs from what the history was last given, and it writes at most [ChangesPerInterval] updates of one owner in each [ChangeInterval]: an update
// beyond that waits for the interval to end, and the latest of them is written then. A scope that is new, and one that ends, are not bounded: they are what is read.
const (
	ChangeInterval     = 10 * time.Minute
	ChangesPerInterval = MaxPerPlugin
)

// errNotHeld says that the history does not hold the environment the host was just given: it is being cleared, so the cap could not be given.
var errNotHeld = errors.New("hostgraph: the history does not hold the environment")

// errForgotten says that the history forgot the environment a pass is of, which ends the pass.
var errForgotten = errors.New("hostgraph: the history forgot the environment")

// Gate is what the host says of the history around its writers: the switches of the person, the clearing of a history, the size cap, the clock, the wait before a retry, the end of
// a history that cannot be used any more, what the history holds from earlier runs and what the host observes. The ingest of the history implements it, so that the writers of the host
// environment follow the same switches as everything it records.
type Gate interface {
	// Active says whether the history is on as a whole: the person's first switch. Off, nothing is written and the history is not asked for anything.
	Active() bool
	// Clearing says whether the history of the environment is being cleared. A history that is being cleared is not written to.
	Clearing(environment graphhistory.Environment) bool
	// Capped gives an environment that is new to the host the size cap the person allows, before anything is written into it. It answers [graphhistory.ErrNotFound]
	// for an environment that the history does not hold because it is being cleared: the host then writes nothing, and names the environment again after a wait.
	Capped(ctx context.Context, environment graphhistory.Environment) error
	// Now returns the instant on the clock of the host, which the bound on how often an owner changes its scopes is kept with.
	Now() time.Time
	// After returns a channel that receives when the delay has passed.
	After(delay time.Duration) <-chan time.Time
	// Failed says that the history cannot be used any more: the host ends its work, as the ingest does, and the history is unavailable until it is opened again.
	Failed(err error)
	// Live returns the scopes of a type of an environment of which the history holds a live resource. The host reads them back through the seam's own read, before it lists
	// anything in a run and again when the history asks for a population, so that a writer closes what an earlier run left, or the history refused to close, and lists no
	// more. An environment the history does not hold has none.
	Live(ctx context.Context, environment graphhistory.Environment, typ string) ([]string, error)
	// Holds reads one population back after its closing: live says that the history holds a live resource of it, and answered that the read is complete up to fence, an
	// instant of [graphhistory.Sink.Clock], so that every frame of the population given before it had been committed or dropped (see the Settled of a read). The empty fence,
	// of a history that says no instant, is complete with every read. It waits for nothing that is queued.
	Holds(ctx context.Context, population graphhistory.Population, fence graphhistory.Instant) (answered, live bool, err error)
	// Observing says that the populations the host observes changed: one was written, ended or stopped, or the host lost its place. It is said once for what a pass or a reset
	// changed, and it never waits and reads nothing, so that whatever follows what a reader may read can follow it.
	Observing()
	// KeysChanged is called when what [Host.Keyed] answers is another than it was: whoever joined its nodes by their keys may find others. It is said once for what a pass changed, and it
	// never waits.
	KeysChanged()
}

// Observed is a type of the host environment that the host observes now, and the scopes of it that it listed.
type Observed struct {
	Type   string
	Scopes []string
}

// state is what the host holds of one writer: the scopes of its populations that it queued a frame of since they were last reset, the ones it listed completely with what the history
// was last given of each, and, for each scope it listed, how many members the history could not hold.
type state struct {
	touched map[string]struct{}
	listed  map[string][sha256.Size]byte
	invalid map[string]int
}

// account is how many updates an owner made in the interval that began at start.
type account struct {
	start time.Time
	spent int
}

// stopRequest asks the loop to end what it wrote into an environment, and says when it has.
type stopRequest struct {
	environment graphhistory.Environment
	served      chan struct{}
}

// Host writes the populations of the host environment, one writer for each type, from one goroutine of its own: a population has one writer, and the frames of a population are
// queued in order. It is made with [New] and run with [Host.Run], and told of what changes with [Host.Wake], [Host.WakeTopic], [Host.Relist] and [Host.Forget].
//
// WHAT IT OWES. A history only queues what it is given, and may ask for a population at any time: while the host writes it, or after it took the frames and then refused them.
// So one rule holds for everything the host writes. What the host owes the history is a set: the closing of each scope a writer ended, and each population the history asked
// for. A new intent adds to it. A request is taken from it by the pass that takes it up, which reads back what the history holds and lists everything; until then nothing of
// its population is written. A closing is taken from it only when it is seen applied: the host keeps the instant of the history right after writing it, and reads the scope
// back until the answer is complete up to that instant, which says that the history has committed or dropped all of the scope that it was given before, and holds nothing
// live in it. It waits for none of that, and never for what else the history holds: it reads when the history says that it committed the population ([Host.Committed]) and
// after [RetryAfter]. The closing is written again only when the history asks, or when the answer shows that it was not applied. Its scope is not published meanwhile, so
// that what replaces what ended comes after it: a history that refused a closing late, with what was queued behind it, would otherwise take the replacement for more of
// what ended, whatever the writer lists now. What an earlier run left, or a closing the history lost some other way, is owed again by what is read back, which is handed to
// the writers, and they end what they list no more. And every pass is of one environment: when the history forgets it, the pass ends there, what it asked of that
// environment is asked no more, and the next pass lists everything into the environment as it is named again.
//
// A request is taken up at once, and the same one no sooner than [RetryAfter] after that, so that a history that asks again for every write is not written to without end.
// While a request waits, the host does not observe the scope: a person may miss its node and its links from the graph for up to ten seconds each time. While a closing is
// not yet seen applied, what replaces it is missing for as long as the history holds the closing queued.
type Host struct {
	sink    graphhistory.Sink
	gate    Gate
	log     logging.Logger
	writers []Writer

	poke     chan struct{}
	stops    chan stopRequest
	finished chan struct{}

	// mu guards the fields below and nothing else: it is a leaf lock, never held across a call into the sink, the gate or a writer.
	mu  sync.Mutex
	env graphhistory.Environment
	// epoch counts the environments the history forgot: a pass belongs to the one it began in.
	epoch uint64
	state []state
	// pendingAll says that the whole of every type is to be listed, and pending holds the topics that are to be listed when it is not: what the next pass lists. A host that
	// has written nothing, or that reset what it wrote, lists the whole.
	pendingAll bool
	pending    map[string]struct{}
	// closing holds, for each writer, the scopes it ended and that the history has not taken the closing of yet. A writer forgets a scope when it ends it, so the host owes
	// the history the closing until it has it: it survives a pass that failed, a reset and an environment that was forgotten, which empty what the host observes and no more.
	closing []map[string]struct{}
	// sent holds, for each writer, the closings that are owed and written, each with the instant of the history right after it was: what the answer that shows it applied
	// is complete up to. A request for the population, or a forgotten environment, takes it out, so that the closing is written again.
	sent []map[string]graphhistory.Instant
	// asked holds what the history asked to be listed again and no pass has taken up, a population or, with the empty scope, a type, each with the instant from which it may
	// be; answered holds when each was last taken up.
	asked, answered map[graphhistory.Population]time.Time
	// accounts holds, for each writer, what each owner spent of its updates in its interval, and deferred the latest listing of each scope whose update waits for the interval of
	// its owner to end. Neither is what the host observes, so a reset keeps the first and drops the second: the listing that follows it lists everything again.
	accounts []map[string]account
	deferred []map[string]Listing
	// doubted counts the reasons the host had to read back what the history holds, the start of its run the first, and readBack is the count the last reading began at.
	doubted, readBack uint64
	// observedChanged says that what the host observes changed since the gate was told.
	observedChanged bool
	// keyed is the digest of what [Host.Keyed] answered when the gate was told last. Only the goroutine of the host uses it.
	keyed [sha256.Size]byte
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
		sent: make([]map[string]graphhistory.Instant, len(writers)), epoch: 0, asked: make(map[graphhistory.Population]time.Time), answered: make(map[graphhistory.Population]time.Time),
		accounts: make([]map[string]account, len(writers)), deferred: make([]map[string]Listing, len(writers)), doubted: 1, readBack: 0, observedChanged: false, keyed: digestOfKeys(nil),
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

// takePending returns the topics the next pass lists, the empty topic standing for the whole, and says that nothing is waiting any more. A pass whose environment the history
// forgot takes nothing: what waits is for the pass of the environment as it is named again.
func (h *Host) takePending(epoch uint64) ([]string, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.epoch != epoch {
		return nil, errForgotten
	}
	if h.pendingAll {
		h.pendingAll = false
		clear(h.pending)
		return []string{""}, nil
	}
	topics := slices.Sorted(maps.Keys(h.pending))
	clear(h.pending)
	return topics, nil
}

// Relist says that the history asked for a population to be listed again. A population that is none of the host's is not. What the host listed of it is not what the history holds,
// so the host does not observe it, and does not take what it lists next for what it listed before, until it has listed it again. It never waits.
func (h *Host) Relist(population graphhistory.Population) {
	now := h.gate.Now()
	h.mu.Lock()
	if !h.covers(population) {
		h.mu.Unlock()
		return
	}
	if _, waiting := h.asked[population]; !waiting {
		due := now
		if last, answered := h.answered[population]; answered && now.Sub(last) < RetryAfter {
			due = last.Add(RetryAfter)
		}
		h.asked[population] = due
	}
	for i, w := range h.writers {
		if w.Name() != population.Type {
			continue
		}
		if population.Scope == "" {
			h.observedChanged = h.observedChanged || len(h.state[i].listed) > 0
			clear(h.state[i].listed)
			clear(h.deferred[i])
			clear(h.sent[i])
			continue
		}
		delete(h.sent[i], population.Scope)
		if _, held := h.state[i].listed[population.Scope]; held {
			delete(h.state[i].listed, population.Scope)
			h.observedChanged = true
		}
		delete(h.deferred[i], population.Scope)
	}
	h.mu.Unlock()
	h.signal()
	h.announce()
}

// Forget says that the history no longer knows the environment the host named: the host names it again and lists every population, for what it queued under the old
// handle is not in the history. What the history asked of that environment is asked no more.
func (h *Host) Forget() {
	h.mu.Lock()
	h.env = ""
	h.epoch++
	h.doubted++
	clear(h.asked)
	clear(h.answered)
	clear(h.sent)
	h.drop()
	h.mu.Unlock()
	h.Wake()
	h.announce()
}

// Committed tells the host what the history committed: a closing that waits to be seen applied is read back when its population is among it. It never waits.
func (h *Host) Committed(event graphhistory.Event) {
	h.mu.Lock()
	waits := slices.Contains(event.Overflow, h.env) && slices.ContainsFunc(h.sent, func(sent map[string]graphhistory.Instant) bool { return len(sent) > 0 })
	for _, population := range event.Populations {
		if i := slices.IndexFunc(h.writers, func(w Writer) bool { return w.Name() == population.Type }); i >= 0 && population.Environment == h.env {
			_, sent := h.sent[i][population.Scope]
			waits = waits || sent
		}
	}
	h.mu.Unlock()
	if waits {
		h.signal()
	}
}

// drop forgets what the host holds of every writer but what it owes: what it observes, what it wrote and what waits to be written. The caller holds mu.
func (h *Host) drop() {
	for _, held := range h.state {
		h.observedChanged = h.observedChanged || len(held.listed) > 0
	}
	h.state = make([]state, len(h.writers))
	h.deferred = make([]map[string]Listing, len(h.writers))
}

// Covers reports whether the population is one the host writes: the host environment, and a type of a writer.
func (h *Host) Covers(population graphhistory.Population) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.covers(population)
}

// covers is Covers for a caller that holds mu.
func (h *Host) covers(population graphhistory.Population) bool {
	return h.env != "" && population.Environment == h.env && slices.ContainsFunc(h.writers, func(w Writer) bool { return w.Name() == population.Type })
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
			total.KeysRefused += marks.KeysRefused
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

// Keyed returns the nodes that carry keys, as the writers listed them last.
func (h *Host) Keyed() []Node {
	var nodes []Node
	for _, w := range h.writers {
		if keyed, ok := w.(Keyed); ok {
			nodes = append(nodes, keyed.Keyed()...)
		}
	}
	return nodes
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

// reconcile brings what the history holds of the host in line with what the writers list now. It returns a channel that receives when it should be tried again, or nil: after
// a failure, and while an update waits for its interval to end. It tells the gate once when what the host observes changed.
func (h *Host) reconcile(ctx context.Context) <-chan time.Time {
	defer h.announceKeys()
	defer h.announce()
	if !h.gate.Active() {
		h.reset(graphhistory.ResetStopped)
		return nil
	}
	epoch := h.forgotten()
	environment, err := h.name(ctx, epoch)
	switch {
	case h.forgotten() != epoch:
		return nil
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
	err = h.pass(ctx, epoch, environment)
	switch {
	case h.forgotten() != epoch:
		// What the pass met is of no environment, and forgetting it woke the host.
		return nil
	case err != nil:
		// What was queued of the listing that failed is an open listing, and what the host observes of the populations is not known now.
		h.reset(graphhistory.ResetContinuityLost)
		return h.retry(ctx, "graph history could not take what the host records of itself", err)
	}
	return h.due()
}

// forgotten is how often the history forgot the environment of the host.
func (h *Host) forgotten() uint64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.epoch
}

// pass takes up what the history asked, tells the writers what the history holds if the host has reason to read it back, closes what the host owes the history, writes the
// updates that waited for their interval and then asks each writer for each topic that is waiting. What was owed is closed first, so that a scope that a writer lists again, as
// when the plugin of its connections came back, is a new listing of the scope and not one the closing comes after.
func (h *Host) pass(ctx context.Context, epoch uint64, environment graphhistory.Environment) error {
	h.takeUp()
	if err := h.remember(ctx, environment); err != nil {
		return err
	}
	for i := range h.writers {
		h.mu.Lock()
		owed := slices.Sorted(maps.Keys(h.closing[i]))
		h.mu.Unlock()
		applied, err := h.withdraw(ctx, epoch, i, environment, owed)
		if err != nil {
			return err
		}
		if applied {
			// What a closing owed by an earlier pass held back is listed now.
			h.mu.Lock()
			h.pendingAll = true
			h.mu.Unlock()
		}
	}
	if err := h.release(epoch, environment); err != nil {
		return err
	}
	topics, err := h.takePending(epoch)
	if err != nil {
		return err
	}
	for _, topic := range topics {
		for i, w := range h.writers {
			if err = h.list(ctx, epoch, i, environment, w, topic); err != nil {
				return err
			}
		}
	}
	return nil
}

// withdraw writes the closing of each scope that does not wait for the history with one written already, and takes out of what is owed those that are seen applied. It says
// whether any was.
func (h *Host) withdraw(ctx context.Context, epoch uint64, index int, environment graphhistory.Environment, scopes []string) (bool, error) {
	typ, applied := h.writers[index].Name(), false
	for _, scope := range scopes {
		population := graphhistory.Population{Environment: environment, Type: typ, Scope: scope}
		done, waits, err := h.seen(ctx, epoch, index, population)
		if err == nil && !done && !waits {
			if err = h.end(epoch, index, population); err == nil {
				// A history that commits as it is given has answered by now.
				done, _, err = h.seen(ctx, epoch, index, population)
			}
		}
		if err != nil {
			return false, err
		}
		applied = applied || done
	}
	return applied, nil
}

// seen reads back the closing of a population that the host wrote, when it wrote one and the history has not asked for the population since. It says whether the closing was
// applied, and whether it waits for the history to answer it. An answered closing is taken out of what is owed when the history holds nothing live of the population;
// otherwise the history refused it, and it is to be written again.
func (h *Host) seen(ctx context.Context, epoch uint64, index int, population graphhistory.Population) (bool, bool, error) {
	h.mu.Lock()
	fence, written := h.sent[index][population.Scope]
	h.mu.Unlock()
	if !written {
		return false, false, nil
	}
	answered, live, err := h.gate.Holds(ctx, population, fence)
	if err != nil {
		return false, false, err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.epoch != epoch {
		return false, false, errForgotten
	}
	if _, asked := h.sent[index][population.Scope]; !asked || !answered {
		return false, asked, nil
	}
	delete(h.sent[index], population.Scope)
	if !live {
		delete(h.closing[index], population.Scope)
	}
	return !live, false, nil
}

// takeUp takes up what the history asked that may be by now: what it holds is read back, and every type is listed whole.
func (h *Host) takeUp() {
	now := h.gate.Now()
	h.mu.Lock()
	defer h.mu.Unlock()
	maps.DeleteFunc(h.answered, func(_ graphhistory.Population, at time.Time) bool { return now.Sub(at) >= RetryAfter })
	for population, due := range h.asked {
		if !due.After(now) {
			delete(h.asked, population)
			h.answered[population] = now
			h.pendingAll = true
			h.doubted++
		}
	}
}

// asks says whether the history asked for the population, or for its type, and no pass has taken that up. The caller holds mu.
func (h *Host) asks(population graphhistory.Population) bool {
	for _, scope := range [...]string{population.Scope, ""} {
		if _, ok := h.asked[graphhistory.Population{Environment: population.Environment, Type: population.Type, Scope: scope}]; ok {
			return true
		}
	}
	return false
}

// remember reads back what the history holds of each type and tells the writers, before they list anything in a run and again when the history asks: what an earlier run
// recorded and no run says any more, or what the history refused to close, is theirs to close, and nothing else can, for the history never deletes live state and a person cannot
// clear this environment.
func (h *Host) remember(ctx context.Context, environment graphhistory.Environment) error {
	h.mu.Lock()
	doubted, done := h.doubted, h.readBack == h.doubted
	h.mu.Unlock()
	if done {
		return nil
	}
	for _, w := range h.writers {
		live, err := h.gate.Live(ctx, environment, w.Name())
		if err != nil {
			return err
		}
		w.Remembers(live)
	}
	h.mu.Lock()
	h.readBack = doubted
	h.mu.Unlock()
	return nil
}

// release writes the updates that waited for the interval of their owner to end, those that its interval allows now.
func (h *Host) release(epoch uint64, environment graphhistory.Environment) error {
	for i, w := range h.writers {
		h.mu.Lock()
		waiting := slices.Sorted(maps.Keys(h.deferred[i]))
		h.mu.Unlock()
		for _, scope := range waiting {
			h.mu.Lock()
			listing, held := h.deferred[i][scope]
			h.mu.Unlock()
			if !held {
				continue
			}
			if err := h.publish(epoch, i, graphhistory.Population{Environment: environment, Type: w.Name(), Scope: scope}, listing); err != nil {
				return err
			}
		}
	}
	return nil
}

// due returns a channel that receives when an update or a request that waits may be written, or a closing that was not seen applied is to be written again, and nil when
// none waits: nothing runs while nothing waits.
func (h *Host) due() <-chan time.Time {
	now := h.gate.Now()
	h.mu.Lock()
	var next time.Time
	soonest := func(at time.Time) {
		if next.IsZero() || at.Before(next) {
			next = at
		}
	}
	for i, waiting := range h.deferred {
		for _, listing := range waiting {
			soonest(h.accounts[i][listing.Owner].start.Add(ChangeInterval))
		}
	}
	if slices.ContainsFunc(h.closing, func(owed map[string]struct{}) bool { return len(owed) > 0 }) {
		soonest(now.Add(RetryAfter))
	}
	ready := false
	for _, at := range h.asked {
		if at.After(now) {
			soonest(at)
		} else {
			ready = true
		}
	}
	h.mu.Unlock()
	if ready {
		// The pass that ran did not take it up.
		h.signal()
	}
	if next.IsZero() {
		return nil
	}
	return h.gate.After(max(0, next.Sub(now)))
}

// name returns the handle of the host environment, which the history is asked for once, and gives the environment its size cap when it is new. An environment that the
// history does not hold when the cap is given is errNotHeld, and is forgotten: nothing may be written into it before it has its cap. A handle the history forgot while it was
// asked for is held by nobody.
func (h *Host) name(ctx context.Context, epoch uint64) (graphhistory.Environment, error) {
	if known := h.Environment(); known != "" {
		return known, nil
	}
	handle, err := h.sink.EnsureEnvironment(ctx, EnvironmentSpec())
	if err != nil {
		return "", err
	}
	// The handle is held while the cap is given, so that a change of the limit that comes meanwhile gives its cap to this environment too.
	h.mu.Lock()
	if h.epoch != epoch {
		h.mu.Unlock()
		return "", errForgotten
	}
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

// inEnvironment returns the listings with the host's environment on each edge to a resource of the host that names none,
// which only the host knows. What the writer gave is not written into: it may keep it for the next listing, in an
// environment that by then is another. An edge to anything else is left as it is, and refused.
func inEnvironment(environment graphhistory.Environment, listings []Listing) []Listing {
	own := func(edge graphhistory.Edge) bool {
		return edge.Target.Environment == "" && strings.HasPrefix(edge.Target.Type, Prefix)
	}
	out := slices.Clone(listings)
	for i := range out {
		copied := false
		for j, member := range out[i].Members {
			if !slices.ContainsFunc(member.Edges, own) {
				continue
			}
			if !copied {
				out[i].Members, copied = slices.Clone(out[i].Members), true
			}
			edges := slices.Clone(member.Edges)
			for k := range edges {
				if own(edges[k]) {
					edges[k].Target.Environment = environment
				}
			}
			out[i].Members[j].Edges = edges
		}
	}
	return out
}

// list records what a writer says of a topic: each [Ended] scope as a listing of nothing and then as an observation that stopped, each [Unvouched] scope as an observation
// that stopped, and then each [Listed] scope as a complete listing of its population, in which the members it names are the population and the history closes the ones it
// does not. What ends is withdrawn before anything is published, whatever order the writer names the scopes in, so that a scope is never observed together with the one that
// replaces it, and a bound the writer keeps is never exceeded for a moment.
func (h *Host) list(ctx context.Context, epoch uint64, index int, environment graphhistory.Environment, w Writer, topic string) error {
	listings, err := w.Lists(ctx, topic)
	if err != nil {
		return err
	}
	ready, left := accepted(w.Sensitivity(), inEnvironment(environment, listings))
	// The closings are owed before any frame is queued, so that a pass that fails part of the way loses none of them.
	h.owe(index, ready)
	var ending []string
	for _, listing := range ready {
		switch listing.Fate {
		case Ended:
			// A closing that waits for the history was read back above, when the pass began.
			h.mu.Lock()
			_, waits := h.sent[index][listing.Scope]
			h.mu.Unlock()
			if !waits {
				ending = append(ending, listing.Scope)
			}
		case Unvouched:
			h.unvouch(index, graphhistory.Population{Environment: environment, Type: w.Name(), Scope: listing.Scope})
		case Listed:
		}
	}
	if _, err = h.withdraw(ctx, epoch, index, environment, ending); err != nil {
		return err
	}
	for _, listing := range ready {
		if listing.Fate != Listed {
			continue
		}
		if err = h.publish(epoch, index, graphhistory.Population{Environment: environment, Type: w.Name(), Scope: listing.Scope}, listing); err != nil {
			return err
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

// publish writes a listed scope, unless the history was last given what it lists: that is no write and no version. A scope that is new is written at once, and so is the update
// of one whose owner has updates left in its interval; an update beyond them waits, and the latest listing of the scope is written when the interval has ended. A scope whose
// closing is owed, or whose request no pass has taken up, is not written: what ends the one or takes up the other lists it again.
func (h *Host) publish(epoch uint64, index int, population graphhistory.Population, listing Listing) error {
	digest := digestOf(listing.Members)
	h.mu.Lock()
	if _, owed := h.closing[index][listing.Scope]; owed || h.asks(population) {
		delete(h.deferred[index], listing.Scope)
		h.mu.Unlock()
		return nil
	}
	held, observed := h.state[index].listed[listing.Scope]
	if observed && held == digest {
		delete(h.deferred[index], listing.Scope)
		h.mu.Unlock()
		return nil
	}
	h.mu.Unlock()
	if observed && listing.Owner != "" && !h.spend(index, listing.Owner) {
		h.mu.Lock()
		if h.deferred[index] == nil {
			h.deferred[index] = make(map[string]Listing)
		}
		h.deferred[index][listing.Scope] = listing
		h.mu.Unlock()
		return nil
	}
	h.mu.Lock()
	delete(h.deferred[index], listing.Scope)
	h.mu.Unlock()
	return h.write(epoch, index, population, listing.Members, digest)
}

// spend takes one of the updates an owner may make in its interval, and says whether it had one. The interval of an owner begins at its first update after the one before it
// ended.
func (h *Host) spend(index int, owner string) bool {
	now := h.gate.Now()
	h.mu.Lock()
	defer h.mu.Unlock()
	held := h.accounts[index][owner]
	if held.start.IsZero() || now.Sub(held.start) >= ChangeInterval {
		held = account{start: now, spent: 0}
	}
	allowed := held.spent < ChangesPerInterval
	if allowed {
		held.spent++
	}
	if h.accounts[index] == nil {
		h.accounts[index] = make(map[string]account)
	}
	h.accounts[index][owner] = held
	return allowed
}

// digestOf says what a listing holds, so that one that holds what the history was last given is not written again: the members as the history takes them, in the order of
// their names.
func digestOf(members []graphhistory.Upsert) [sha256.Size]byte {
	ordered := slices.Clone(members)
	slices.SortFunc(ordered, func(a, b graphhistory.Upsert) int { return cmp.Compare(a.Name, b.Name) })
	hash := sha256.New()
	encoder := json.NewEncoder(hash)
	for i := range ordered {
		// A member the history can hold is plain data, which encodes; a listing is never taken for another by what could not be.
		_ = encoder.Encode(&ordered[i])
	}
	var sum [sha256.Size]byte
	hash.Sum(sum[:0])
	return sum
}

// digestOfKeys says what nodes hold which keys, whatever order they come in.
func digestOfKeys(nodes []Node) [sha256.Size]byte {
	slices.SortFunc(nodes, func(a, b Node) int {
		return cmp.Or(cmp.Compare(a.Type, b.Type), cmp.Compare(a.Scope, b.Scope), cmp.Compare(a.Name, b.Name))
	})
	hash := sha256.New()
	encoder := json.NewEncoder(hash)
	for i := range nodes {
		// A node is plain data, which encodes.
		_ = encoder.Encode([]string{nodes[i].Type, nodes[i].Scope, nodes[i].Name})
		_ = encoder.Encode(nodes[i].Keys)
	}
	var sum [sha256.Size]byte
	hash.Sum(sum[:0])
	return sum
}

// write queues one listing of a scope and notes what the history was given of it: it is observed from now. A listing whose population the history asks for meanwhile is not
// noted: the pass that takes the request up writes it.
func (h *Host) write(epoch uint64, index int, population graphhistory.Population, members []graphhistory.Upsert, digest [sha256.Size]byte) error {
	if err := h.send(epoch, index, population, members); err != nil {
		return err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.epoch != epoch {
		return errForgotten
	}
	if h.asks(population) {
		return nil
	}
	if h.state[index].listed == nil {
		h.state[index].listed = make(map[string][sha256.Size]byte)
	}
	if _, was := h.state[index].listed[population.Scope]; !was {
		h.observedChanged = true
	}
	h.state[index].listed[population.Scope] = digest
	return nil
}

// send queues one listing: a snapshot of the population in parts of a bounded size, which is complete. It begins none in an environment the history forgot.
func (h *Host) send(epoch uint64, index int, population graphhistory.Population, members []graphhistory.Upsert) error {
	h.mu.Lock()
	if h.epoch != epoch {
		h.mu.Unlock()
		return errForgotten
	}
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
	return h.sink.EndSnapshot(population, true)
}

func add(set *map[string]struct{}, scope string) {
	if *set == nil {
		*set = make(map[string]struct{})
	}
	(*set)[scope] = struct{}{}
}

// end closes every member the history holds of a population, with a complete listing of nothing, and stops observing it. When the history took the listing without asking for
// the population meanwhile, the closing is kept as written, to be read back. It writes nothing of a population whose request no pass has taken up.
func (h *Host) end(epoch uint64, index int, population graphhistory.Population) error {
	h.mu.Lock()
	held := h.asks(population)
	h.mu.Unlock()
	if held {
		return nil
	}
	if err := h.send(epoch, index, population, nil); err != nil {
		return err
	}
	// The reset is given after the instant is taken: an answer is complete at least up to the last frame of its populations, so it reaches the instant once the closing is
	// answered.
	fence := h.sink.Clock()
	h.mu.Lock()
	if h.epoch != epoch {
		h.mu.Unlock()
		return errForgotten
	}
	if !h.asks(population) {
		if h.sent[index] == nil {
			h.sent[index] = make(map[string]graphhistory.Instant)
		}
		h.sent[index][population.Scope] = fence
	}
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
	if _, observed := h.state[index].listed[scope]; observed {
		h.observedChanged = true
	}
	delete(h.state[index].touched, scope)
	delete(h.state[index].listed, scope)
	delete(h.state[index].invalid, scope)
	delete(h.deferred[index], scope)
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

// announce tells the gate that what the host observes changed, once for what a pass or a reset changed.
func (h *Host) announce() {
	h.mu.Lock()
	changed := h.observedChanged
	h.observedChanged = false
	h.mu.Unlock()
	if changed {
		h.gate.Observing()
	}
}

// announceKeys tells the gate that the nodes the writers listed hold other keys. Only the pass, which has the writers list, calls it.
func (h *Host) announceKeys() {
	if keyed := digestOfKeys(h.Keyed()); keyed != h.keyed {
		h.keyed = keyed
		h.gate.KeysChanged()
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
	h.drop()
	h.pendingAll = true
	h.mu.Unlock()
	for _, population := range touched {
		h.resetPopulation(population, reason)
	}
	h.announce()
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
