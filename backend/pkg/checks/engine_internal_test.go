package checks

import (
	"runtime"
	"testing"
	"time"

	"cel.dev/cel-go/cel"

	"github.com/omniviewdev/plugin-sdk/pkg/check"
	"github.com/omniviewdev/plugin-sdk/pkg/check/eval"
)

// WaitForTimers joins the engine's timer goroutines, which Flush deliberately leaves running.
func (e *Engine) WaitForTimers() { e.timers.Wait() }

// A plugin that loads its pack again gets the checks it had, with the programs they compiled, and only a check that changed is new.
func TestLoadKeepsACheckThatDidNotChange(t *testing.T) {
	lib := newLibrary()
	pack := func(message string) []check.Pack {
		c := widgetCheck()
		c.Message = message
		other := widgetCheck()
		other.ID = testPlugin + "/widget.other"
		return []check.Pack{{Schema: check.PackSchema, Checks: []check.Check{c, other}}}
	}
	if errs := lib.load(testPlugin, pack("one")); len(errs) != 0 {
		t.Fatal(errs)
	}
	first := lib.checks()
	if errs := lib.load(testPlugin, pack("two")); len(errs) != 0 {
		t.Fatal(errs)
	}
	second := lib.checks()
	// The checks are ordered by id: widget.failed, then widget.other.
	if first[0] == second[0] {
		t.Fatal("a check whose message changed is the one that was loaded")
	}
	if first[1] != second[1] {
		t.Fatal("a check that did not change is not the one that was loaded")
	}
}

// The programs a check compiled for a revision of a schema are forgotten when the last type that declares its bodies with it
// lets go.
func TestSchemaRevisionRetiresWhenItsLastTypeLetsGo(t *testing.T) {
	e := New(t.Context(), Ports{Inputs: nil, Settings: nil, Clock: SystemClock(), Sink: nil, Redactor: passthrough{}}, Options{Workers: 1, Turn: 0})
	t.Cleanup(func() { _ = e.Close() })
	c := widgetCheck()
	c.Needs, c.When = []check.Need{check.NeedBody}, `self.body.state == "bad"`
	if errs := e.LoadPacks(testPlugin, []check.Pack{{Schema: check.PackSchema, Checks: []check.Check{c}}}); len(errs) != 0 {
		t.Fatal(errs)
	}
	loaded := e.lib.checks()[0]
	body := &eval.Body{Options: []cel.EnvOption{cel.Variable("resource", cel.DynType)}, ContentKey: "k1"}
	env := eval.Env{Facts: nil, Body: body}
	first, issues := loaded.Program(env)
	if len(issues) != 0 {
		t.Fatal(issues)
	}
	held := func() bool {
		again, _ := loaded.Program(env)
		return again == first
	}
	e.useEnv("k1")
	e.useEnv("k1")
	e.dropEnv("k1")
	if !held() {
		t.Fatal("the programs of a revision were forgotten while a type still declares its bodies with it")
	}
	e.dropEnv("k1")
	if held() {
		t.Fatal("the programs of a revision that no type declares its bodies with are still held")
	}
}

// A turn holds the lock of its connection until it has recorded what it found, and whoever retires a run waits for it, with the
// locks of its own held: a plugin that is turned off waits for every turn that is under way. A run that is retired stops first,
// so that the turn judges no further object with it and the wait is for the evaluation it is in, not for the rest of the turn.
func TestRetireStopsTheRunsBeforeItWaitsForTheTurnsUnderWay(t *testing.T) {
	e := New(t.Context(), Ports{Inputs: nil, Settings: nil, Clock: SystemClock(), Sink: nil, Redactor: passthrough{}}, Options{Workers: 1, Turn: 0})
	t.Cleanup(func() { _ = e.Close() })
	c := newConnState(Connection{ID: "conn", Provider: testPlugin})
	data := widgetCheck()
	run := newCheckRun(load(t, data), nil, eval.Params{}, FindingCheck{Plugin: testPlugin, ID: data.ID})

	c.runs = map[string]*checkRun{data.ID: run}
	c.turns.RLock() // A turn that is under way.
	retired := make(chan struct{})
	go func() {
		defer close(retired)
		e.publish(c, nil)
	}()
	deadline := time.Now().Add(5 * time.Second)
	for !run.retired.Load() {
		if time.Now().After(deadline) {
			c.turns.RUnlock()
			<-retired
			t.Fatal("the run was not stopped while a turn was under way: the turn judges every object it has left with it")
		}
		runtime.Gosched()
	}
	c.turns.RUnlock()
	<-retired
}

// Every load of a pack visits every connection of the engine, and the turns of a plugin's checks on its own connection are the
// whole of what its checks do. A connection that retires nothing does not wait for them.
func TestRetireOfNothingWaitsForNoTurn(t *testing.T) {
	e := New(t.Context(), Ports{Inputs: nil, Settings: nil, Clock: SystemClock(), Sink: nil, Redactor: passthrough{}}, Options{Workers: 1, Turn: 0})
	t.Cleanup(func() { _ = e.Close() })
	c := newConnState(Connection{ID: "conn", Provider: testPlugin})

	c.turns.RLock() // A turn that is under way.
	defer c.turns.RUnlock()
	retired := make(chan struct{})
	go func() {
		defer close(retired)
		e.publish(c, nil)
	}()
	select {
	case <-retired:
	case <-time.After(5 * time.Second):
		t.Fatal("a connection that retires nothing waited for the turn under way")
	}
}

func TestNeedSaysWhichChecksJudgeAgain(t *testing.T) {
	bodyCheck, constantCheck := widgetCheck(), widgetCheck()
	bodyCheck.Needs, bodyCheck.When = []check.Need{check.NeedBody}, `self.body.state == "bad"`
	constantCheck.When = "true"
	facts := newCheckRun(load(t, widgetCheck()), nil, eval.Params{}, FindingCheck{})
	body := newCheckRun(load(t, bodyCheck), nil, eval.Params{}, FindingCheck{})
	neither := newCheckRun(load(t, constantCheck), nil, eval.Params{}, FindingCheck{})
	for _, row := range []struct {
		n                   need
		facts, body, either bool
	}{
		{0, false, false, false},
		{needFacts, true, false, false},
		{needBody, false, true, false},
		{needFacts | needBody, true, true, false},
		{needEvery, true, true, true},
	} {
		if got := row.n.includes(facts); got != row.facts {
			t.Errorf("need %b includes a check that reads facts = %v, want %v", row.n, got, row.facts)
		}
		if got := row.n.includes(body); got != row.body {
			t.Errorf("need %b includes a check that reads the body = %v, want %v", row.n, got, row.body)
		}
		if got := row.n.includes(neither); got != row.either {
			t.Errorf("need %b includes a check that reads neither = %v, want %v", row.n, got, row.either)
		}
	}
}

func TestBreachesCountWithinTheWindowOnly(t *testing.T) {
	log := make(breachLog)
	key := breachKey{connection: "c", check: "x"}
	at := epoch()
	for _, step := range []struct {
		after time.Duration
		n     uint64
		over  bool
	}{
		{0, 1, false},
		{6 * time.Minute, 1, false},
		// The breach at the start is out of the window by now: 6 and 12 are two.
		{12 * time.Minute, 1, false},
		{13 * time.Minute, 1, true},
		// A pass with many stops is no more than the limit.
		{40 * time.Minute, 50, true},
	} {
		if got := log.add(key, step.n, at.Add(step.after)); got != step.over {
			t.Fatalf("after %s: over = %v, want %v", step.after, got, step.over)
		}
	}
	if len(log[key]) != BreachLimit {
		t.Fatalf("breaches kept = %d, want %d", len(log[key]), BreachLimit)
	}
}

// lendsNothing lends a type with no check named: what was lent of it runs no more.
type lendsNothing struct{}

func (lendsNothing) Loan(Connection, string, string) (*Loan, bool) { return new(Loan), true }

// A check that left a type while a pass ran over it gets no row of it back from what the pass skipped.
func TestAPassThatEndsAfterALentCheckLeftCountsNothingSkippedOfIt(t *testing.T) {
	e := New(t.Context(), Ports{Inputs: nil, Settings: nil, Clock: SystemClock(), Sink: nil, Redactor: passthrough{}}, Options{Workers: 1, Turn: 0})
	t.Cleanup(func() { _ = e.Close() })
	c := newConnState(Connection{ID: "conn", Provider: testPlugin})
	c.lender = lendsNothing{}
	data := widgetCheck()
	run := newCheckRun(load(t, data), nil, eval.Params{}, FindingCheck{Plugin: testPlugin, ID: data.ID})
	p := e.newPass(c, newTypeState("widget"), classBackground, modeScan)
	p.budgeted, p.accounts[run] = true, &account{skipped: 3}

	p.finish()

	if rows := e.Coverage("conn").Rows; len(rows) != 0 {
		t.Fatalf("rows of a check that does not run on the type: %+v", rows)
	}
}
