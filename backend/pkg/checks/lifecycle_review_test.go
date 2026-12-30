package checks_test

import (
	"context"
	"strconv"
	"testing"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/checks/memports"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
)

func findingOf(t *testing.T, store *checks.Store, key string) *checks.Finding {
	t.Helper()
	for _, state := range []checks.State{"", checks.StateResolved} {
		for f := range store.Findings(checks.Query{State: state}).All() {
			if f.Key == key {
				return f
			}
		}
	}
	t.Fatalf("no finding on %s", key)
	return nil
}

// The bound on what resolved holds before the next verdict: one batch and its single steps end the same.
func TestTheResolvedBoundHoldsWithinABatch(t *testing.T) {
	fx := newStoreFixture(t)
	rule := storeCheck("rule")
	churn(fx, rule, 0, checks.MaxResolved)
	oldest, last := storeSubject(storeConnection, "s-0"), storeSubject(storeConnection, "last")
	fx.store.Apply([]checks.Verdict{fireOn(last, rule, "m")})
	fx.clock.Advance(time.Millisecond)
	fx.store.Apply([]checks.Verdict{clearOn(last, rule), fireOn(oldest, rule, "m")})
	if got := findingOf(t, fx.store, "s-0"); got.Count != 1 {
		t.Fatalf("a finding past the bound reopened: count %d", got.Count)
	}
}

// Retention that ended while nothing ran is applied before the firing is matched.
func TestAFiringDoesNotReopenExpiredHistory(t *testing.T) {
	fx := newStoreFixture(t)
	rule := storeCheck("rule")
	subject := storeSubject(storeConnection, "s")
	fx.store.Apply([]checks.Verdict{fireOn(subject, rule, "m")})
	fx.store.Apply([]checks.Verdict{clearOn(subject, rule)})
	fx.clock.Advance(checks.Retention + time.Second)
	fx.store.Apply([]checks.Verdict{fireOn(subject, rule, "m")})
	if got := findingOf(t, fx.store, "s"); got.Count != 1 || len(got.Transitions) != 1 {
		t.Fatalf("expired history reopened: count %d, %+v", got.Count, got.Transitions)
	}
}

// Writers read the time before they reach the lock: the time of a resolution never runs backwards.
func TestResolutionTimesNeverRunBackwards(t *testing.T) {
	fx := newStoreFixture(t)
	rule := storeCheck("rule")
	first, second := storeSubject(storeConnection, "first"), storeSubject(storeConnection, "second")
	fx.store.Apply([]checks.Verdict{fireOn(first, rule, "m"), fireOn(second, rule, "m")})
	fx.clock.Advance(time.Hour)
	fx.store.Apply([]checks.Verdict{clearOn(first, rule)})
	fx.clock.Advance(-time.Minute)
	fx.store.Apply([]checks.Verdict{clearOn(second, rule)})
	earlier, later := findingOf(t, fx.store, "first").Resolved, findingOf(t, fx.store, "second").Resolved
	if later.Before(earlier) {
		t.Fatalf("resolved %s after %s", later, earlier)
	}
}

// A full list that replaces one failing object by another frees the room of the first before the second asks for it.
func TestAReplacementAtTheBudgetQuarantinesNoCheck(t *testing.T) {
	inBubble(t, checks.Options{PluginFindings: 1}, func(t *testing.T, r *rig) {
		r.load(t, widgetCheck())
		r.inputs.Replace(connA(), widgetType, object("a", "failed"))
		r.observe(t, connA())
		r.inputs.Replace(connA(), widgetType, object("b", "failed"))
		r.settle()
		if stopped := budgetQuarantines(t, r); len(stopped) != 0 {
			t.Fatalf("quarantined %v", stopped)
		}
		if got, want := r.live("conn-a"), demo+"/widget.failed|b"; len(got) != 1 || got[0] != want {
			t.Fatalf("live = %v, want %s", got, want)
		}
	})
}

// duringObserve runs a step after the source has replayed to a new observation and before Observe returns, while the one
// it replaces still hears the source; and it counts the observations that were stopped.
type duringObserve struct {
	// asked is what each observation asked of the source.
	*memports.Inputs
	during func()
	asked  [][]checks.Want
	stops  int
}

func (d *duringObserve) Observe(
	ctx context.Context, connection checks.Connection, wants []checks.Want, sink checks.InputSink,
) (func(), error) {
	d.asked = append(d.asked, wants)
	if !wants[0].Body {
		sink = withoutBodies{sink}
	}
	stop, err := d.Inputs.Observe(ctx, connection, wants, sink)
	if err != nil {
		return nil, err
	}
	if d.during != nil {
		d.during()
		d.during = nil
	}
	return func() {
		d.stops++
		stop()
	}, nil
}

// withoutBodies feeds a sink as a source that reads no body it was not asked for: no object has a body revision.
type withoutBodies struct{ checks.InputSink }

func (w withoutBodies) Snapshot(typ string, subjects []checks.Subject) {
	for i := range subjects {
		subjects[i].BodyRevision, subjects[i].Body = "", nil
	}
	w.InputSink.Snapshot(typ, subjects)
}

func newEngineOver(t *testing.T, inputs checks.Inputs) *checks.Engine {
	t.Helper()
	engine := checks.New(t.Context(), checks.Ports{
		Inputs: inputs, Settings: memports.NewSettings(), Clock: memports.NewClock(rigEpoch()),
		Sink: nil, Redactor: memports.NewRedactor(),
	}, checks.Options{})
	t.Cleanup(func() { _ = engine.Close() })
	return engine
}

func loadInto(t *testing.T, engine *checks.Engine, list ...check.Check) {
	t.Helper()
	if issues := engine.LoadPacks(demo, []check.Pack{{Schema: check.PackSchema, Checks: list}}); len(issues) != 0 {
		t.Fatal(issues)
	}
	engine.Flush()
}

func TestOneObservationDeliversWhileItIsReplaced(t *testing.T) {
	inputs := &duringObserve{Inputs: memports.NewInputs()}
	engine := newEngineOver(t, inputs)
	inputs.Replace(connA(), widgetType, object("w", "failed"))
	inputs.Replace(connA(), gadgetType, object("g", "failed"))
	loadInto(t, engine, widgetCheck())
	if err := engine.Observe(connA()); err != nil {
		t.Fatal(err)
	}
	before := engine.Coverage("conn-a").Passes
	inputs.during = func() { inputs.Replace(connA(), widgetType, object("w2", "failed")) }
	loadInto(t, engine, widgetCheck(), gadgetCheck())
	// The replay of the two types, and the list that came during it, once.
	if got := engine.Coverage("conn-a").Passes - before; got != 3 {
		t.Fatalf("%d passes, want 3", got)
	}
}

// A check that reads the body and joins a followed type is judged once on each object: by the list the new observation
// replays, not again by the scan of the join.
func TestABodyCheckThatJoinsIsJudgedOnce(t *testing.T) {
	const n = 1000
	inputs := &duringObserve{Inputs: memports.NewInputs()}
	engine := newEngineOver(t, inputs)
	list := objects("w", n, failAll)
	for i := range list {
		list[i].BodyRevision = "r1"
	}
	inputs.Replace(connA(), widgetType, list...)
	facts := widgetCheck()
	body := widgetCheck()
	body.ID = demo + "/widget.body"
	body.Needs, body.When = []check.Need{check.NeedBody}, `self.facts.status == "failed"`
	loadInto(t, engine, facts)
	if err := engine.Observe(connA()); err != nil {
		t.Fatal(err)
	}
	before := engine.Evaluations()
	loadInto(t, engine, facts, body)
	if got := engine.Evaluations() - before; got != n {
		t.Fatalf("%d evaluations for %d objects", got, n)
	}
	for _, row := range engine.Coverage("conn-a").Rows {
		if row.Evaluated != n {
			t.Fatalf("%s: %s evaluated, want %d", row.Check, strconv.FormatUint(row.Evaluated, 10), n)
		}
	}
}
