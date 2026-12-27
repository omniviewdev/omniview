package checks

import (
	"encoding/json"
	"hash/maphash"
	"maps"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/omniviewdev/plugin-sdk/pkg/check/eval"
)

// digest stands for the key of an object in the table of its type: 128 bits from two hashes with seeds of their own, so
// that two keys share one only by a chance that is not worth guarding against. The table keeps this and not the key,
// which is 321 bytes for a pod: with the key a subject cost 415 bytes of the table, and with the digest 63.
type digest [2]uint64

// seeds key the digests of one engine. They are drawn at random, so a digest means nothing outside the engine that made it,
// and nothing in the engine's output depends on one.
type seeds struct {
	a, b maphash.Seed
}

func newSeeds() seeds { return seeds{a: maphash.MakeSeed(), b: maphash.MakeSeed()} }

func (s seeds) key(key string) digest {
	return digest{maphash.String(s.a, key), maphash.String(s.b, key)}
}

// revision is the digest of a body revision. 64 bits are enough: a revision that is missed only means a body that a
// check does not judge again at the next change of its facts.
func (s seeds) revision(revision string) uint64 { return maphash.String(s.a, revision) }

// entry is what the engine keeps of one object: the version of its facts and the digest of the revision of its body that
// the checks last judged, and the number of the list that last named it, which is how a Snapshot finds what it no longer
// names. seen is the epoch of the connection at the last change of the object that was judged: a run made after it has not
// judged the object by a change yet.
type entry struct {
	version uint64
	body    uint64
	gen     uint32
	seen    uint32
}

// need says which of the checks that target an object have to judge it again, from what changed about it.
type need uint8

const (
	// needFacts says the facts changed: the checks that read facts or declare a binding judge the object again.
	needFacts need = 1 << iota
	// needBody says the body changed: the checks that need the body do.
	needBody
	// needEvery says every check judges the object: it is new to the engine, or its findings are not confirmed.
	needEvery
)

// includes reports whether the run judges an object with this need.
func (n need) includes(run *checkRun) bool {
	return n&needEvery != 0 || (n&needFacts != 0 && (run.facts || run.binds)) || (n&needBody != 0 && run.c.NeedsBody())
}

// judges reports whether the run judges an object that a change was last judged for in epoch seen: the change asks for it, or
// the run is newer than that judgment. A scan that lists the objects for a new run skips an object that changed after it was
// listed, and the change is what judges the object with the run then, whatever the change is.
func (n need) judges(run *checkRun, seen uint32) bool {
	return n.includes(run) || run.since.Load() > seen
}

// checkRun is a check as it runs on one connection: the check, the values of its parameters and the severity its findings
// have there. A change of any of them is a new run, and the run that was is retired.
type checkRun struct {
	c *eval.Check
	// overrides are the values that a person gave the parameters, from which params are bound.
	overrides map[string]json.RawMessage
	params    eval.Params
	fc        FindingCheck
	// each says the check judges the elements of a list.
	each bool
	// facts says the check reads at least one fact. A check that reads none, not the body and no binding gives the same
	// result for every object whatever changes about it, so it is judged when the object is new and when it is scanned.
	facts bool
	// binds says the check declares a binding, whose answer is of the object as it is: a new version of it, which may be
	// another object under the key, is judged again although the check reads no fact.
	binds bool
	// retired says the run was replaced or turned off: a pass that holds it stops using it.
	retired atomic.Bool
	// quarantined says the check does not run on the connection: it broke a budget.
	quarantined atomic.Bool
	// since is the epoch of the connection at which the run was made, or was asked to judge every object again.
	since atomic.Uint32
}

func newCheckRun(c *eval.Check, overrides map[string]json.RawMessage, params eval.Params, fc FindingCheck) *checkRun {
	run := new(checkRun)
	run.c = c
	run.overrides = overrides
	run.params = params
	run.fc = fc
	run.facts = len(c.Facts()) > 0
	run.binds = len(c.Data().Bind) > 0
	run.each = c.Data().Each != nil
	return run
}

// names says whether the target of the check is the type itself and no pattern: only then does it judge an object of the
// type that is sensitive.
func (r *checkRun) names(typ string) bool { return r.c.Data().Target.Type == typ }

// refusedBy reports whether the declared facts of a type refuse the check, which then judges none of its objects.
func (r *checkRun) refusedBy(facts *eval.Facts) bool {
	if facts == nil {
		return false
	}
	program, _ := r.c.Program(eval.Env{Facts: facts, Body: nil})
	return program == nil
}

// same reports whether two runs are the one run: the same check, parameters and severity.
func (r *checkRun) same(other *checkRun) bool {
	return r.c == other.c && r.fc == other.fc && maps.EqualFunc(r.overrides, other.overrides, slices.Equal)
}

// typeState is what the engine knows of the objects of one type of one connection.
type typeState struct {
	typ string
	// mu serializes the judgment of the objects of the type and the recording of what it found, so that a result that was
	// worked out from an older state of an object is never recorded after one from a newer. It is held for one turn.
	mu sync.Mutex
	// table holds the entry of every object of the type that a check has judged, by the digest of its key.
	table map[digest]entry
	// gen numbers the Snapshots of the type.
	gen uint32
	// listed says a Snapshot of the type has come in.
	listed bool
	// relisting says the source lost its place and the next Snapshot is the full pass that confirms the findings.
	relisting bool
	// lent are the content keys of the lent facts that programs were compiled over for the type.
	lent []string
	// heldUntil is set where the machine slept: what the table holds is from before, and no check judges its age until a list of the type comes, or, while the source
	// does not say that it lost its place, until this time (see Engine.sleptThrough). listedAt is when the latest list came.
	heldUntil, listedAt time.Time
	// env is what the CEL declarations of the type are made of, and envErr says why there is none. envRead says it was asked
	// for.
	env     eval.Env
	envErr  error
	envRead bool

	// declared and sensitive are what Reads says of the type without waiting for a turn: the facts of env, and whether an
	// object of the type that was judged or listed may hold secrets. told says the port of the bindings has heard of the
	// type as it is (see Engine.announce).
	declared  atomic.Pointer[eval.Facts]
	sensitive atomic.Bool
	told      atomic.Bool

	// detached says the engine no longer holds this state of the type: it was withdrawn, or no check targets it. A pass
	// that still holds it judges and records nothing more of it. A withdrawal sets it while no turn is under way.
	detached atomic.Bool

	// pending holds the checks that wait for a scan of the type, and scanning says a goroutine will make it. A check maps
	// to true when it waits only because it joined the type: what it has judged since then it does not judge again. The
	// connection's lock guards both.
	pending  map[string]bool
	scanning bool
}

func newTypeState(typ string) *typeState {
	ts := new(typeState)
	ts.typ = typ
	ts.table = make(map[digest]entry)
	ts.pending = make(map[string]bool)
	return ts
}

// connState is what the engine knows of one connection it watches.
type connState struct {
	conn Connection
	// mu guards what follows. It is held only to read or change it.
	mu     sync.Mutex
	runs   map[string]*checkRun
	byType map[string][]*checkRun
	types  map[string]*typeState
	wants  []Want
	// lender says which runs may read a type, and is nil where every run reads every type.
	lender Lender
	// epoch counts the times a run was made or asked to judge every object again.
	epoch uint32
	feed  *feed
	stop  func()
	// suppressions are the ones the store was last given.
	suppressions []Suppression

	// turns is held for reading by every turn that judges objects of the connection and records what it found, and for writing
	// by whoever retires or stops a check: a turn that began before the check was stopped has recorded what it found by then,
	// and a turn that begins after it does not judge the check, so a result of a check is never recorded after the check was
	// withdrawn or quarantined.
	turns sync.RWMutex
	// closing says the connection is being forgotten, or the engine closed: what runs for it stops at the end of its turn.
	closing atomic.Bool
	// gone says the connection was forgotten. The engine's lock guards it.
	gone bool
	// work counts what runs on the connection from outside the settings: events and scans.
	work sync.WaitGroup
}

func newConnState(conn Connection) *connState {
	c := new(connState)
	c.conn = conn
	c.runs = make(map[string]*checkRun)
	c.byType = make(map[string][]*checkRun)
	c.types = make(map[string]*typeState)
	return c
}

// runsFor returns the runs of the connection whose check targets a type, ordered by check id. The slice is shared: it is
// never changed, and a change of the runs makes another.
func (c *connState) runsFor(typ string) []*checkRun {
	runs, _ := c.runsAt(typ)
	return runs
}

// runsAt returns the runs of runsFor and the epoch of the connection when it read them. A run that is made after the read has
// a later epoch.
func (c *connState) runsAt(typ string) ([]*checkRun, uint32) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if runs, ok := c.byType[typ]; ok {
		return runs, c.epoch
	}
	var runs []*checkRun
	for _, id := range slices.Sorted(maps.Keys(c.runs)) {
		if run := c.runs[id]; c.judges(run, typ) {
			runs = append(runs, run)
		}
	}
	c.byType[typ] = runs
	return runs, c.epoch
}

// rejudge says the runs have to judge every object again: the objects that a change reaches are judged with them whatever
// the change is, and the scan that is asked for judges the rest.
func (c *connState) rejudge(runs ...*checkRun) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.epoch++
	for _, run := range runs {
		run.since.Store(c.epoch)
	}
}

// detach lets go of the state of a type: what waits for a scan of it is thrown away, and what still holds it judges
// nothing more of it.
func (c *connState) detach(ts *typeState) {
	c.mu.Lock()
	defer c.mu.Unlock()
	ts.detached.Store(true)
	clear(ts.pending)
	delete(c.types, ts.typ)
}

// judges says whether a run judges the objects of a type: its check targets it and, where the check is of another plugin
// than the connection's, the type is lent to it.
func (c *connState) judges(run *checkRun, typ string) bool {
	if !run.c.Matches(c.conn.Provider, typ) {
		return false
	}
	if c.lender == nil {
		return true
	}
	_, reads := c.lender.Loan(c.conn, run.fc.Plugin, typ)
	return reads
}

// typeState returns the state of a type, making it if there is none and create is set.
func (c *connState) typeState(typ string, create bool) *typeState {
	c.mu.Lock()
	defer c.mu.Unlock()
	ts := c.types[typ]
	if ts == nil && create {
		ts = newTypeState(typ)
		c.types[typ] = ts
	}
	return ts
}

// typeStates returns the states of the types the engine has seen, ordered by type.
func (c *connState) typeStates() []*typeState {
	c.mu.Lock()
	defer c.mu.Unlock()
	states := make([]*typeState, 0, len(c.types))
	for _, typ := range slices.Sorted(maps.Keys(c.types)) {
		states = append(states, c.types[typ])
	}
	return states
}

// runsOf returns the runs of the connection whose check belongs to a plugin, or to user, ordered by check id.
func (c *connState) runsOf(plugin string) []*checkRun {
	c.mu.Lock()
	defer c.mu.Unlock()
	var runs []*checkRun
	for _, id := range slices.Sorted(maps.Keys(c.runs)) {
		if run := c.runs[id]; run.fc.Plugin == plugin {
			runs = append(runs, run)
		}
	}
	return runs
}

// run returns the run of a check on the connection, or nil.
func (c *connState) run(checkID string) *checkRun {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.runs[checkID]
}

// envKeys are the content keys of the facts and of the body of an environment, each the empty text for none.
func envKeys(env eval.Env) (string, string) {
	body := ""
	if env.Body != nil {
		body = env.Body.ContentKey
	}
	return env.Facts.ContentKey(), body
}
