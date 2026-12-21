package checks

import (
	"encoding/json"
	"runtime"
	"testing"
	"time"

	"cel.dev/cel-go/cel"

	"github.com/omniviewdev/omniview/backend/pkg/resourcecatalog/celtypes"
	"github.com/omniviewdev/plugin-sdk/pkg/action"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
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
	env := &celtypes.Environment{Options: []cel.EnvOption{cel.Variable("resource", cel.DynType)}, ContentKey: "k1", Revision: "r1"}
	if _, errs := loaded.programFor(env); len(errs) != 0 {
		t.Fatal(errs)
	}
	held := func() bool {
		loaded.mu.Lock()
		defer loaded.mu.Unlock()
		_, ok := loaded.programs["k1"]
		return ok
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
	run := newCheckRun(load(t, data), nil, nil, FindingCheck{Plugin: testPlugin, ID: data.ID})

	c.turns.RLock() // A turn that is under way.
	retired := make(chan struct{})
	go func() {
		defer close(retired)
		e.retire(c, plan{retired: []*checkRun{run}})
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
		e.retire(c, plan{})
	}()
	select {
	case <-retired:
	case <-time.After(5 * time.Second):
		t.Fatal("a connection that retires nothing waited for the turn under way")
	}
}

func TestNeedSaysWhichChecksJudgeAgain(t *testing.T) {
	facts := newCheckRun(&compiled{reads: []factSpec{{name: "a", required: true}}}, nil, nil, FindingCheck{})
	body := newCheckRun(&compiled{needsBody: true}, nil, nil, FindingCheck{})
	neither := newCheckRun(&compiled{}, nil, nil, FindingCheck{})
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

// The prefilter says what CEL would: for predicates with anchors and every combination of facts that a subject can have, an
// evaluation that the anchors decide gives the result that the program gives, and it is counted.
func TestPrefilterGivesTheResultOfTheProgram(t *testing.T) {
	rows := []struct {
		predicate string
		anchored  bool
	}{
		{`self.facts.status == "failed"`, true},
		{`"failed" == self.facts.status`, true},
		{`self.facts.status in ["failed", "degraded"]`, true},
		{`has(self.facts.score) && self.facts.score > 50`, true},
		{`self.facts.status == "failed" && self.facts.score > 50`, true},
		{`self.facts.score > 50 && self.facts.status in ["failed"]`, true},
		{`self.facts["status"] == "failed" && has(self.facts.score)`, true},
		{`self.facts.status == "failed" || self.facts.score > 50`, false},
		{`self.facts.status != "failed"`, false},
		{`self.facts.status == params.wanted`, false},
		{`self.facts.status.startsWith("fail") && self.facts.score > 50`, false},
	}
	for _, row := range rows {
		c := widgetCheck()
		c.When = row.predicate
		c.Params = map[string]check.Param{"wanted": {Schema: action.SchemaProperty{Type: action.SchemaString}, Default: json.RawMessage(`"failed"`)}}
		loaded := load(t, c)
		anchors := loaded.anchors
		decided := 0
		for _, f := range factCombinations() {
			with, without := evaluateBoth(t, loaded, anchors, f)
			if with.Outcome != without.Outcome || with.Reason != without.Reason || with.Detail != without.Detail {
				t.Fatalf("%s on %v: the prefilter gives %s/%s, the program %s/%s", row.predicate, f,
					with.Outcome, with.Reason, without.Outcome, without.Reason)
			}
			if with.Cost == 0 && without.Outcome == check.OutcomeClear {
				decided++
			}
		}
		if (len(anchors) > 0) != row.anchored {
			t.Fatalf("%s has anchors %v, want anchored = %v", row.predicate, anchors, row.anchored)
		}
		if row.anchored != (decided > 0) {
			t.Fatalf("%s: %d evaluations were decided without CEL, anchored = %v", row.predicate, decided, row.anchored)
		}
	}
}

// factCombinations is every combination of a status that is a text, another text, a number or absent with a score that is a
// number, another number, a text or absent.
func factCombinations() []facts {
	statuses := []resourcev2.FactValue{resourcev2.StringFact("failed"), resourcev2.StringFact("ok"), resourcev2.NumberFact(3), {}}
	scores := []resourcev2.FactValue{resourcev2.NumberFact(70), resourcev2.NumberFact(10), resourcev2.StringFact("high"), {}}
	var all []facts
	for _, status := range statuses {
		for _, score := range scores {
			f := facts{}
			if status.String != nil || status.Number != nil {
				f["status"] = status
			}
			if score.String != nil || score.Number != nil {
				f["score"] = score
			}
			all = append(all, f)
		}
	}
	return all
}

// evaluateBoth judges a subject with the anchors of a check, and again without them.
func evaluateBoth(t *testing.T, loaded *compiled, anchors []anchor, f facts) (check.Result, check.Result) {
	t.Helper()
	req := request{params: loaded.params.defaults, now: epoch(), fired: nil}
	loaded.anchors = anchors
	with := evaluateWith(t, loaded, widget(f), req).results[0].Result
	loaded.anchors = nil
	without := evaluateWith(t, loaded, widget(f), req).results[0].Result
	return with, without
}
