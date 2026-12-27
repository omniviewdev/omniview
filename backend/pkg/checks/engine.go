package checks

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/omniviewdev/plugin-sdk/pkg/check"
	"github.com/omniviewdev/plugin-sdk/pkg/check/eval"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
)

const (
	// DefaultTurn is how many evaluations a worker makes before it gives its place to another pass: the budget of one turn
	// of the derived engine.
	DefaultTurn = 4096
	// MaxWorkers is the most evaluations that run at the same time, by default.
	MaxWorkers = 4
	// coresPerWorker is how many cores the default pool leaves for each of its workers: it takes half of them.
	coresPerWorker = 2
)

var (
	// ErrClosed is what a call on a closed engine returns.
	ErrClosed = errors.New("the engine is closed")
	// ErrObserved is what Observe returns for a connection the engine already watches.
	ErrObserved = errors.New("the connection is already observed")
	// ErrNotObserved is what Evaluate returns for a subject of a connection the engine does not watch.
	ErrNotObserved = errors.New("the connection is not observed")
)

// Options tune an engine.
type Options struct {
	// Workers is how many evaluations run at the same time. Zero means half the cores, and at least one and at most
	// MaxWorkers.
	Workers int
	// Turn is the most evaluations that a worker makes before it gives its place to another pass. Zero means DefaultTurn. A
	// check with Each is evaluated once for each part of a subject, and each part counts.
	Turn int
	// PluginFindings is how many live findings the checks of one plugin may hold on one connection. Zero means
	// MaxPluginFindings.
	PluginFindings int
	// MinClockStep is the shortest time between two steps of a clock, and between its start and its first: a shorter step
	// is taken at this one, and still reads now rounded to its own. A change of an object is judged at once, whenever the
	// clock last stepped. Zero means no floor beyond what the check format sets.
	MinClockStep time.Duration
}

// sleepGap is how late a timer of the engine fires for it to have slept, and not only been kept waiting; sleepSettle is how long after that the age of what is held is
// not judged, unless a list comes first.
const (
	sleepGap    = time.Minute
	sleepSettle = 2 * time.Minute
)

// cadence is the time of the clock of the checks that share one step.
type cadence struct {
	// last is the start of the step that the latest tick judged the checks at.
	last time.Time
}

// Engine judges the objects of the connections it watches with the checks of the packs it loads, keeps the findings and
// the coverage, and runs under budgets, with nothing to do and nothing running while nothing changes.
//
// The objects come from an Inputs adapter, which feeds the engine events; the engine judges them on the goroutine that
// feeds them, in turns that the scheduler shares out by connection, and records what it finds in the Store. A clock check
// and a suppression that ends are the only things that wake it, each by one timer of the injected clock.
//
// An Engine is safe for concurrent use.
type Engine struct {
	ports  Ports
	ctx    context.Context
	cancel context.CancelFunc
	lib    *library
	store  *Store
	sched  *scheduler
	turn   int
	// minStep is Options.MinClockStep.
	minStep time.Duration
	seeds   seeds
	// evaluations counts the evaluations of a check on a subject, and prefiltered the ones that an anchor of the check decided
	// without a run of CEL.
	evaluations atomic.Uint64
	prefiltered atomic.Uint64

	// reconcileMu serializes the reading of the settings: one connection is brought to what they say at a time. It is held
	// across calls of the ports, and by nothing that runs on the path of an event.
	reconcileMu sync.Mutex
	watchStop   func()

	// mu guards what follows. It is held only to read or change it, never across a call of a port or of the store.
	mu       sync.Mutex
	closed   bool
	conns    map[string]*connState
	envUses  map[string]int
	breaches breachLog
	cadences map[time.Duration]*cadence
	armed    []time.Time
	expiry   time.Time
	// release is when the hold that a sleep put on the types ends, or zero.
	release     time.Time
	dirty       map[string]struct{}
	reconciling bool

	// work counts what runs on a connection, scans included, and scans counts the goroutines that judge again or read the
	// settings, which Flush waits for. timers counts the goroutines that wait for a timer.
	work   sync.WaitGroup
	scans  sync.WaitGroup
	timers sync.WaitGroup
}

// New returns an engine over the ports. ctx is the context that the engine gives the ports for work that is not a call: it
// carries the caller that background evaluation runs as, and it is the one the sink is told with. The engine runs no
// goroutine until something changes, and Close stops what runs.
func New(ctx context.Context, ports Ports, options Options) *Engine {
	e := new(Engine)
	e.ports = ports
	e.ctx, e.cancel = context.WithCancel(ctx)
	var kinds []check.Kind
	if ports.Bindings != nil {
		kinds = ports.Bindings.Kinds()
	}
	e.lib = newLibrary(kinds...)
	budget := options.PluginFindings
	if budget <= 0 {
		budget = MaxPluginFindings
	}
	e.store = newStore(ctx, ports.Clock, ports.Sink, Retention, budget)
	workers := options.Workers
	if workers <= 0 {
		workers = min(MaxWorkers, max(1, runtime.GOMAXPROCS(0)/coresPerWorker))
	}
	e.minStep = options.MinClockStep
	e.turn = options.Turn
	if e.turn <= 0 {
		e.turn = DefaultTurn
	}
	e.sched = newScheduler(workers, ports.Redactor, ports.Bindings)
	e.seeds = newSeeds()
	e.conns = make(map[string]*connState)
	e.envUses = make(map[string]int)
	e.breaches = make(breachLog)
	e.cadences = make(map[time.Duration]*cadence)
	e.dirty = make(map[string]struct{})
	return e
}

// LoadPacks loads the checks of the packs of a plugin, replacing what the plugin had loaded, and returns what could not
// be loaded. The connections change to match: a check that is new is judged on the objects the engine knows, one that is
// gone or whose major version changed has its findings withdrawn, and one that changed is judged again.
func (e *Engine) LoadPacks(plugin string, packs []check.Pack) []check.Issue {
	issues := e.lib.load(plugin, packs)
	e.reconcileMu.Lock()
	defer e.reconcileMu.Unlock()
	if e.ctx.Err() != nil {
		return issues
	}
	for _, c := range e.connections() {
		_ = e.reconcile(c)
	}
	return issues
}

// Target is a loaded check and the type it reads.
type Target struct {
	Check CheckInfo
	// Body says the check reads the body of its objects.
	Body bool
	// Type is the type pattern of the check's target, and Provider the provider it targets.
	Type     string
	Provider string
	// Severity is what a person set for the check on a connection, in the coverage of one: empty for the declared one.
	Severity severity.Severity
}

// Targets lists what the loaded checks of an owner read, whether or not a connection is watched.
func (e *Engine) Targets(owner string) []Target {
	var targets []Target
	for _, ck := range e.lib.checks() {
		if data := ck.Data(); ck.Owner() == owner {
			targets = append(targets, Target{
				Check: CheckInfo{ID: data.ID, Maturity: data.Maturity}, Type: data.Target.Type, Provider: data.Target.Provider,
				Body: ck.NeedsBody(),
			})
		}
	}
	return targets
}

// connections returns the connections the engine watches, ordered by id.
func (e *Engine) connections() []*connState {
	e.mu.Lock()
	defer e.mu.Unlock()
	conns := make([]*connState, 0, len(e.conns))
	for _, id := range slices.Sorted(maps.Keys(e.conns)) {
		conns = append(conns, e.conns[id])
	}
	return conns
}

// Observe starts watching a connection: it reads the settings of its checks, asks the adapter for the objects of the types
// they target, and judges what the adapter feeds. It returns once the connection is set up, and with it the objects the
// adapter fed before it returned.
func (e *Engine) Observe(connection Connection) error {
	e.reconcileMu.Lock()
	defer e.reconcileMu.Unlock()
	e.mu.Lock()
	switch {
	case e.closed:
		e.mu.Unlock()
		return ErrClosed
	case e.conns[connection.ID] != nil:
		e.mu.Unlock()
		return ErrObserved
	}
	c := newConnState(connection)
	c.lender, _ = e.ports.Inputs.(Lender)
	e.conns[connection.ID] = c
	e.mu.Unlock()
	err := e.startWatch()
	if err == nil {
		err = e.reconcile(c)
	}
	if err != nil {
		e.forget(c)
	}
	return err
}

// startWatch asks the settings to tell the engine when they change, once. reconcileMu is held.
func (e *Engine) startWatch() error {
	if e.watchStop != nil {
		return nil
	}
	stop, err := e.ports.Settings.Watch(e.ctx, e.settingsChanged)
	if err != nil {
		return err
	}
	e.watchStop = stop
	return nil
}

// Forget stops watching a connection: the adapter is told to stop, the findings of the connection are withdrawn, and
// everything the engine held for it is dropped.
func (e *Engine) Forget(connection string) {
	e.reconcileMu.Lock()
	defer e.reconcileMu.Unlock()
	e.mu.Lock()
	c := e.conns[connection]
	e.mu.Unlock()
	if c != nil {
		e.forget(c)
	}
}

// WithdrawType takes back what the engine holds of one type of a connection: the findings on it are withdrawn and
// forgotten, evidence, sentence and all, and what is fed of it next is judged as new. It is for a type that reads
// otherwise than when they were found, so that what they hold may not be kept. The adapter has stopped feeding the type
// as it was before the call. stands, when set, is asked once the engine's locks are held: a caller whose reason has
// passed while it waited for them takes nothing back, and is answered false: what it meant to take back is still held.
func (e *Engine) WithdrawType(connection, typ string, stands func() bool) bool {
	e.reconcileMu.Lock()
	defer e.reconcileMu.Unlock()
	e.mu.Lock()
	c := e.conns[connection]
	e.mu.Unlock()
	if c == nil {
		return true
	}
	held := false
	// Deferred before the unlock of the turns, so that the port hears of it once nothing more is asked of the type.
	defer func() {
		if held {
			e.changed(connection)
		}
	}()
	// The turns that are recording what they found end first.
	c.turns.Lock()
	defer c.turns.Unlock()
	if stands != nil && !stands() {
		return false
	}
	if ts := c.typeState(typ, false); ts != nil {
		held = true
		c.detach(ts)
		ts.mu.Lock()
		e.dropEnvs(ts.env)
		e.dropLent(ts)
		ts.env = eval.Env{Facts: nil, Body: nil}
		ts.mu.Unlock()
	}
	e.store.ForgetType(connection, typ)
	return true
}

// forget drops a connection. reconcileMu is held.
func (e *Engine) forget(c *connState) {
	c.closing.Store(true)
	e.mu.Lock()
	c.gone = true
	delete(e.conns, c.conn.ID)
	e.mu.Unlock()
	c.mu.Lock()
	feed, stop := c.feed, c.stop
	c.feed, c.stop = nil, nil
	for _, run := range c.runs {
		run.retired.Store(true)
	}
	c.mu.Unlock()
	if feed != nil {
		feed.live.Store(false)
		stop()
	}
	c.work.Wait()
	e.store.Forget(c.conn.ID)
	for _, ts := range c.typeStates() {
		ts.mu.Lock()
		e.dropEnvs(ts.env)
		e.dropLent(ts)
		ts.mu.Unlock()
	}
	now := e.ports.Clock.Now()
	e.mu.Lock()
	for key := range e.breaches {
		if key.connection == c.conn.ID {
			delete(e.breaches, key)
		}
	}
	e.rebuildCadences(now)
	e.armLocked()
	e.mu.Unlock()
	e.changed(c.conn.ID)
}

// Evaluate judges one subject now, with every check that runs on its connection and targets its type, and records what it
// finds like any other evaluation. It returns the evaluations, which the caller must not change: the findings hold
// the evidence of the ones that fired. It is the re-check after a fix, a tool's question and the tests'. The subject is
// lent for the call, as everywhere. The connection must be observed.
func (e *Engine) Evaluate(ctx context.Context, subject Subject) ([]eval.Evaluation, error) {
	e.mu.Lock()
	c := e.conns[subject.Connection]
	e.mu.Unlock()
	if c == nil {
		return nil, ErrNotObserved
	}
	if !e.enter(c, false) {
		return nil, ErrClosed
	}
	defer e.leave(c)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer context.AfterFunc(e.ctx, cancel)()
	if len(c.runsFor(subject.Type)) == 0 {
		return nil, nil
	}
	p := e.newPass(c, c.typeState(subject.Type, true), classEvent, modeEvery)
	if err := p.run(ctx, []Subject{subject}); err != nil {
		return nil, err
	}
	p.finish()
	return p.out, nil
}

// LoadedCheck is one check the engine has loaded. Its data is not to be changed.
type LoadedCheck struct {
	Owner string
	Major int
	Data  check.Check

	compiled *eval.Check
}

// Accepts says the check runs with what a person set for its parameters.
func (c LoadedCheck) Accepts(params map[string]json.RawMessage) bool {
	_, err := c.compiled.BindParams(params)
	return err == nil
}

// Checks lists every loaded check, ordered by id.
func (e *Engine) Checks() []LoadedCheck {
	compiled := e.lib.checks()
	loaded := make([]LoadedCheck, len(compiled))
	for i, one := range compiled {
		loaded[i] = LoadedCheck{Owner: one.Owner(), Major: one.Major(), Data: one.Data(), compiled: one}
	}
	return loaded
}

// Check is the loaded check of an id, which declares the links between findings: see [eval.DeclaredLinks].
func (e *Engine) Check(id string) (*eval.Check, bool) {
	c := e.lib.find(id)
	return c, c != nil
}

// Findings answers a query with the findings of every connection, in the order of a Snapshot.
func (e *Engine) Findings(query Query) Snapshot { return e.store.Findings(query) }

// Coverage says what the engine covered for one connection and what it could not.
func (e *Engine) Coverage(connection string) Coverage { return e.store.Coverage(connection) }

// Stats counts what the engine holds of the findings and what it has yet to tell the sink. A depth of the queue that keeps
// growing says the sink is slower than the engine: the queue is not bounded, because dropping a transition would lose a
// record of what happened.
func (e *Engine) Stats() Stats { return e.store.Stats() }

// Undecided counts the checks that could not decide of one subject; see [Store.Undecided].
func (e *Engine) Undecided(connection, typ, key string) int {
	return e.store.Undecided(connection, typ, key)
}

// Evaluations returns how many evaluations of a check on a subject the engine has made. It does not move while nothing
// changes.
func (e *Engine) Evaluations() uint64 { return e.evaluations.Load() }

// Prefiltered returns how many of those evaluations an anchor of the check decided: the subject failed a test of one fact that
// the predicate cannot pass without, so the engine did not run CEL.
func (e *Engine) Prefiltered() uint64 { return e.prefiltered.Load() }

// Flush waits until the scans that are running have finished and what the sink was told has reached it. It does not wait for
// a timer, and it is for shutdown and for tests.
func (e *Engine) Flush() {
	e.scans.Wait()
	e.store.Flush()
}

// Close stops the engine: the adapters are stopped, what is judging finishes its turn, the timers end, and the sink hears
// of what was recorded. After Close no event is judged. It returns nil.
func (e *Engine) Close() error {
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return nil
	}
	e.closed = true
	conns := slices.Collect(maps.Values(e.conns))
	e.mu.Unlock()
	e.cancel()
	e.reconcileMu.Lock()
	if e.watchStop != nil {
		e.watchStop()
		e.watchStop = nil
	}
	for _, c := range conns {
		c.closing.Store(true)
		c.mu.Lock()
		feed, stop := c.feed, c.stop
		c.feed, c.stop = nil, nil
		c.mu.Unlock()
		if feed != nil {
			feed.live.Store(false)
			stop()
		}
	}
	e.reconcileMu.Unlock()
	e.work.Wait()
	e.scans.Wait()
	e.timers.Wait()
	e.store.Close()
	return nil
}

// enter registers a call or a scan that runs on a connection, and reports false when the engine is closed or the connection
// forgotten. A caller that got true calls leave.
func (e *Engine) enter(c *connState, scan bool) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed || c.gone {
		return false
	}
	e.work.Add(1)
	c.work.Add(1)
	if scan {
		e.scans.Add(1)
	}
	return true
}

func (e *Engine) leave(c *connState) {
	c.work.Done()
	e.work.Done()
}

// feed is what an adapter feeds one observation of one connection with.
type feed struct {
	e *Engine
	c *connState
	// live says the observation has not been stopped.
	live atomic.Bool
	// replaces is the observation that this one takes over from, while it is being set up. From the first list, event or
	// reset of a type that this one delivers, that one is muted for the type, so that one observation at a time delivers it.
	// A type this one has not joined yet is still heard from that one.
	replaces atomic.Pointer[feed]
	// mu guards muted, the types another observation took over.
	mu    sync.Mutex
	muted map[string]bool
}

var _ InputSink = (*feed)(nil)

// enter admits a delivery of a type and, with takesOver set, takes the type over from the observation this one replaces.
func (f *feed) enter(typ string, takesOver bool) bool {
	if !f.live.Load() || f.isMuted(typ) {
		return false
	}
	if old := f.replaces.Load(); old != nil && takesOver {
		old.mute(typ)
	}
	return f.e.enter(f.c, false)
}

func (f *feed) isMuted(typ string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.muted[typ]
}

func (f *feed) mute(typ string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.muted == nil {
		f.muted = make(map[string]bool)
	}
	f.muted[typ] = true
}

// unmute gives the observation back what one that failed to be set up had taken over.
func (f *feed) unmute() {
	f.mu.Lock()
	defer f.mu.Unlock()
	clear(f.muted)
}

func (f *feed) leave() { f.e.leave(f.c) }

// Upsert implements InputSink.
func (f *feed) Upsert(typ string, subjects []Subject) {
	if !f.enter(typ, true) {
		return
	}
	defer f.leave()
	if len(f.c.runsFor(typ)) == 0 {
		return
	}
	p := f.e.newPass(f.c, f.c.typeState(typ, true), classEvent, modeEvents)
	_ = p.run(f.e.ctx, subjects)
	p.finish()
}

// Remove implements InputSink.
func (f *feed) Remove(typ string, keys []string) {
	if !f.enter(typ, true) {
		return
	}
	defer f.leave()
	ts := f.c.typeState(typ, false)
	if ts != nil {
		ts.mu.Lock()
		defer ts.mu.Unlock()
	}
	for _, key := range keys {
		if ts != nil {
			delete(ts.table, f.e.seeds.key(key))
		}
		f.e.store.Gone(f.c.conn.ID, key)
	}
}

// Snapshot implements InputSink.
func (f *feed) Snapshot(typ string, subjects []Subject) {
	if !f.enter(typ, true) {
		return
	}
	defer f.leave()
	runs := f.c.runsFor(typ)
	if len(runs) == 0 {
		return
	}
	p := f.e.newPass(f.c, f.c.typeState(typ, true), classEvent, modeEvents)
	p.begin(subjects, runs)
	if err := p.run(f.e.ctx, subjects); err != nil {
		return
	}
	p.complete()
	f.e.listReleased(p)
}

// Reset implements InputSink.
func (f *feed) Reset(typ string) {
	if !f.enter(typ, true) {
		return
	}
	defer f.leave()
	if len(f.c.runsFor(typ)) == 0 {
		return
	}
	ts := f.c.typeState(typ, true)
	defer f.e.announce(f.c, ts)
	ts.mu.Lock()
	defer ts.mu.Unlock()
	ts.relisting = true
	f.e.store.Relist(f.c.conn.ID, typ)
}

// Partial implements InputSink.
func (f *feed) Partial(typ string, subjects []Subject) {
	if !f.enter(typ, true) {
		return
	}
	defer f.leave()
	runs := f.c.runsFor(typ)
	if len(runs) == 0 {
		return
	}
	p := f.e.newPass(f.c, f.c.typeState(typ, true), classEvent, modeEvents)
	p.beginPart(subjects, runs)
	if err := p.run(f.e.ctx, subjects); err != nil {
		return
	}
	p.completePart()
	f.e.listReleased(p)
}

// Schema implements InputSink.
func (f *feed) Schema(typ string) {
	// A schema says nothing of what the observation lists: it takes nothing over.
	if !f.enter(typ, false) {
		return
	}
	defer f.leave()
	ts := f.c.typeState(typ, false)
	if ts == nil {
		return
	}
	ts.mu.Lock()
	changed := f.e.readSchema(f.e.ctx, f.c, ts)
	ts.mu.Unlock()
	f.e.announce(f.c, ts)
	if changed.facts || changed.body {
		f.e.scanSchema(f.c, typ, changed)
	}
}

// begin starts a pass over a Snapshot: it numbers the list, finds the objects whose findings the list confirms though they
// did not change, and, the first time the type is listed, starts the counts of its checks over.
func (p *pass) begin(subjects []Subject, runs []*checkRun) {
	ts := p.ts
	ts.mu.Lock()
	first := p.number()
	p.removeAbsent(subjects)
	ts.mu.Unlock()
	p.start(first, subjects, runs)
}

// number numbers a list of the type and finds what it confirms. It says the type was never listed. ts.mu is held.
func (p *pass) number() bool {
	ts := p.ts
	ts.gen++
	p.gen = ts.gen
	first := !ts.listed
	ts.listed = true
	// A list is fresh.
	p.woke = !ts.heldUntil.IsZero()
	ts.heldUntil, ts.listedAt = time.Time{}, p.e.ports.Clock.Now().Round(0)
	if ts.relisting {
		p.restale = p.relistStale()
	}
	return first
}

// start is what a pass over a list does before it judges the first object.
func (p *pass) start(first bool, subjects []Subject, runs []*checkRun) {
	ts := p.ts
	p.covered = runs
	if first {
		for _, run := range runs {
			p.e.store.BeginPass(p.c.conn.ID, ts.typ, run.fc.ID)
		}
	}
	p.prepare(runs)
	p.budgeted = true
	p.allow = PassBudget * uint64(len(subjects))
}

// beginPart starts a pass over a part of a list. What the part does not name is marked unconfirmed and forgotten by the
// table, and resolves nothing.
func (p *pass) beginPart(subjects []Subject, runs []*checkRun) {
	ts := p.ts
	named := make(map[digest]struct{}, len(subjects))
	for i := range subjects {
		named[p.e.seeds.key(subjects[i].Key)] = struct{}{}
	}
	ts.mu.Lock()
	// What an earlier list left unconfirmed is found before this one marks more, so that what it names of that is judged.
	first := p.number()
	p.e.store.Unlisted(p.c.conn.ID, ts.typ, func(key string) bool {
		_, listed := named[p.e.seeds.key(key)]
		return listed
	})
	for d := range ts.table {
		if _, listed := named[d]; !listed {
			delete(ts.table, d)
		}
	}
	ts.mu.Unlock()
	p.start(first, subjects, runs)
}

// completePart ends the pass of a part of a list that was judged: what it named is confirmed or resolved, and nothing
// more of the type waits for a list. What it did not name has no entry in the table, so a later list judges it as new.
func (p *pass) completePart() {
	ts := p.ts
	ts.mu.Lock()
	ts.relisting = false
	ts.mu.Unlock()
	p.e.store.Settle(p.c.conn.ID, ts.typ)
	p.done()
	p.finish()
}

// done records that a pass over all the objects of the type has ended, of the checks that it covered from its start.
func (p *pass) done() {
	ids := make([]string, 0, len(p.covered))
	// A run that stopped may have been switched on again, and the row is then its successor's: no run is replaced while
	// the lock is held.
	p.c.turns.RLock()
	defer p.c.turns.RUnlock()
	for _, run := range p.covered {
		if !run.retired.Load() {
			ids = append(ids, run.fc.ID)
		}
	}
	p.e.store.PassDone(p.c.conn.ID, p.ts.typ, ids...)
}

// prepare says which of the checks of a pass the facts of the type refuse, before the pass judges an object, so that a
// type with none says it too.
func (p *pass) prepare(runs []*checkRun) {
	ts := p.ts
	// A run is retired, and its findings and coverage withdrawn, only while no turn is under way.
	p.standing(func() {
		ts.mu.Lock()
		defer ts.mu.Unlock()
		if !ts.envRead {
			p.e.readSchema(p.e.ctx, p.c, ts)
		}
		p.refuse(runs, p.e.programs(p.c, ts, runs, nil))
	})
}

// refuse tells the store which of the runs the facts of the type refuse. c.turns and ts.mu are held.
func (p *pass) refuse(runs []*checkRun, programs []typeProgram) {
	var refused map[string][]check.Issue
	for i, prog := range programs {
		if len(prog.refused) == 0 || runs[i].retired.Load() {
			continue
		}
		if refused == nil {
			refused = make(map[string][]check.Issue)
		}
		refused[runs[i].fc.ID] = prog.refused
	}
	if refused != nil {
		p.e.store.Refuse(p.c.conn.ID, p.ts.typ, refused)
	}
}

// relistStale returns the objects of the type that have a finding the relist marked stale. ts.mu is held.
func (p *pass) relistStale() map[digest]struct{} {
	stale := make(map[digest]struct{})
	for f := range p.e.store.Findings(connectionQuery(p.c.conn.ID)).All() {
		if f.Type == p.ts.typ && f.IsStale() && f.Stale.Cause == CauseRelist {
			stale[p.e.seeds.key(f.Key)] = struct{}{}
		}
	}
	return stale
}

// complete ends the pass of a Snapshot that judged the whole list: what the list does not name is gone, and the relist, if
// there was one, is settled.
func (p *pass) complete() {
	ts := p.ts
	ts.mu.Lock()
	p.gone()
	for key, held := range ts.table {
		if held.gen != p.gen {
			delete(ts.table, key)
		}
	}
	settle := ts.relisting
	ts.relisting = false
	ts.mu.Unlock()
	if settle {
		p.e.store.Settle(p.c.conn.ID, ts.typ)
	}
	p.done()
	p.finish()
}

// removeAbsent resolves the findings on the subjects of the type that a whole list does not name, before an object of
// the list is judged: what is gone takes no room of a budget from what replaced it. ts.mu is held.
func (p *pass) removeAbsent(subjects []Subject) {
	keys := p.e.store.liveSubjects(p.c.conn.ID, p.ts.typ)
	if len(keys) == 0 {
		return
	}
	absent := make(map[digest]string, len(keys))
	for _, key := range keys {
		absent[p.e.seeds.key(key)] = key
	}
	for i := range subjects {
		delete(absent, p.e.seeds.key(subjects[i].Key))
	}
	for _, key := range slices.Sorted(maps.Values(absent)) {
		delete(p.ts.table, p.e.seeds.key(key))
		p.e.store.Gone(p.c.conn.ID, key)
	}
}

// connectionQuery asks for the live findings of one connection.
func connectionQuery(connection string) Query {
	return Query{Connection: connection, Check: "", Subject: "", ID: "", State: "", MinSeverity: ""}
}

// gone resolves the findings on the subjects of the type that the list does not name, and forgets that a check could not
// decide of them. ts.mu is held.
func (p *pass) gone() {
	listed := func(key string) bool {
		held, ok := p.ts.table[p.e.seeds.key(key)]
		return ok && held.gen == p.gen
	}
	keys := p.e.store.undecidedUnlisted(p.c.conn.ID, p.ts.typ, listed)
	for f := range p.e.store.Findings(connectionQuery(p.c.conn.ID)).All() {
		if f.Type == p.ts.typ && !listed(f.Key) {
			keys = append(keys, f.Key)
		}
	}
	slices.Sort(keys)
	for _, key := range slices.Compact(keys) {
		p.e.store.Gone(p.c.conn.ID, key)
	}
}

// readSchema asks for the schema of a type and makes it the one the checks judge the objects of the type with. It reports
// what changed after it had been read once: the declarations of the facts, those of the body. ts.mu is held.
func (e *Engine) readSchema(ctx context.Context, c *connState, ts *typeState) schemaChange {
	env, err := e.ports.Inputs.Schema(ctx, c.conn, ts.typ)
	if err != nil {
		env = eval.Env{Facts: nil, Body: nil}
	}
	oldFacts, oldBody := envKeys(ts.env)
	newFacts, newBody := envKeys(env)
	read := ts.envRead
	factsChanged := !read || oldFacts != newFacts
	bodyChanged := !read || oldBody != newBody || (ts.envErr == nil) != (err == nil)
	ts.env, ts.envErr, ts.envRead = env, err, true
	ts.declared.Store(env.Facts)
	if factsChanged {
		// What the facts refuse is not what it was, or was not known of a type the port has heard of already.
		ts.told.Store(false)
		e.useEnv(newFacts)
		e.dropEnv(oldFacts)
	}
	if bodyChanged {
		e.useEnv(newBody)
		e.dropEnv(oldBody)
	}
	return schemaChange{facts: read && factsChanged, body: read && bodyChanged}
}

// schemaChange says which declarations of a type are not the ones it had.
type schemaChange struct{ facts, body bool }

// dropEnvs lets go of the declarations of a type.
func (e *Engine) dropEnvs(env eval.Env) {
	facts, body := envKeys(env)
	e.dropEnv(facts)
	e.dropEnv(body)
}

// useEnv and dropEnv count the types that declare their facts or bodies with a content key. When the last one lets go,
// the programs that the checks compiled for it are forgotten.
func (e *Engine) useEnv(key string) {
	if key == "" {
		return
	}
	e.mu.Lock()
	e.envUses[key]++
	e.mu.Unlock()
}

func (e *Engine) dropEnv(key string) {
	if key == "" {
		return
	}
	e.mu.Lock()
	e.envUses[key]--
	retired := e.envUses[key] <= 0
	if retired {
		delete(e.envUses, key)
	}
	e.mu.Unlock()
	if retired {
		for _, c := range e.lib.checks() {
			c.Release(key)
		}
	}
}

// typeProgram is what a check has for one type: its program, or why the facts of the type refuse it.
type typeProgram struct {
	program *eval.Program
	// loan is how the run reads the type where it is lent to its plugin, and nil where it reads it as it is. lent says
	// that the run judges what the loan shapes. unread says the run may not read the type: it judges none of it and
	// nothing is said of it here.
	loan   *Loan
	lent   bool
	unread bool
	// refused says which facts the check reads that the type does not declare.
	refused []check.Issue
}

// programs returns the program of each run for the type: none where the check has none, because the schema of the type is not
// available to a check that reads the body, or the check does not compile against it. ts.mu is held.
func (e *Engine) programs(c *connState, ts *typeState, runs []*checkRun, dst []typeProgram) []typeProgram {
	for _, run := range runs {
		var p typeProgram
		if c.lender != nil {
			loan, reads := c.lender.Loan(c.conn, run.fc.Plugin, ts.typ)
			// A run that may not read the type any more judges nothing: what takes the loan back tells the engine next.
			if !reads {
				dst = append(dst, typeProgram{program: nil, loan: nil, lent: false, unread: true, refused: nil})
				continue
			}
			if loan != nil {
				dst = append(dst, e.lentProgram(ts, run, loan))
				continue
			}
		}
		if !run.c.NeedsBody() || ts.envErr == nil {
			p.program, _ = run.c.Program(ts.env)
		}
		// Without the body, only the facts can refuse a check that compiled when it was loaded.
		if p.program == nil && ts.env.Facts != nil {
			if typed, issues := run.c.Program(eval.Env{Facts: ts.env.Facts, Body: nil}); typed == nil {
				p.refused = issues
			}
		}
		dst = append(dst, p)
	}
	return dst
}

// settingsChanged is what the settings call when they change. It only notes it: a goroutine reads them.
func (e *Engine) settingsChanged(connection string) {
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return
	}
	e.dirty[connection] = struct{}{}
	start := !e.reconciling
	if start {
		e.reconciling = true
		e.scans.Add(1)
	}
	e.mu.Unlock()
	if start {
		go e.reconcileLoop()
	}
}

// reconcileLoop brings the connections whose settings changed to what they say now, until none is left.
func (e *Engine) reconcileLoop() {
	defer e.scans.Done()
	for {
		e.mu.Lock()
		_, all := e.dirty[""]
		var conns []*connState
		for id := range e.dirty {
			if c := e.conns[id]; c != nil && !all {
				conns = append(conns, c)
			}
		}
		stop := len(e.dirty) == 0 || e.closed
		e.dirty = make(map[string]struct{})
		if stop {
			e.reconciling = false
		}
		e.mu.Unlock()
		if stop {
			return
		}
		if all {
			conns = e.connections()
		}
		slices.SortFunc(conns, func(a, b *connState) int { return strings.Compare(a.conn.ID, b.conn.ID) })
		e.reconcileMu.Lock()
		for _, c := range conns {
			if !c.closing.Load() {
				_ = e.reconcile(c)
			}
		}
		e.reconcileMu.Unlock()
	}
}

// plan is what a connection has to do to match the settings: the runs that were replaced, the checks whose findings are
// withdrawn, the runs that are new, and the types to observe.
type plan struct {
	retired  []*checkRun
	withdraw []string
	scan     []*checkRun
	wants    []Want
}

// reconcile brings a connection to what the settings and the loaded packs say. reconcileMu is held. The error is the one
// of the adapter that could not observe the types: the connection keeps what it had, and the next reconcile tries again.
func (e *Engine) reconcile(c *connState) error {
	desired := e.desiredRuns(c)
	suppressions, suppressionsErr := e.ports.Settings.Suppressions(e.ctx, c.conn.ID)
	pl, known := e.publish(c, desired)
	if suppressionsErr == nil {
		e.suppress(c, suppressions)
	}
	err := e.observe(c, pl.wants)
	e.dropTypes(c)
	for _, run := range pl.scan {
		for _, ts := range known {
			if c.judges(run, ts.typ) {
				e.request(c, ts.typ, true, run.fc.ID)
			}
		}
	}
	now := e.ports.Clock.Now()
	e.mu.Lock()
	e.rebuildCadences(now)
	e.armLocked()
	e.mu.Unlock()
	if len(pl.retired) > 0 || len(pl.scan) > 0 {
		e.changed(c.conn.ID)
	}
	return err
}

// publish makes the desired runs the ones of the connection: it stops the runs that were replaced or turned off, withdraws the
// findings of the checks that are gone, and starts the counts of the new ones. It returns what that asks of the connection,
// and the types whose objects may have been judged without a new check: the ones listed afterwards are judged with it.
//
// It waits for the turns that are recording what they found, so that none of them records a result of a run after it was
// withdrawn, and none reads a new run before its counts have started. The runs that stop do so first: a turn that is under way
// judges no further object with them, so that the wait is for the evaluation it is in and not for the rest of its turn, with
// the locks of whoever turns a plugin off held. A connection whose runs do not change waits for no turn: every load of a pack
// visits every connection, and what one plugin's checks do on theirs is no business of another's.
func (e *Engine) publish(c *connState, desired map[string]*checkRun) (plan, []*typeState) {
	var stopping []*checkRun
	c.mu.Lock()
	changes := len(desired) != len(c.runs)
	for id, run := range c.runs {
		if desired[id] != run {
			stopping, changes = append(stopping, run), true
		}
	}
	c.mu.Unlock()
	if !changes {
		return e.install(c, desired), c.typeStates()
	}
	for _, run := range stopping {
		run.retired.Store(true)
	}
	c.turns.Lock()
	known := c.typeStates()
	pl := e.install(c, desired)
	e.withdraw(c, pl)
	for _, run := range pl.scan {
		for _, ts := range known {
			if c.judges(run, ts.typ) {
				e.store.BeginPass(c.conn.ID, ts.typ, run.fc.ID)
			}
		}
	}
	c.turns.Unlock()
	e.forgetBreaches(c.conn.ID, pl.retired)
	return pl, known
}

// withdraw takes back what the runs that stopped hold. c.turns is held for writing.
func (e *Engine) withdraw(c *connState, pl plan) {
	for _, run := range pl.retired {
		if run.quarantined.Load() {
			e.store.Release(c.conn.ID, run.fc.ID)
		}
	}
	for _, id := range pl.withdraw {
		e.store.Withdraw(c.conn.ID, id)
	}
}

// desiredRuns returns the runs that the loaded checks and the settings ask for on a connection.
func (e *Engine) desiredRuns(c *connState) map[string]*checkRun {
	c.mu.Lock()
	held := c.runs
	c.mu.Unlock()
	desired := make(map[string]*checkRun)
	for _, ck := range e.lib.checks() {
		data := ck.Data()
		if data.Target.Provider != c.conn.Provider {
			continue
		}
		if run := e.runOf(c, ck, held[data.ID]); run != nil {
			desired[data.ID] = run
		}
	}
	return desired
}

// runOf returns the run of a check on a connection from what the settings say: nil when it is off, and the run it had
// when the settings cannot be read or its parameters cannot be bound, if that run is of the same check.
func (e *Engine) runOf(c *connState, ck *eval.Check, held *checkRun) *checkRun {
	keep := func() *checkRun {
		if held != nil && held.c == ck {
			return held
		}
		return nil
	}
	data := ck.Data()
	settings, err := e.ports.Settings.Check(e.ctx, c.conn.ID, CheckInfo{ID: data.ID, Maturity: data.Maturity})
	if err != nil {
		return keep()
	}
	if !settings.Enabled {
		return nil
	}
	params, err := ck.BindParams(settings.Params)
	if err != nil || tooLong(ck, params) {
		return keep()
	}
	run := newCheckRun(ck, settings.Params, params, findingCheck(ck, settings.Severity))
	if held != nil && held.same(run) {
		return held
	}
	return run
}

// tooLong reports whether the params give a binding a window that looks back further than it may. The evaluation of every
// object would then be over budget, which counts against the check, so the engine does not take such params.
func tooLong(ck *eval.Check, params eval.Params) bool {
	return slices.ContainsFunc(ck.Reads(params), func(read eval.Read) bool { return read.Reason == check.ReasonOverBudget })
}

// findingCheck is what a finding of a check records of it on a connection: the declared severity, or the one a person gave.
func findingCheck(ck *eval.Check, given severity.Severity) FindingCheck {
	data := ck.Data()
	fc := FindingCheck{
		Plugin: ck.Owner(), ID: data.ID, Version: data.Version, Major: ck.Major(),
		Severity: data.Severity, Declared: "",
	}
	if given != "" && given != data.Severity && check.ValidSeverity(given) == nil {
		fc.Severity, fc.Declared = given, data.Severity
	}
	return fc
}

// install makes the desired runs the ones of the connection, and returns what that asks of it.
func (e *Engine) install(c *connState, desired map[string]*checkRun) plan {
	var pl plan
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, id := range slices.Sorted(maps.Keys(c.runs)) {
		old, next := c.runs[id], desired[id]
		if next == old {
			continue
		}
		pl.retired = append(pl.retired, old)
		if next == nil || next.c.Major() != old.c.Major() {
			pl.withdraw = append(pl.withdraw, id)
		}
	}
	patterns := make(map[string]bool)
	for _, id := range slices.Sorted(maps.Keys(desired)) {
		next := desired[id]
		if c.runs[id] != next {
			pl.scan = append(pl.scan, next)
		}
		pattern := next.c.Data().Target.Type
		patterns[pattern] = patterns[pattern] || next.c.NeedsBody()
	}
	if len(pl.scan) > 0 {
		c.epoch++
		for _, run := range pl.scan {
			run.since.Store(c.epoch)
		}
	}
	for _, pattern := range slices.Sorted(maps.Keys(patterns)) {
		pl.wants = append(pl.wants, Want{Type: pattern, Body: patterns[pattern]})
	}
	c.runs = desired
	c.byType = make(map[string][]*checkRun)
	return pl
}

// forgetBreaches drops the breaches of the checks whose run was replaced: a check that changed is a new check as far as the
// budget goes.
func (e *Engine) forgetBreaches(connection string, retired []*checkRun) {
	if len(retired) == 0 {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, run := range retired {
		delete(e.breaches, breachKey{connection: connection, check: run.fc.ID})
	}
}

// suppress gives the store the suppressions of a connection if they are not the ones it has, and arms the timer for the
// time the first of them ends.
func (e *Engine) suppress(c *connState, list []Suppression) {
	c.mu.Lock()
	same := slices.Equal(c.suppressions, list)
	c.suppressions = slices.Clone(list)
	c.mu.Unlock()
	if same {
		return
	}
	e.store.SetSuppressions(c.conn.ID, list)
	e.refreshExpiry()
}

// refreshExpiry asks the store when the next suppression ends, and arms a timer for it.
func (e *Engine) refreshExpiry() {
	next, ok := e.store.Expire()
	e.mu.Lock()
	defer e.mu.Unlock()
	e.expiry = time.Time{}
	if ok {
		e.expiry = next
	}
	e.armLocked()
}

// observe asks the adapter for what the checks of the connection read, if it is not what it observes. The new
// observation starts before the old one stops, so that what the two share is not listed again for nothing.
func (e *Engine) observe(c *connState, wants []Want) error {
	c.mu.Lock()
	same := slices.Equal(c.wants, wants)
	c.mu.Unlock()
	if same {
		return nil
	}
	var next *feed
	var stop func()
	if len(wants) > 0 {
		next = &feed{e: e, c: c, live: atomic.Bool{}, replaces: atomic.Pointer[feed]{}, mu: sync.Mutex{}, muted: nil}
		next.live.Store(true)
		c.mu.Lock()
		old := c.feed
		c.mu.Unlock()
		next.replaces.Store(old)
		var err error
		stop, err = e.ports.Inputs.Observe(e.ctx, c.conn, wants, next)
		next.replaces.Store(nil)
		if err != nil {
			next.live.Store(false)
			if old != nil {
				old.unmute()
			}
			return err
		}
	}
	c.mu.Lock()
	previous, previousStop := c.feed, c.stop
	c.feed, c.stop, c.wants = next, stop, wants
	c.mu.Unlock()
	if previous != nil {
		previous.live.Store(false)
		previousStop()
	}
	return nil
}

// dropTypes forgets the types that no check of the connection targets any more.
func (e *Engine) dropTypes(c *connState) {
	for _, ts := range c.typeStates() {
		if len(c.runsFor(ts.typ)) > 0 {
			continue
		}
		c.detach(ts)
		ts.mu.Lock()
		e.dropEnvs(ts.env)
		e.dropLent(ts)
		ts.env = eval.Env{Facts: nil, Body: nil}
		ts.mu.Unlock()
	}
}

// scanRuns judges the objects of every type that the runs target again with them.
func (e *Engine) scanRuns(c *connState, runs ...*checkRun) {
	if len(runs) == 0 {
		return
	}
	c.rejudge(runs...)
	for _, ts := range c.typeStates() {
		var ids []string
		for _, run := range runs {
			if c.judges(run, ts.typ) {
				ids = append(ids, run.fc.ID)
			}
		}
		e.requestScan(c, ts.typ, ids...)
	}
}

// scanSchema judges the objects of a type again with the checks that read what its schema changed: the facts, the body.
func (e *Engine) scanSchema(c *connState, typ string, changed schemaChange) {
	var runs []*checkRun
	var ids []string
	for _, run := range c.runsFor(typ) {
		if (changed.body && run.c.NeedsBody()) || (changed.facts && run.facts) {
			runs = append(runs, run)
			ids = append(ids, run.fc.ID)
		}
	}
	if len(runs) == 0 {
		return
	}
	c.rejudge(runs...)
	e.requestScan(c, typ, ids...)
}

// requestScan asks for the objects of a type to be judged again with checks. The checks that are asked for while a scan of the
// type runs join the next one, so a burst of changes is one scan and a type has at most one goroutine.
func (e *Engine) requestScan(c *connState, typ string, ids ...string) {
	e.request(c, typ, false, ids...)
}

// request is requestScan, or with join the scan of checks that joined the type, which leaves out what they have judged
// since. A check that is also asked for without it judges every object.
func (e *Engine) request(c *connState, typ string, join bool, ids ...string) {
	if len(ids) == 0 {
		return
	}
	c.mu.Lock()
	ts := c.types[typ]
	if ts == nil {
		c.mu.Unlock()
		return
	}
	for _, id := range ids {
		if was, waits := ts.pending[id]; !waits || was {
			ts.pending[id] = join
		}
	}
	start := !ts.scanning
	ts.scanning = true
	c.mu.Unlock()
	if !start {
		return
	}
	if !e.enter(c, true) {
		c.mu.Lock()
		ts.scanning = false
		clear(ts.pending)
		c.mu.Unlock()
		return
	}
	go e.scanLoop(c, ts)
}

// scanLoop judges a type again with the checks that are waiting for it, until none is.
func (e *Engine) scanLoop(c *connState, ts *typeState) {
	defer e.scans.Done()
	defer e.leave(c)
	for {
		runs, join := e.takePending(c, ts)
		if runs == nil {
			return
		}
		e.scan(c, ts, runs, join)
	}
}

// takePending returns the runs that wait for a scan of a type, ordered by check id, and clears the wait. It returns nil, and
// ends the scanning, when none is left or the engine is closing.
func (e *Engine) takePending(c *connState, ts *typeState) ([]*checkRun, map[*checkRun]bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for len(ts.pending) > 0 && e.ctx.Err() == nil && !c.closing.Load() {
		var runs []*checkRun
		join := make(map[*checkRun]bool)
		for _, id := range slices.Sorted(maps.Keys(ts.pending)) {
			// The check may have been loaded again, for another type, since it was asked to wait.
			if run := c.runs[id]; run != nil && !run.retired.Load() && c.judges(run, ts.typ) {
				runs = append(runs, run)
				join[run] = ts.pending[id]
			}
		}
		clear(ts.pending)
		if len(runs) > 0 {
			return runs, join
		}
	}
	ts.scanning = false
	clear(ts.pending)
	return nil, nil
}

// scan is one pass over the objects of a type with some checks: the objects are asked of the adapter, and the checks start
// their counts over.
func (e *Engine) scan(c *connState, ts *typeState, runs []*checkRun, join map[*checkRun]bool) {
	// Whatever asked for the scan, no age is judged of a type that is held: its clock checks are asked again when the hold ends.
	if ts.held() {
		runs = slices.DeleteFunc(runs, func(run *checkRun) bool { return e.cadenceOf(run.c) > 0 })
		if len(runs) == 0 {
			return
		}
	}
	p := e.newPass(c, ts, classBackground, modeScan)
	p.scan, p.join, p.covered = runs, join, runs
	ts.mu.Lock()
	p.budgeted = true
	p.allow = PassBudget * uint64(len(ts.table))
	ts.mu.Unlock()
	p.standing(func() {
		for _, run := range runs {
			if !run.retired.Load() && !join[run] {
				e.store.BeginPass(c.conn.ID, ts.typ, run.fc.ID)
			}
		}
	})
	p.prepare(runs)
	visit := func(batch []Subject) bool { return p.run(e.ctx, batch) == nil }
	err := e.ports.Inputs.Subjects(e.ctx, c.conn, ts.typ, visit)
	// A scan judges what the engine holds and resolves nothing by absence, so it reads what is held of a part.
	if parts, ok := e.ports.Inputs.(PartInputs); ok && errors.Is(err, ErrPartial) {
		err = parts.PartSubjects(e.ctx, c.conn, ts.typ, visit)
	}
	if err != nil || e.ctx.Err() != nil || c.closing.Load() {
		return
	}
	p.done()
	p.finish()
}

// cadenceOf is how often a check is judged again for the sake of its clock: its step, but no more often than the floor
// of the engine. It is zero for a check that reads no clock.
func (e *Engine) cadenceOf(c *eval.Check) time.Duration {
	step := c.ClockStep()
	if step <= 0 {
		return 0
	}
	return max(step, e.minStep)
}

// rebuildCadences makes the cadences the distinct steps of the clock checks that run. A step that is new starts at the
// current one. e.mu is held.
func (e *Engine) rebuildCadences(now time.Time) {
	steps := make(map[time.Duration]struct{})
	for _, c := range e.conns {
		c.mu.Lock()
		for _, run := range c.runs {
			if step := e.cadenceOf(run.c); step > 0 {
				steps[step] = struct{}{}
			}
		}
		c.mu.Unlock()
	}
	for step := range e.cadences {
		if _, ok := steps[step]; !ok {
			delete(e.cadences, step)
		}
	}
	for step := range steps {
		if e.cadences[step] == nil {
			last := now.Truncate(step)
			// What starts the clock has just judged: a step that would follow it closer than the floor is left out.
			if last.Add(step).Sub(now) < e.minStep {
				last = last.Add(step)
			}
			e.cadences[step] = &cadence{last: last}
		}
	}
}

// nextDue returns the earliest time something is due: a suppression ends, a clock steps or a hold ends. It is the zero time when nothing
// is. e.mu is held.
func (e *Engine) nextDue() time.Time {
	next := e.expiry
	if !e.release.IsZero() && (next.IsZero() || e.release.Before(next)) {
		next = e.release
	}
	for step, cd := range e.cadences {
		if due := cd.last.Add(step); next.IsZero() || due.Before(next) {
			next = due
		}
	}
	return next
}

// armLocked arms a timer for the earliest time something is due, unless one that is armed fires no later. There is no
// timer while nothing is due, and never one for each subject or each check. e.mu is held.
func (e *Engine) armLocked() {
	next := e.nextDue()
	if e.closed || next.IsZero() {
		return
	}
	for _, armed := range e.armed {
		if !armed.After(next) {
			return
		}
	}
	e.armed = append(e.armed, next)
	fire := e.ports.Clock.After(next.Sub(e.ports.Clock.Now()))
	e.timers.Add(1)
	go e.wait(fire, next)
}

// wait waits for a timer, and then does what is due.
func (e *Engine) wait(fire <-chan time.Time, deadline time.Time) {
	defer e.timers.Done()
	select {
	case <-fire:
		e.due(deadline)
	case <-e.ctx.Done():
	}
}

// due does what the time that a timer was armed for asks: it lifts the suppressions that ended, judges the checks whose
// clock stepped again, and arms the timer for what is next.
func (e *Engine) due(deadline time.Time) {
	// By the wall clock, and by the time now: a timer whose time has long passed slept through it. What the channel sends does not say so everywhere: it is the time
	// now less how late the timer is by its own clock, which on Windows counts the sleep.
	if now := e.ports.Clock.Now(); now.Round(0).Sub(deadline.Round(0)) > sleepGap {
		e.sleptThrough(now, deadline)
	}
	e.mu.Lock()
	if at := slices.IndexFunc(e.armed, deadline.Equal); at >= 0 {
		e.armed = slices.Delete(e.armed, at, at+1)
	}
	e.mu.Unlock()
	if e.ctx.Err() != nil {
		return
	}
	expiry, ahead := e.store.Expire()
	now := e.ports.Clock.Now()
	e.mu.Lock()
	e.expiry = time.Time{}
	if ahead {
		e.expiry = expiry
	}
	var steps []time.Duration
	for _, step := range slices.Sorted(maps.Keys(e.cadences)) {
		if current := now.Truncate(step); current.After(e.cadences[step].last) {
			e.cadences[step].last = current
			steps = append(steps, step)
		}
	}
	released := !e.release.IsZero() && !now.Before(e.release)
	if released {
		e.release = time.Time{}
	}
	e.armLocked()
	e.mu.Unlock()
	if released {
		e.releaseHeld(now)
	}
	for _, step := range steps {
		e.tick(step)
	}
}

// sleptThrough holds the clock checks back from what was held before the machine slept: its age would be judged as if it had stood so all the while. The sources
// notice within sleepSettle that their streams are gone and say so. A type that was listed after the timer's time was listed after waking.
func (e *Engine) sleptThrough(now, deadline time.Time) {
	for _, c := range e.connections() {
		for _, ts := range c.typeStates() {
			ts.mu.Lock()
			if !ts.listedAt.After(deadline) {
				ts.heldUntil = now.Add(sleepSettle)
			}
			ts.mu.Unlock()
		}
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.release = now.Add(sleepSettle)
}

// releaseHeld ends the hold of the types whose source did not say that it lost its place, and judges their ages: a step of a clock that passed while they were held is
// not waited for again.
func (e *Engine) releaseHeld(now time.Time) {
	for _, c := range e.connections() {
		for _, ts := range c.typeStates() {
			if ts.release(now) {
				e.requestScan(c, ts.typ, e.clockChecks(c, ts.typ, 0)...)
			}
		}
	}
}

// listReleased judges the ages of a type whose hold a list has just ended: the list itself judges only what it changed.
func (e *Engine) listReleased(p *pass) {
	if p.woke {
		e.requestScan(p.c, p.ts.typ, e.clockChecks(p.c, p.ts.typ, 0)...)
	}
}

// clockChecks are the ids of the checks of a type that read the clock, with the given step, or with any where it is 0.
func (e *Engine) clockChecks(c *connState, typ string, step time.Duration) []string {
	var ids []string
	for _, run := range c.runsFor(typ) {
		if cadence := e.cadenceOf(run.c); cadence > 0 && (step == 0 || cadence == step) && !run.quarantined.Load() {
			ids = append(ids, run.fc.ID)
		}
	}
	return ids
}

// held says whether the age of what the table of the type holds is not to be judged yet.
func (ts *typeState) held() bool {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	return !ts.heldUntil.IsZero()
}

// release ends a hold that has had its time, unless the source lost its place and has not listed again, and says whether it did.
func (ts *typeState) release(now time.Time) bool {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	if ts.heldUntil.IsZero() || ts.relisting || now.Before(ts.heldUntil) {
		return false
	}
	ts.heldUntil = time.Time{}
	return true
}

// tick judges the objects again with the checks whose clock has a step, on every type they target.
func (e *Engine) tick(step time.Duration) {
	for _, c := range e.connections() {
		for _, ts := range c.typeStates() {
			if ts.held() {
				continue
			}
			e.requestScan(c, ts.typ, e.clockChecks(c, ts.typ, step)...)
		}
	}
}
