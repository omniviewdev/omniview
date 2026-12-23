package resource

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/plugin-sdk/pkg/check/eval"
)

const graphCheckBatch = 64

var errGraphCheckUnlisted = errors.New("the graph source has no complete listing for checks")

// A population has one ordered stream of source events and initial replays
// (send). A scan borrows one whole version (pass): no scan from before a reset
// can record a verdict after it. Neither barrier is shared by different types.
// mu protects only the row index and its contents, so even a sink or visitor
// can look up the current subject. The lock order is send, pass, mu.
type graphCheckPopulation struct {
	typ       string
	observers []*graphCheckSubscription // membership guarded by graphCheckFeed.mu
	send      sync.Mutex
	pass      sync.Mutex
	mu        sync.RWMutex
	byKey     map[string]int // nil until a full listing, non-nil even for an empty one
	rows      []checks.Subject
	unordered bool
}

// publish commits all changes together before lending the event to the engine.
// Only a snapshot can start a population. In particular, a delta during a
// relist cannot make even one finding current again.
func (f *graphCheckFeed) publish(connection checks.Connection, typ string, whole bool, apply func(*graphCheckPopulation) bool, send func(checks.InputSink)) {
	p := f.population(connection, typ, whole)
	if p == nil {
		return
	}
	p.send.Lock()
	defer p.send.Unlock()
	p.pass.Lock()
	p.mu.Lock()
	changed := (whole || p.byKey != nil) && apply(p)
	p.mu.Unlock()
	p.pass.Unlock()
	if !changed {
		return
	}
	f.mu.RLock()
	observers := p.observers
	f.mu.RUnlock()
	for _, s := range observers {
		s.deliver(send)
	}
}

// Reject a misrouted or non-facts projection as a whole. Filtering individual
// rows would turn a partial population into apparent removals.
func graphCheckBatchFits(connection checks.Connection, typ string, subjects []checks.Subject) bool {
	for i := range subjects {
		s := &subjects[i]
		if s.Connection != connection.ID || s.Provider != connection.Provider || s.Type != typ || s.Key == "" || s.Body != nil || s.BodyRevision != "" {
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
func (f *graphCheckFeed) snapshot(connection checks.Connection, typ string, subjects []checks.Subject) {
	if !graphCheckBatchFits(connection, typ, subjects) {
		f.reset(connection, typ)
		return
	}
	var rows []checks.Subject
	f.publish(connection, typ, true, func(p *graphCheckPopulation) bool {
		p.rows = slices.Clone(subjects)
		p.byKey = make(map[string]int, len(subjects))
		p.reindex()
		rows = p.rows
		return true
	}, func(sink checks.InputSink) { sink.Snapshot(typ, rows) })
}

func (f *graphCheckFeed) upsert(connection checks.Connection, typ string, subjects []checks.Subject) {
	if len(subjects) == 0 {
		return
	}
	if !graphCheckBatchFits(connection, typ, subjects) {
		f.reset(connection, typ)
		return
	}
	f.publish(connection, typ, false, func(p *graphCheckPopulation) bool {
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

func (f *graphCheckFeed) remove(connection checks.Connection, typ string, keys []string) {
	if len(keys) == 0 {
		return
	}
	f.publish(connection, typ, false, func(p *graphCheckPopulation) bool {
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

func (p *graphCheckPopulation) drop(key string) bool {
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

func (f *graphCheckFeed) reset(connection checks.Connection, typ string) {
	f.publish(connection, typ, false, func(p *graphCheckPopulation) bool {
		p.rows, p.byKey, p.unordered = nil, nil, false
		return true
	}, func(sink checks.InputSink) { sink.Reset(typ) })
}

// Deltas change the dense index in constant time per member. Restore key order
// only when a scan or replay needs it, not on every insertion and removal.
func (p *graphCheckPopulation) reindex() {
	slices.SortFunc(p.rows, compareGraphCheckSubjects)
	for i := range p.rows {
		p.byKey[p.rows[i].Key] = i
	}
	p.unordered = false
}

// ordered lends the rows while pass or send remains held. The caller holds pass.
func (p *graphCheckPopulation) ordered() ([]checks.Subject, bool) {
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
func (f *graphCheckFeed) lookup(connection checks.Connection, typ, key string) (checks.Subject, bool) {
	var none checks.Subject
	p := f.population(connection, typ, false)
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
func (f *graphCheckFeed) Subjects(ctx context.Context, connection checks.Connection, typ string, visit func([]checks.Subject) bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	p := f.population(connection, typ, false)
	if p == nil {
		return errGraphCheckUnlisted
	}
	p.pass.Lock()
	defer p.pass.Unlock()
	rows, listed := p.ordered()
	if !listed {
		return errGraphCheckUnlisted
	}
	for batch := range slices.Chunk(rows, graphCheckBatch) {
		if err := ctx.Err(); err != nil {
			return err
		}
		if f.population(connection, typ, false) != p {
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
func (f *graphCheckFeed) describe(connection checks.Connection, types []ingestType, of map[string]*eval.Facts) []string {
	declared := make(map[string]*eval.Facts, len(types))
	for i := range types {
		if types[i].checkable() {
			declared[types[i].typ] = of[types[i].typ]
		}
	}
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

func (f *graphCheckFeed) undescribe(connection checks.Connection) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.declared, connection)
}

// redescribed tells the observations of a connection that the schema of a type changed.
func (f *graphCheckFeed) redescribed(connection checks.Connection, typ string) {
	var observers []*graphCheckSubscription
	f.mu.RLock()
	if t := f.connections[connection]; t != nil {
		observers = slices.Clone(t.observers)
	}
	f.mu.RUnlock()
	for _, s := range observers {
		if s.matches(typ) {
			s.deliver(func(sink checks.InputSink) { sink.Schema(typ) })
		}
	}
}

// Schema implements checks.Inputs. The graph feed only supplies facts, so a body
// stays untyped.
func (f *graphCheckFeed) Schema(ctx context.Context, connection checks.Connection, typ string) (eval.Env, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	return eval.Env{Facts: f.declared[connection][typ], Body: nil}, ctx.Err()
}
