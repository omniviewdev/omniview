package checks

import (
	"maps"
	"slices"

	"github.com/omniviewdev/plugin-sdk/pkg/check"
	"github.com/omniviewdev/plugin-sdk/pkg/check/eval"
)

// The refusals of a check that reads a type that is lent to its plugin. Like the evaluator's, they name no subject.
const (
	refusedSignals = "the check reads signals, which are not lent to its plugin"
	refusedFact    = "the check reads a fact that is not lent to its plugin"
)

// Lender is what an Inputs also is where checks run on a connection that their plugin does not own. Without it every
// check reads every object as it is.
type Lender interface {
	// Loan says how the checks of plugin read the objects of a type of a connection. With reads false they judge none of
	// them. With no loan they read them as they are, and with one as it shapes them. It answers from memory, calls nothing
	// back and takes no lock that is held while the engine is called: the engine asks while it holds its own. A change of
	// an answer is told with [Engine.Relend].
	Loan(connection Connection, plugin, typ string) (loan *Loan, reads bool)
}

// Loan is how a type is read by the checks of a plugin it is lent to. Such a check reads no binding.
type Loan struct {
	// Facts declares the facts that are lent: a check that reads another is refused. Nil refuses every check.
	Facts *eval.Facts
	// Subject is the object as it is lent.
	Subject func(Subject) Subject
}

// Relent is a type of which what the checks of a plugin may read changed.
type Relent struct{ Type, Plugin string }

// lentTo says that the type is lent to plugin, whose checks then read no binding.
func (c *connState) lentTo(plugin, typ string) bool {
	if c.lender == nil {
		return false
	}
	loan, _ := c.lender.Loan(c.conn, plugin, typ)
	return loan != nil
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

// Relend is told after the answers of the Lender changed for a connection: by the time it returns, nothing that the
// checks of a plugin found on a type it was told of is left, live or resolved, since it may hold what is no longer lent.
// What those checks may read now is judged again, as new.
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
		// Also of a check that is turned off now, whose resolved findings are still held.
		e.store.ForgetPluginType(connection, one.Type, one.Plugin)
		for _, run := range c.runsOf(one.Plugin) {
			if run.c.Matches(c.conn.Provider, one.Type) {
				again[one.Type] = append(again[one.Type], run)
			}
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

// lentProgram is what a check of a plugin that the type is lent to has for it: a program over what is lent, or why it
// has none. ts.mu is held.
func (e *Engine) lentProgram(ts *typeState, run *checkRun, loan *Loan) typeProgram {
	refused := func(message string) typeProgram {
		return typeProgram{program: nil, loan: loan, lent: false, unread: false, refused: []check.Issue{{Check: run.fc.ID, Field: "", Message: message, AuthorOnly: false}}}
	}
	switch {
	case run.binds:
		return refused(refusedSignals)
	case loan.Facts == nil:
		return refused(refusedFact)
	}
	e.useLent(ts, loan.Facts)
	p := typeProgram{program: nil, loan: loan, lent: true, unread: false, refused: nil}
	if !run.c.NeedsBody() || ts.envErr == nil {
		p.program, _ = run.c.Program(eval.Env{Facts: loan.Facts, Body: ts.env.Body})
	}
	if p.program != nil {
		return p
	}
	typed, issues := run.c.Program(eval.Env{Facts: loan.Facts, Body: nil})
	if typed != nil {
		return p
	}
	// What the type declares and is not lent is not said to be undeclared.
	if ts.env.Facts != nil {
		if whole, _ := run.c.Program(eval.Env{Facts: ts.env.Facts, Body: nil}); whole != nil {
			return refused(refusedFact)
		}
	}
	p.refused = issues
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
