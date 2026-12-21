package checks

import (
	"encoding/json"
	"hash/maphash"
	"maps"
	"slices"
	"sync"
	"sync/atomic"

	"cel.dev/cel-go/cel"
	celast "cel.dev/cel-go/common/ast"
	"cel.dev/cel-go/common/operators"
	"cel.dev/cel-go/common/types"

	"github.com/omniviewdev/omniview/backend/pkg/resourcecatalog/celtypes"
)

// anchor is a test of one fact that a predicate cannot pass without: one of the conjuncts of its top level. It is an equality
// with a text, a membership in a list of texts, or the presence of the fact. A subject that fails an anchor is clear, and the
// engine says so without running CEL: the prefilter. The status logic is what it is for: statusRole in ["error", "attention"]
// is false for nearly every object, and costs a lookup and a comparison instead of a run of the program.
type anchor struct {
	fact string
	// values are the texts the fact may have. They are empty for a test of presence.
	values []string
}

// anchorsOf finds the anchors of a predicate. The tests that it reads are the ones that hold for every subject whose facts it
// could answer for: a fact that is a text is compared with the texts, and a fact of another kind, or one that is absent where
// a comparison reads it, is left to CEL, which gives the result (and, for the absent fact, may be unknown).
func anchorsOf(ast *cel.Ast) []anchor {
	var anchors []anchor
	collectAnchors(ast.NativeRep().Expr(), &anchors)
	return anchors
}

// collectAnchors adds the anchors of an expression to the list: the conjuncts of its top level that are tests of one fact.
func collectAnchors(expr celast.Expr, anchors *[]anchor) {
	if expr.Kind() == celast.SelectKind {
		if selected := expr.AsSelect(); selected.IsTestOnly() && isFacts(selected.Operand()) {
			*anchors = append(*anchors, anchor{fact: selected.FieldName(), values: nil})
		}
		return
	}
	if expr.Kind() != celast.CallKind {
		return
	}
	call := expr.AsCall()
	args := call.Args()
	if call.FunctionName() == operators.LogicalAnd {
		for _, arg := range args {
			collectAnchors(arg, anchors)
		}
		return
	}
	if len(args) != binaryOperands {
		return
	}
	var found anchor
	var ok bool
	switch call.FunctionName() {
	case operators.Equals:
		if found, ok = equalityAnchor(args[0], args[1]); !ok {
			found, ok = equalityAnchor(args[1], args[0])
		}
	case operators.In:
		found, ok = membershipAnchor(args[0], args[1])
	}
	if ok {
		*anchors = append(*anchors, found)
	}
}

// isFacts reports whether an expression is self.facts.
func isFacts(expr celast.Expr) bool {
	if expr.Kind() != celast.SelectKind {
		return false
	}
	selected := expr.AsSelect()
	operand := selected.Operand()
	return selected.FieldName() == factsField && operand.Kind() == celast.IdentKind && operand.AsIdent() == selfVar
}

// factOf returns the name of the fact an expression reads by a literal name: self.facts.name or self.facts["name"].
func factOf(expr celast.Expr) (string, bool) {
	if expr.Kind() == celast.SelectKind {
		if selected := expr.AsSelect(); !selected.IsTestOnly() && isFacts(selected.Operand()) {
			return selected.FieldName(), true
		}
		return "", false
	}
	if expr.Kind() != celast.CallKind {
		return "", false
	}
	call := expr.AsCall()
	if args := call.Args(); call.FunctionName() == operators.Index && len(args) == binaryOperands && isFacts(args[0]) {
		return textOf(args[1])
	}
	return "", false
}

// textOf returns the text of a literal that is a text.
func textOf(expr celast.Expr) (string, bool) {
	if expr.Kind() != celast.LiteralKind {
		return "", false
	}
	text, ok := expr.AsLiteral().(types.String)
	return string(text), ok
}

// equalityAnchor reads fact == "text".
func equalityAnchor(fact, literal celast.Expr) (anchor, bool) {
	name, ok := factOf(fact)
	if !ok {
		return anchor{fact: "", values: nil}, false
	}
	text, ok := textOf(literal)
	return anchor{fact: name, values: []string{text}}, ok
}

// membershipAnchor reads fact in ["text", ...].
func membershipAnchor(fact, list celast.Expr) (anchor, bool) {
	name, ok := factOf(fact)
	if !ok || list.Kind() != celast.ListKind {
		return anchor{fact: "", values: nil}, false
	}
	var values []string
	for _, element := range list.AsList().Elements() {
		text, isText := textOf(element)
		if !isText {
			return anchor{fact: "", values: nil}, false
		}
		values = append(values, text)
	}
	return anchor{fact: name, values: values}, len(values) > 0
}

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
	// needFacts says the facts changed: the checks that read facts judge the object again.
	needFacts need = 1 << iota
	// needBody says the body changed: the checks that need the body do.
	needBody
	// needEvery says every check judges the object: it is new to the engine, or its findings are not confirmed.
	needEvery
)

// includes reports whether the run judges an object with this need.
func (n need) includes(run *checkRun) bool {
	return n&needEvery != 0 || (n&needFacts != 0 && run.facts) || (n&needBody != 0 && run.c.needsBody)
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
	c *compiled
	// overrides are the values that a person gave the parameters, from which params are bound.
	overrides map[string]json.RawMessage
	params    map[string]any
	fc        FindingCheck
	// facts says the check reads at least one fact. A check that reads none and not the body gives the same result for
	// every object whatever changes about it, so it is judged when the object is new and when it is scanned.
	facts bool
	// retired says the run was replaced or turned off: a pass that holds it stops using it.
	retired atomic.Bool
	// quarantined says the check does not run on the connection: it broke a budget.
	quarantined atomic.Bool
	// since is the epoch of the connection at which the run was made, or was asked to judge every object again.
	since atomic.Uint32
}

func newCheckRun(c *compiled, overrides map[string]json.RawMessage, params map[string]any, fc FindingCheck) *checkRun {
	run := new(checkRun)
	run.c = c
	run.overrides = overrides
	run.params = params
	run.fc = fc
	run.facts = len(c.reads) > 0
	return run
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
	// env is the CEL declarations of the bodies of the type, and envErr says why there are none. envRead says they were asked
	// for.
	env     *celtypes.Environment
	envErr  error
	envRead bool

	// pending holds the checks that wait for a scan of the type, and scanning says a goroutine will make it. The
	// connection's lock guards both.
	pending  map[string]struct{}
	scanning bool
}

func newTypeState(typ string) *typeState {
	ts := new(typeState)
	ts.typ = typ
	ts.table = make(map[digest]entry)
	ts.pending = make(map[string]struct{})
	return ts
}

// connState is what the engine knows of one connection it watches.
type connState struct {
	conn Connection
	// mu guards what follows. It is held only to read or change it.
	mu       sync.Mutex
	runs     map[string]*checkRun
	byType   map[string][]*checkRun
	types    map[string]*typeState
	patterns []string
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
		if run := c.runs[id]; run.c.matches(c.conn.Provider, typ) {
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

// sameEnvironment reports whether two schema environments declare the same body.
func sameEnvironment(a *celtypes.Environment, aErr error, b *celtypes.Environment, bErr error) bool {
	return envKey(a) == envKey(b) && (aErr == nil) == (bErr == nil)
}

// envKey is the content key of an environment, and the empty text for none.
func envKey(env *celtypes.Environment) string {
	if env == nil {
		return ""
	}
	return env.ContentKey
}
