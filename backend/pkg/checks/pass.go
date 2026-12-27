package checks

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/omniviewdev/plugin-sdk/pkg/check"
	"github.com/omniviewdev/plugin-sdk/pkg/check/eval"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The words of Detail for a check that cannot run on a type, like those of the evaluator: they name nothing of any subject.
const (
	detailRefused = "the type does not declare a fact the check reads"
	detailSchema  = "the schema of the type is not available"
	detailCompile = "the check does not compile against the schema of the type"
)

// errForgotten ends a pass whose connection the engine stopped watching.
var errForgotten = errors.New("the connection is forgotten")

// errWithdrawn ends a pass whose type the engine no longer holds as the pass does.
var errWithdrawn = errors.New("the type was withdrawn")

// mode says what a pass judges, and what it records of the objects.
type mode int

const (
	// modeEvents judges the objects that events name, by what changed about each against the table, and records them in
	// the table.
	modeEvents mode = iota
	// modeScan judges the objects again with the given checks, for a reason that is not their change. An object that an
	// event has not yet brought to the table, or has changed since, is left to that event.
	modeScan
	// modeEvery judges one object with every check, whatever the table says, and records nothing in it.
	modeEvery
	// modeJudge judges one part of one object with the one check given, binds its fixes, and records nothing in the table.
	modeJudge
)

// account is what a pass has found of one check.
type account struct {
	// spent counts the CEL cost units the check has spent on the pass.
	spent uint64
	// skipped counts the objects the check did not judge, because it went over its budget or was quarantined.
	skipped uint64
	// breaches counts the evaluations that a limit stopped.
	breaches uint64
	// exhausted says the check has spent its budget: it judges no more objects of the pass.
	exhausted bool
	// fired says the check fired since the open findings were last counted.
	fired bool
}

// pass is one run of checks over the objects of one type of one connection: the events that name some of them, the whole
// list of a Snapshot, a scan, or one object that is judged on request. It is for one goroutine at a time.
type pass struct {
	e    *Engine
	c    *connState
	ts   *typeState
	cl   class
	mode mode
	// scan holds the checks of a scan, and join the ones of them that are in it only because they joined the type.
	scan []*checkRun
	join map[*checkRun]bool
	// covered holds the checks that a pass over all the objects of the type started with.
	covered []*checkRun
	// budgeted says the pass has a budget of cost units for each check: allow is it. A pass that follows events has
	// none, because a change is held to the limit of an evaluation alone.
	budgeted bool
	allow    uint64
	// now is the time that the checks that read it are judged at.
	now time.Time
	// gen is the number of the list that a Snapshot pass is, and restale holds the objects whose findings it confirms
	// although they did not change, because the source lost its place since.
	gen     uint32
	restale map[digest]struct{}
	// woke says that this list ended the hold that a sleep had put on the type.
	woke     bool
	accounts map[*checkRun]*account
	// out collects what modeEvery and modeJudge found.
	out []eval.Evaluation
	// part is the part that modeJudge judges, nil for a check without parts, and calls are what its fixes would call.
	// stands, when set, is asked in the turn: a pass whose caller no longer stands judges nothing.
	part  *resourcev2.Part
	calls []eval.FixCall
	// lentTo is the plugin of the check that modeJudge judged, where the type is lent to it.
	lentTo string
	stands func() bool
	// capRuns are the checks that fired in the turns since their open findings were last counted.
	capRuns []*checkRun
	// epoch is the epoch of the connection when the turn that is running read the runs.
	epoch uint32
}

func (e *Engine) newPass(c *connState, ts *typeState, cl class, m mode) *pass {
	p := new(pass)
	p.e = e
	p.c = c
	p.ts = ts
	p.cl = cl
	p.mode = m
	p.now = e.ports.Clock.Now()
	p.accounts = make(map[*checkRun]*account)
	return p
}

// run judges subjects in turns. Each turn takes a worker, judges until it has made Options.Turn evaluations, records what
// it found and gives the worker back, so that the other passes get theirs. It stops on the first error.
func (p *pass) run(ctx context.Context, subjects []Subject) error {
	for len(subjects) > 0 {
		if p.c.closing.Load() {
			return errForgotten
		}
		w, err := p.e.sched.acquire(ctx, p.cl, p.c.conn.ID)
		if err != nil {
			return err
		}
		consumed, err := p.turn(ctx, w, subjects)
		p.e.sched.release(w)
		if err != nil {
			return err
		}
		if len(p.capRuns) > 0 {
			for _, run := range p.capRuns {
				p.e.capped(p.c, run)
			}
			p.e.crowded(p.c)
		}
		clear(p.capRuns)
		p.capRuns = p.capRuns[:0]
		subjects = subjects[consumed:]
	}
	return nil
}

// turn judges subjects until it holds a turn's evaluations, or none are left, and returns how many subjects it took. A check
// with Each gives an evaluation for each part of a subject, and each counts: what a turn holds is what the store takes in one
// hold of its lock, whatever the lists of the subjects are. It holds the lock of the type, so that nothing else judges an
// object of the type between the moment it reads the table and the moment it records what it found.
func (p *pass) turn(ctx context.Context, w *worker, subjects []Subject) (int, error) {
	ts := p.ts
	p.c.turns.RLock()
	defer p.c.turns.RUnlock()
	// The objects may have been listed before the type was withdrawn: they are of the type as it was.
	if ts.detached.Load() || p.stands != nil && !p.stands() {
		return 0, errWithdrawn
	}
	ts.mu.Lock()
	defer ts.mu.Unlock()
	first := !ts.envRead
	if first {
		p.e.readSchema(ctx, p.c, ts)
	}
	runs, epoch := p.runsAt()
	p.epoch = epoch
	accts := p.accountsFor(runs)
	w.programs = p.e.programs(p.c, ts, runs, w.programs[:0])
	defer p.release(w)
	// A type that is first seen through a change has had no list or scan to say what it refuses.
	if first {
		p.refuse(runs, w.programs)
	}
	evaluations, consumed := 0, 0
	for consumed < len(subjects) && consumed < p.e.turn && evaluations < p.e.turn && len(w.evals) < p.e.turn {
		count, err := p.subject(ctx, w, &subjects[consumed], runs, accts)
		if err != nil {
			return 0, err
		}
		evaluations += count
		consumed++
	}
	p.e.store.Apply(w.verdicts)
	for i := range w.updates {
		ts.table[w.updates[i].key] = w.updates[i].entry
	}
	p.e.evaluations.Add(uint64(evaluations))
	p.e.prefiltered.Add(w.eval.TakePrefiltered())
	if p.mode == modeEvery || p.mode == modeJudge {
		p.out = append(p.out, w.evals...)
	}
	for i, run := range runs {
		if accts[i].fired {
			accts[i].fired = false
			p.capRuns = append(p.capRuns, run)
		}
	}
	return consumed, nil
}

// standing runs write while the engine still holds the type as the pass does: a withdrawal waits for it, and after one it
// does not run.
func (p *pass) standing(write func()) {
	p.c.turns.RLock()
	defer p.c.turns.RUnlock()
	if !p.ts.detached.Load() {
		write()
	}
}

// release lets go of everything a turn lent the worker, so that the worker keeps no object of the adapter.
func (p *pass) release(w *worker) {
	w.eval.Release()
	clear(w.verdicts)
	clear(w.evals)
	clear(w.programs)
	w.verdicts, w.evals, w.updates = w.verdicts[:0], w.evals[:0], w.updates[:0]
}

// runsAt returns the checks the pass judges with, and the epoch of the connection when it read them.
func (p *pass) runsAt() ([]*checkRun, uint32) {
	if p.mode == modeScan || p.mode == modeJudge {
		return p.scan, 0
	}
	return p.c.runsAt(p.ts.typ)
}

func (p *pass) accountsFor(runs []*checkRun) []*account {
	accts := make([]*account, len(runs))
	for i, run := range runs {
		a := p.accounts[run]
		if a == nil {
			a = new(account)
			p.accounts[run] = a
		}
		accts[i] = a
	}
	return accts
}

// subject judges one object, if the table says a check has something to judge again about it.
func (p *pass) subject(ctx context.Context, w *worker, s *Subject, runs []*checkRun, accts []*account) (int, error) {
	if s.Sensitive && !p.ts.sensitive.Load() {
		p.ts.sensitive.Store(true)
		p.ts.told.Store(false)
	}
	d := p.e.seeds.key(s.Key)
	rev := p.e.seeds.revision(s.BodyRevision)
	held, known := p.ts.table[d]
	n := p.need(s, d, rev, held, known)
	count := 0
	if n != 0 {
		w.eval.Reset(eval.Subject{Source: s, Sensitive: s.Sensitive, Facts: s.Facts, Body: s.Body, Bindings: w.bindings})
		var err error
		if count, err = p.judge(ctx, w, s, n, held.seen, runs, accts); err != nil {
			return count, err
		}
	}
	if p.mode == modeEvents {
		// An object that was judged is current for every run the turn read; one that was not keeps the epoch it had.
		seen := held.seen
		if n != 0 {
			seen = p.epoch
		}
		w.updates = append(w.updates, update{key: d, entry: entry{version: s.Version, body: rev, gen: p.ts.gen, seen: seen}})
	}
	return count, nil
}

// need says what the table asks of the checks for an object, which the table holds as held if it is known.
func (p *pass) need(s *Subject, d digest, rev uint64, held entry, known bool) need {
	if p.mode == modeEvery || p.mode == modeJudge {
		return needEvery
	}
	if p.mode == modeScan {
		if known && held.version == s.Version && held.body == rev {
			return needEvery
		}
		return 0
	}
	var n need
	switch {
	case !known:
		return needEvery
	case held.version != s.Version:
		n |= needFacts
	}
	if held.body != rev {
		n |= needBody
	}
	if _, stale := p.restale[d]; stale {
		n |= needEvery
	}
	return n
}

// judge judges one object with the checks that the need includes. w.eval holds the object as it is.
func (p *pass) judge(ctx context.Context, w *worker, s *Subject, n need, seen uint32, runs []*checkRun, accts []*account) (int, error) {
	count := 0
	// bound is what w.eval holds, and view what is lent of the object to the plugin lentTo.
	bound, view, lentTo := s, (*Subject)(nil), ""
	for i, run := range runs {
		// A check that the facts of the type refuse judges none of its objects: the coverage says so once.
		if run.retired.Load() || !n.judges(run, seen) || w.programs[i].unread || len(w.programs[i].refused) > 0 {
			continue
		}
		// A sensitive object is judged only by a check that names its type, whatever made the engine hold it.
		if s.Sensitive && !run.names(s.Type) {
			continue
		}
		// A check that joined has judged what an event or a list brought to it since it did.
		if p.join[run] && run.since.Load() <= seen {
			continue
		}
		a := accts[i]
		if run.quarantined.Load() || a.exhausted {
			a.skipped++
			continue
		}
		of := s
		if w.programs[i].loan != nil {
			if view == nil || lentTo != run.fc.Plugin {
				lent := w.programs[i].loan.Subject(*s)
				view, lentTo = &lent, run.fc.Plugin
			}
			of = view
		}
		if of != bound {
			w.eval.Reset(eval.Subject{Source: of, Sensitive: of.Sensitive, Facts: of.Facts, Body: of.Body, Bindings: w.bindings})
			bound = of
		}
		start := len(w.evals)
		var spent uint64
		if prog := w.programs[i].program; prog == nil {
			w.evals = append(w.evals, p.unavailable(run))
		} else {
			var err error
			request := eval.Request{Params: run.params, Now: p.now, Fired: p.fired(s, run)}
			if p.mode == modeJudge {
				var offer eval.Offer
				if offer, err = w.eval.Offer(ctx, prog, request, p.part); err == nil {
					w.evals, spent = append(w.evals, offer.Evaluation), offer.Evaluation.Result.Cost
					// What a check of another plugin would call is bound from what is lent; the host says whether it may run.
					p.calls = offer.Calls
					if w.programs[i].loan != nil {
						p.lentTo = run.fc.Plugin
					}
				}
			} else {
				w.evals, spent, err = w.eval.Evaluate(ctx, prog, request, w.evals)
			}
			if err != nil {
				return count, err
			}
		}
		count++
		evals := w.evals[start:len(w.evals):len(w.evals)]
		w.verdicts = append(w.verdicts, Verdict{Subject: of, Check: run.fc, Evaluations: evals, OnePart: p.mode == modeJudge && p.part != nil})
		p.record(a, evals, spent)
	}
	return count, nil
}

// fired returns the parts of the subject that the check has a live finding on, for a check that has parts.
func (p *pass) fired(s *Subject, run *checkRun) []resourcev2.Part {
	if !run.each {
		return nil
	}
	parts := p.e.store.Parts(p.c.conn.ID, s.Key, run.fc.ID)
	// The part that is judged is named although its finding is resolved: one that left the list is then judged clear.
	if p.mode == modeJudge && !slices.ContainsFunc(parts, func(part resourcev2.Part) bool { return comparePart(part, *p.part) == 0 }) {
		parts = append(parts, *p.part)
	}
	return parts
}

// unavailable is the evaluation of a check that has no program for the type: its schema is not available, or the check does
// not compile against it.
func (p *pass) unavailable(run *checkRun) eval.Evaluation {
	result := check.Result{
		Outcome: check.OutcomeUnknown, Reason: check.ReasonInvalid, Detail: detailCompile, Message: "", Evidence: nil,
		Reasons: nil, Cost: 0,
	}
	if p.ts.envErr != nil && run.c.NeedsBody() {
		result.Reason, result.Detail = check.ReasonUnavailable, detailSchema
	}
	return eval.Evaluation{Check: run.fc.ID, Part: nil, Result: result}
}

// record counts an evaluation against the check's account, and stops the check when it has spent its budget.
func (p *pass) record(a *account, evals []eval.Evaluation, spent uint64) {
	a.spent += spent
	if p.budgeted && a.spent > p.allow {
		a.exhausted = true
	}
	for i := range evals {
		switch result := &evals[i].Result; {
		case result.Outcome == check.OutcomeFire:
			a.fired = true
		case result.Outcome == check.OutcomeUnknown && result.Reason == check.ReasonOverBudget:
			a.breaches++
		}
	}
}

// finish tells the store what the pass skipped and the engine what it found of the checks' budgets, in the order of the
// check ids.
func (p *pass) finish() {
	runs := make([]*checkRun, 0, len(p.accounts))
	for run := range p.accounts {
		runs = append(runs, run)
	}
	slices.SortFunc(runs, func(a, b *checkRun) int { return strings.Compare(a.fc.ID, b.fc.ID) })
	for _, run := range runs {
		a := p.accounts[run]
		if p.budgeted && a.skipped > 0 && !run.retired.Load() {
			p.standing(func() {
				// Which checks run on the type may have changed since the pass judged.
				if p.c.judges(run, p.ts.typ) {
					p.e.store.Skipped(p.c.conn.ID, p.ts.typ, run.fc.ID, a.skipped)
				}
			})
		}
		// A pass that ended over its budget is a breach, and so is each evaluation the limit stopped: a stop that took
		// the budget with it is one breach, not two.
		breaches := a.breaches
		if a.exhausted && breaches == 0 {
			breaches = 1
		}
		// A judgement that was asked for counts no breach: asking again and again is not the check's doing.
		if p.mode != modeJudge {
			p.e.breached(p.c, run, breaches)
		}
	}
	p.e.announce(p.c, p.ts)
}
