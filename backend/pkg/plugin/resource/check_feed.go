package resource

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"sync"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/plugin-sdk/pkg/check/eval"
)

const graphCheckBatch = 64

var errGraphCheckUnlisted = errors.New("the type has no complete listing for checks")

// A population has one ordered stream of source events and initial replays
// (send). A scan borrows one whole version (pass): no scan from before a reset
// can record a verdict after it. Neither barrier is shared by different types.
// mu protects only the row index and its contents, so even a sink or visitor
// can look up the current subject. The lock order is send, pass, mu.
// passLock is the lock that a scan or a judgement holds a population by. It is a channel, so that a caller who gives up
// does not wait for a scan.
type passLock chan struct{}

func (l passLock) Lock()   { l <- struct{}{} }
func (l passLock) Unlock() { <-l }

// LockContext locks unless ctx ends first, and says why it did not.
func (l passLock) LockContext(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case l <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (l passLock) TryLock() bool {
	select {
	case l <- struct{}{}:
		return true
	default:
		return false
	}
}

type checkPopulation struct {
	typ       string
	observers []*checkSubscription // membership guarded by checkFeed.mu
	turn      uint64               // the writer's turn, guarded by send
	detached  bool                 // retired or dropped: no observation joins it, guarded by send
	send      sync.Mutex
	pass      passLock
	mu        sync.RWMutex
	byKey     map[string]int // nil until a full listing, non-nil even for an empty one
	rows      []checks.Subject
	unordered bool
	// part says rows are what the source could list of a type it cannot list whole: they are not the objects of the type.
	part bool
}

// checkWriter is the one writer of a population: what an earlier one writes is dropped. A population lasts as long as
// the host follows its type, whoever observes it.
type checkWriter struct {
	feed       *checkFeed
	connection checks.Connection
	population *checkPopulation
	turn       uint64
	// stands says the writer's follower may still publish.
	stands func() bool
	// bodies says a check on the type reads bodies: no other writer may lend one.
	bodies bool
}

// claim gives the population of a type to one writer, empty: what an earlier writer published is not of this one, and is
// replayed to no observation that joins later.
func (f *checkFeed) claim(connection checks.Connection, typ string, stands func() bool) *checkWriter {
	f.mu.Lock()
	t := f.targets(connection)
	p := t.populations[typ]
	if p == nil {
		p = new(checkPopulation)
		p.typ, p.pass = typ, make(passLock, 1)
		for _, s := range t.observers {
			if s.matches(typ) {
				p.observers = append(p.observers, s)
			}
		}
		t.populations[typ] = p
	}
	f.mu.Unlock()
	p.send.Lock()
	defer p.send.Unlock()
	p.turn++
	f.deliver(p, false, nil, clearPopulation, func(sink checks.InputSink) { sink.Reset(typ) })
	// Nothing is declared of the bodies of a type until its follower has read the schema.
	f.mu.Lock()
	delete(f.bodies[connection], typ)
	f.mu.Unlock()
	return &checkWriter{feed: f, connection: connection, population: p, turn: p.turn, stands: stands, bodies: false}
}

// publish commits all changes together before lending the event to the engine.
// Only a snapshot can start a population. In particular, a delta during a
// relist cannot make even one finding current again.
func (w *checkWriter) publish(whole bool, apply func(*checkPopulation) bool, send func(checks.InputSink)) {
	p := w.population
	p.send.Lock()
	defer p.send.Unlock()
	if p.turn != w.turn {
		return
	}
	w.feed.deliver(p, whole, w.stands, apply, send)
}

// deliver applies a change to a population and tells its observers. stands, when set, is asked after each wait and
// before the effect that follows it: the rows once no scan of the type is in the way, and each observer once it takes
// the delivery. p.send is held.
func (f *checkFeed) deliver(p *checkPopulation, whole bool, stands func() bool, apply func(*checkPopulation) bool, send func(checks.InputSink)) {
	p.pass.Lock()
	p.mu.Lock()
	changed := (stands == nil || stands()) && (whole || p.byKey != nil) && apply(p)
	p.mu.Unlock()
	p.pass.Unlock()
	if !changed {
		return
	}
	f.mu.RLock()
	observers := p.observers
	f.mu.RUnlock()
	// Newest first: an observation that takes over from another mutes it for the type with its first delivery, so that
	// the engine makes one pass of it and not one for each.
	for _, s := range slices.Backward(observers) {
		s.deliver(stands, send)
	}
}

// retire ends the population of a type: what was found on it is stale, and no writer writes it any more.
func (f *checkFeed) retire(connection checks.Connection, typ string) {
	f.mu.Lock()
	t := f.connections[connection]
	if t == nil || t.populations[typ] == nil {
		f.mu.Unlock()
		return
	}
	p := t.populations[typ]
	delete(t.populations, typ)
	f.letGo(connection, t)
	f.mu.Unlock()
	p.send.Lock()
	defer p.send.Unlock()
	p.turn++
	p.detached = true
	f.deliver(p, false, nil, clearPopulation, func(sink checks.InputSink) { sink.Reset(typ) })
}

// drop ends the populations of a connection that the engine forgets, and tells nobody.
func (f *checkFeed) drop(connection checks.Connection) {
	f.mu.Lock()
	t := f.connections[connection]
	if t == nil {
		f.mu.Unlock()
		return
	}
	populations := slices.Collect(maps.Values(t.populations))
	clear(t.populations)
	f.letGo(connection, t)
	f.mu.Unlock()
	for _, p := range populations {
		p.send.Lock()
		p.turn++
		p.detached = true
		p.send.Unlock()
	}
}

// Reject a misrouted or non-facts projection as a whole. Filtering individual
// rows would turn a partial population into apparent removals.
func graphCheckBatchFits(connection checks.Connection, typ string, subjects []checks.Subject, bodies bool) bool {
	for i := range subjects {
		s := &subjects[i]
		if s.Connection != connection.ID || s.Provider != connection.Provider || s.Type != typ || s.Key == "" ||
			!bodies && (s.Body != nil || s.BodyRevision != "") {
			return false
		}
	}
	return true
}

func compareGraphCheckSubjects(a, b checks.Subject) int {
	return strings.Compare(a.Key, b.Key)
}

// The projection supplies immutable fact readers and references. The source
// owns the outer slices, which it can reuse as soon as the call returns.
func (w *checkWriter) snapshot(subjects []checks.Subject) { w.list(subjects, false) }

// partial is snapshot for a type that its source listed only in part.
func (w *checkWriter) partial(subjects []checks.Subject) { w.list(subjects, true) }

func (w *checkWriter) list(subjects []checks.Subject, part bool) {
	typ := w.population.typ
	if !graphCheckBatchFits(w.connection, typ, subjects, w.bodies) {
		w.reset()
		return
	}
	var rows []checks.Subject
	w.publish(true, func(p *checkPopulation) bool {
		p.rows, p.part = slices.Clone(subjects), part
		p.byKey = make(map[string]int, len(subjects))
		p.reindex()
		rows = p.rows
		return true
	}, func(sink checks.InputSink) { deliverList(sink, typ, rows, part) })
}

func deliverList(sink checks.InputSink, typ string, rows []checks.Subject, part bool) {
	if part {
		sink.Partial(typ, rows)
		return
	}
	sink.Snapshot(typ, rows)
}

func (w *checkWriter) upsert(subjects []checks.Subject) {
	if len(subjects) == 0 {
		return
	}
	typ := w.population.typ
	if !graphCheckBatchFits(w.connection, typ, subjects, w.bodies) {
		w.reset()
		return
	}
	w.publish(false, func(p *checkPopulation) bool {
		if !slices.IsSortedFunc(subjects, compareGraphCheckSubjects) {
			subjects = slices.Clone(subjects)
			slices.SortFunc(subjects, compareGraphCheckSubjects)
		}
		for i := range subjects {
			key := subjects[i].Key
			if at, ok := p.byKey[key]; ok {
				p.rows[at] = subjects[i]
			} else {
				p.byKey[key] = len(p.rows)
				p.rows = append(p.rows, subjects[i])
				p.unordered = true
			}
		}
		return true
	}, func(sink checks.InputSink) { sink.Upsert(typ, subjects) })
}

func (w *checkWriter) remove(keys []string) {
	if len(keys) == 0 {
		return
	}
	typ := w.population.typ
	w.publish(false, func(p *checkPopulation) bool {
		var filtered []string
		for i, key := range keys {
			if !p.drop(key) {
				// A removal must refer to a member of this population. Keep the
				// original slice in the usual case that every key was present.
				if filtered == nil {
					filtered = append(make([]string, 0, len(keys)), keys[:i]...)
				}
			} else if filtered != nil {
				filtered = append(filtered, key)
			}
		}
		if filtered != nil {
			keys = filtered
		}
		if !slices.IsSorted(keys) {
			if filtered == nil {
				keys = slices.Clone(keys)
			}
			slices.Sort(keys)
		}
		return len(keys) != 0
	}, func(sink checks.InputSink) { sink.Remove(typ, keys) })
}

func (p *checkPopulation) drop(key string) bool {
	at, ok := p.byKey[key]
	if !ok {
		return false
	}
	delete(p.byKey, key)
	last := len(p.rows) - 1
	if at != last {
		p.rows[at] = p.rows[last]
		p.byKey[p.rows[at].Key] = at
		p.unordered = true
	}
	clear(p.rows[last:])
	p.rows = p.rows[:last]
	return true
}

// describeBody is feed.describeBody for a writer whose turn it still is: one that a successor took over from declares
// nothing over what the successor did.
func (w *checkWriter) describeBody(declared *eval.Body) bool {
	p := w.population
	p.send.Lock()
	defer p.send.Unlock()
	return p.turn == w.turn && w.stands() && w.feed.describeBody(w.connection, p.typ, declared)
}

func (w *checkWriter) reset() {
	typ := w.population.typ
	w.publish(false, clearPopulation, func(sink checks.InputSink) { sink.Reset(typ) })
}

func clearPopulation(p *checkPopulation) bool {
	p.rows, p.byKey, p.unordered = nil, nil, false
	return true
}

// Deltas change the dense index in constant time per member. Restore key order
// only when a scan or replay needs it, not on every insertion and removal.
func (p *checkPopulation) reindex() {
	slices.SortFunc(p.rows, compareGraphCheckSubjects)
	for i := range p.rows {
		p.byKey[p.rows[i].Key] = i
	}
	p.unordered = false
}

// ordered lends the rows while pass or send remains held. The caller holds pass.
func (p *checkPopulation) ordered() ([]checks.Subject, bool) {
	if p.unordered {
		p.mu.Lock()
		p.reindex()
		p.mu.Unlock()
	}
	return p.rows, p.byKey != nil
}

// lookup returns an immutable subject current at the instant of the read, not
// a promise that the engine has finished judging its version. A consumer must
// compare the verdict's version and reference before using it.
func (f *checkFeed) lookup(connection checks.Connection, typ, key string) (checks.Subject, bool) {
	var none checks.Subject
	p := f.population(connection, typ)
	if p == nil {
		return none, false
	}
	p.mu.RLock()
	defer p.mu.RUnlock()
	at, found := p.byKey[key]
	if !found {
		return none, false
	}
	return p.rows[at], true
}

// Subjects lends batches without copying the population. An unavailable source
// is not a successful empty pass: only a complete empty listing is one.
func (f *checkFeed) Subjects(ctx context.Context, connection checks.Connection, typ string, visit func([]checks.Subject) bool) error {
	return f.lend(ctx, connection, typ, false, visit)
}

// PartSubjects implements checks.PartInputs.
func (f *checkFeed) PartSubjects(ctx context.Context, connection checks.Connection, typ string, visit func([]checks.Subject) bool) error {
	return f.lend(ctx, connection, typ, true, visit)
}

func (f *checkFeed) lend(ctx context.Context, connection checks.Connection, typ string, parts bool, visit func([]checks.Subject) bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	p := f.population(connection, typ)
	if p == nil {
		return errGraphCheckUnlisted
	}
	p.pass.Lock()
	defer p.pass.Unlock()
	rows, listed := p.ordered()
	if !listed {
		return errGraphCheckUnlisted
	}
	if p.part && !parts {
		return checks.ErrPartial
	}
	for batch := range slices.Chunk(rows, graphCheckBatch) {
		if err := ctx.Err(); err != nil {
			return err
		}
		if f.population(connection, typ) != p {
			return errGraphCheckUnlisted
		}
		if !visit(batch) {
			break
		}
	}
	return ctx.Err()
}

// describe replaces what the types of a connection declare of their facts, and
// returns the types whose declarations are not the ones they had.
func (f *checkFeed) describe(connection checks.Connection, declared map[string]*eval.Facts) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	held, known := f.declared[connection]
	f.declared[connection] = declared
	if !known {
		return nil
	}
	var changed []string
	for typ, facts := range declared {
		if held[typ].ContentKey() != facts.ContentKey() {
			changed = append(changed, typ)
		}
	}
	slices.Sort(changed)
	return changed
}

func (f *checkFeed) undescribe(connection checks.Connection) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.declared, connection)
	delete(f.bodies, connection)
}

// describeBody replaces what the bodies of a type are declared as, and reports whether the declarations changed.
func (f *checkFeed) describeBody(connection checks.Connection, typ string, declared *eval.Body) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	held := f.bodies[connection][typ]
	if declared == nil {
		delete(f.bodies[connection], typ)
		return held != nil
	}
	if f.bodies[connection] == nil {
		f.bodies[connection] = make(map[string]*eval.Body)
	}
	f.bodies[connection][typ] = declared
	return held == nil || held.ContentKey != declared.ContentKey
}

// redescribed tells the observations of a connection that the schema of a type changed.
func (f *checkFeed) redescribed(connection checks.Connection, typ string) {
	var observers []*checkSubscription
	f.mu.RLock()
	if t := f.connections[connection]; t != nil {
		observers = slices.Clone(t.observers)
	}
	f.mu.RUnlock()
	for _, s := range observers {
		if s.matches(typ) {
			s.deliver(nil, func(sink checks.InputSink) { sink.Schema(typ) })
		}
	}
}

// Schema implements checks.Inputs, from memory.
func (f *checkFeed) Schema(ctx context.Context, connection checks.Connection, typ string) (eval.Env, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	return eval.Env{Facts: f.declared[connection][typ], Body: f.bodies[connection][typ]}, ctx.Err()
}
