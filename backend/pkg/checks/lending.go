package checks

import (
	"maps"
	"slices"

	"github.com/omniviewdev/plugin-sdk/pkg/check/eval"
)

// What a check reads that no loan lends: such a check of a plugin that a type is lent to never runs on it.
const (
	UnlentSignals = "reads-signals"
	UnlentFact    = "reads-facts"
)

// Lender is what an Inputs also is where checks run on a connection that their plugin does not own. Without it every
// check reads every object as it is.
type Lender interface {
	// Loan says how the checks of plugin read the objects of a type of a connection. With reads false they judge none of
	// them. With no loan they all judge them as they are, and with one those that it names judge them as it shapes them.
	// It answers from memory, calls nothing back and takes no lock that is held while the engine is called: the engine
	// asks while it holds its own. A change of an answer is told with [Engine.Relend].
	Loan(connection Connection, plugin, typ string) (loan *Loan, reads bool)
}

// Loan is how a type is read by the checks of a plugin it is lent to. Such a check reads no binding.
type Loan struct {
	// Facts declares the facts that are lent.
	Facts *eval.Facts
	// Subject is the object as it is lent.
	Subject func(Subject) Subject
	// Checks are the ids of the checks of the plugin that run on the type, ordered. No other judges an object of it.
	Checks []string
}

// Runs says whether a check of the plugin runs on the type.
func (l *Loan) Runs(check string) bool {
	_, found := slices.BinarySearch(l.Checks, check)
	return found
}

// Relent is a type of which what the checks of a plugin read, or which of them run on it, changed.
type Relent struct {
	Type, Plugin string
	// Forget says that what was found may hold what is lent no more.
	Forget bool
}

// Unlent says what a loaded check reads that a loan of these facts does not lend, or is empty.
func (e *Engine) Unlent(checkID string, facts *eval.Facts) string {
	ck := e.lib.find(checkID)
	switch {
	case ck == nil:
		return ""
	case len(ck.Data().Bind) > 0:
		return UnlentSignals
	case facts == nil:
		return UnlentFact
	}
	if program, _ := ck.Program(eval.Env{Facts: facts, Body: nil}); program == nil {
		return UnlentFact
	}
	return ""
}

// loanOf says how a run reads a type, and whether it judges it at all: a run of a plugin that the type is lent to judges
// it only where the loan names its check, and never where it declares a binding.
func (c *connState) loanOf(run *checkRun, typ string) (*Loan, bool) {
	if c.lender == nil {
		return nil, true
	}
	loan, reads := c.lender.Loan(c.conn, run.fc.Plugin, typ)
	return loan, reads && (loan == nil || !run.binds && loan.Runs(run.fc.ID))
}

// Plugins lists the plugins that have a loaded check for a provider, in order.
func (e *Engine) Plugins(provider string) []string {
	owners := make(map[string]struct{})
	for _, ck := range e.lib.checks() {
		if ck.Data().Target.Provider == provider {
			owners[ck.Owner()] = struct{}{}
		}
	}
	return slices.Sorted(maps.Keys(owners))
}

// Relend is told after the answers of the Lender changed for a connection. By the time it returns, no check that runs on
// a type it was told of no more has a live finding or a count of it, and where it is to forget, nothing that the checks
// of the plugin found on the type is left, live or resolved. What runs now is judged again.
func (e *Engine) Relend(connection string, changed []Relent) {
	e.reconcileMu.Lock()
	defer e.reconcileMu.Unlock()
	e.mu.Lock()
	c := e.conns[connection]
	e.mu.Unlock()
	if c == nil || len(changed) == 0 {
		return
	}
	// The turns that are recording what they found end first, and the ones that follow ask the lender again.
	c.turns.Lock()
	c.mu.Lock()
	clear(c.byType)
	c.mu.Unlock()
	again := make(map[string][]*checkRun)
	for _, one := range changed {
		if one.Forget {
			// Also of a check that is turned off now, whose resolved findings are still held.
			e.store.ForgetPluginType(connection, one.Type, one.Plugin)
		}
		for _, run := range c.runsOf(one.Plugin) {
			switch {
			case !run.c.Matches(c.conn.Provider, one.Type):
			case c.judges(run, one.Type):
				again[one.Type] = append(again[one.Type], run)
			default:
				e.store.WithdrawFrom(connection, one.Type, run.fc.ID)
			}
		}
	}
	// What judges a type again has judged nothing of it until its pass ends, also where a change of one object reaches it
	// before the pass begins. A check that has ended its first pass keeps that.
	for _, ts := range c.typeStates() {
		for _, run := range again[ts.typ] {
			e.store.BeginPass(connection, ts.typ, run.fc.ID)
		}
	}
	c.turns.Unlock()
	if len(again) == 0 {
		e.changed(connection)
		return
	}
	for typ, runs := range again {
		c.rejudge(runs...)
		ids := make([]string, len(runs))
		for i, run := range runs {
			ids[i] = run.fc.ID
		}
		e.requestScan(c, typ, ids...)
	}
	// A type that no check read until now was never judged, so a scan finds nothing of it: the observation is made again.
	c.mu.Lock()
	wants := c.wants
	c.wants = nil
	c.mu.Unlock()
	// An adapter that cannot observe keeps the earlier observation, and the next reconcile tries again.
	_ = e.observe(c, wants)
	e.changed(connection)
}

// lentProgram is what a check that runs on a type lent to its plugin has for it: a program over what is lent. ts.mu is
// held.
func (e *Engine) lentProgram(ts *typeState, run *checkRun, loan *Loan) typeProgram {
	e.useLent(ts, loan.Facts)
	p := typeProgram{program: nil, loan: loan, unread: false, refused: nil}
	if !run.c.NeedsBody() || ts.envErr == nil {
		p.program, _ = run.c.Program(eval.Env{Facts: loan.Facts, Body: ts.env.Body})
	}
	return p
}

// useLent holds the programs compiled over the lent facts of a type while its state lives. ts.mu is held.
func (e *Engine) useLent(ts *typeState, facts *eval.Facts) {
	key := facts.ContentKey()
	if slices.Contains(ts.lent, key) {
		return
	}
	ts.lent = append(ts.lent, key)
	e.useEnv(key)
}

// dropLent lets go of them. ts.mu is held.
func (e *Engine) dropLent(ts *typeState) {
	for _, key := range ts.lent {
		e.dropEnv(key)
	}
	ts.lent = nil
}
