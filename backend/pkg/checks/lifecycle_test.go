package checks_test

import (
	"context"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/checks/memports"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
)

// resolvedFindings returns the resolved findings the store holds.
func resolvedFindings(store *checks.Store) []*checks.Finding {
	var out []*checks.Finding
	for f := range store.Findings(checks.Query{State: checks.StateResolved}).All() {
		out = append(out, f)
	}
	return out
}

// churn opens and resolves a finding on each of n subjects of their own, a batch at a time.
func churn(fx *storeFixture, rule checks.FindingCheck, from, n int) {
	for i := from; i < from+n; i += 1000 {
		var fires, clears []checks.Verdict
		for j := i; j < min(i+1000, from+n); j++ {
			subject := storeSubject(storeConnection, "s-"+strconv.Itoa(j))
			fires = append(fires, fireOn(subject, rule, "m"))
			clears = append(clears, clearOn(subject, rule))
		}
		fx.store.Apply(fires)
		fx.clock.Advance(time.Millisecond)
		fx.store.Apply(clears)
	}
}

// Findings that resolved take no room of a plugin's budget: a source that makes and deletes objects without end stops no
// check, and the live findings are still bounded.
func TestResolvedChurnTakesNoRoomOfThePluginBudget(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: 100,000 findings")
	}
	fx := newStoreFixture(t)
	rule := storeCheck("rule")
	churn(fx, rule, 0, 100_000)
	if refused := fx.store.Refused(storeConnection); len(refused) != 0 {
		t.Fatalf("plugins refused room after churn: %v", refused)
	}
	var fires []checks.Verdict
	for i := range checks.MaxPluginFindings + 1 {
		fires = append(fires, fireOn(storeSubject(storeConnection, "live-"+strconv.Itoa(i)), rule, "m"))
	}
	fx.store.Apply(fires)
	if live := fx.store.Findings(checks.Query{}).Len(); live != checks.MaxPluginFindings {
		t.Fatalf("%d live findings, want the budget of %d", live, checks.MaxPluginFindings)
	}
	if refused := fx.store.Refused(storeConnection); !slices.Equal(refused, []string{storePlugin}) {
		t.Fatalf("refused = %v, want the plugin once its live findings fill the budget", refused)
	}
}

// A resolved finding that fires again needs room like a new one.
func TestAReopenAtTheLiveBudgetIsRefused(t *testing.T) {
	fx := newStoreFixture(t)
	rule := storeCheck("rule")
	old := storeSubject(storeConnection, "old")
	fx.apply(fireOn(old, rule, "m"), clearOn(old, rule))
	var fires []checks.Verdict
	for i := range checks.MaxPluginFindings {
		fires = append(fires, fireOn(storeSubject(storeConnection, "live-"+strconv.Itoa(i)), rule, "m"))
	}
	fx.store.Apply(fires)
	fx.apply(fireOn(old, rule, "m"))
	if got := resolvedFindings(fx.store); len(got) != 1 {
		t.Fatalf("%d resolved findings, want the one that had no room to reopen", len(got))
	}
	if refused := fx.store.Refused(storeConnection); !slices.Equal(refused, []string{storePlugin}) {
		t.Fatalf("refused = %v, want the plugin", refused)
	}
}

func TestOnlyTheLatestResolvedFindingsAreKept(t *testing.T) {
	fx := newStoreFixture(t)
	rule := storeCheck("rule")
	first := storeSubject(storeConnection, "first")
	fx.apply(fireOn(first, rule, "m"), clearOn(first, rule))
	fx.clock.Advance(time.Second)
	churn(fx, rule, 0, checks.MaxResolved)
	got := resolvedFindings(fx.store)
	if len(got) != checks.MaxResolved {
		t.Fatalf("%d resolved findings, want %d", len(got), checks.MaxResolved)
	}
	if slices.ContainsFunc(got, func(f *checks.Finding) bool { return f.Key == "first" }) {
		t.Fatal("the oldest resolved finding is still held")
	}
}

// A finding that reopens and resolves again is the latest resolved, not where it first was.
func TestTheOrderOfResolvedFindingsFollowsTheLastResolve(t *testing.T) {
	fx := newStoreFixture(t)
	rule := storeCheck("rule")
	again := storeSubject(storeConnection, "again")
	fx.apply(fireOn(again, rule, "m"), clearOn(again, rule))
	churn(fx, rule, 0, 10)
	for range 3 * checks.MaxResolved {
		fx.apply(fireOn(again, rule, "m"), clearOn(again, rule))
	}
	churn(fx, rule, 10, checks.MaxResolved-1)
	if !slices.ContainsFunc(resolvedFindings(fx.store), func(f *checks.Finding) bool { return f.Key == "again" }) {
		t.Fatal("the finding that resolved last but for the churn was dropped")
	}
}

func TestAResolvedFindingKeepsItsSentenceAndDropsItsEvidence(t *testing.T) {
	fx := newStoreFixture(t)
	rule := storeCheck("rule")
	subject := storeSubject(storeConnection, "one")
	fires := fireOn(subject, rule, "it failed")
	fires.Evaluations[0].Result.Evidence = []check.EvidenceItem{{Name: "status", Value: []byte(`"failed"`)}}
	fx.apply(fires)
	fx.apply(clearOn(subject, rule))
	got := resolvedFindings(fx.store)
	if len(got) != 1 || got[0].Evidence != nil || got[0].Message != "it failed" || len(got[0].Transitions) != 2 {
		t.Fatalf("resolved = %+v, want the sentence and the steps, and no evidence", got)
	}
	// Within retention it reopens with what it was.
	fx.clock.Advance(checks.Retention - time.Second)
	fx.apply(fires)
	reopened := fx.one(t, checks.Query{})
	if reopened.ID != got[0].ID || reopened.Count != 2 || len(reopened.Evidence) != 1 {
		t.Fatalf("reopened = %+v", reopened)
	}
}

// wantsSeen records what each observation asked of the adapter.
type wantsSeen struct {
	*memports.Inputs
	mu    sync.Mutex
	asked [][]checks.Want
}

func (w *wantsSeen) Observe(
	ctx context.Context, connection checks.Connection, wants []checks.Want, sink checks.InputSink,
) (func(), error) {
	w.mu.Lock()
	w.asked = append(w.asked, slices.Clone(wants))
	w.mu.Unlock()
	return w.Inputs.Observe(ctx, connection, wants, sink)
}

func TestACheckThatComesToReadTheBodyObservesAgain(t *testing.T) {
	inputs := &wantsSeen{Inputs: memports.NewInputs()}
	engine := checks.New(t.Context(), checks.Ports{
		Inputs: inputs, Settings: memports.NewSettings(), Clock: memports.NewClock(rigEpoch()),
		Sink: nil, Redactor: memports.NewRedactor(),
	}, checks.Options{})
	t.Cleanup(func() { _ = engine.Close() })
	facts := widgetCheck()
	body := widgetCheck()
	body.ID = demo + "/widget.body"
	body.Needs, body.When = []check.Need{check.NeedBody}, `self.body.state == "bad"`
	load := func(list ...check.Check) {
		t.Helper()
		if issues := engine.LoadPacks(demo, []check.Pack{{Schema: check.PackSchema, Checks: list}}); len(issues) != 0 {
			t.Fatal(issues)
		}
	}
	load(facts)
	if err := engine.Observe(connA()); err != nil {
		t.Fatal(err)
	}
	load(facts, body)
	load(facts, body)
	load(facts)
	want := [][]checks.Want{
		{{Type: widgetType, Body: false}},
		{{Type: widgetType, Body: true}},
		{{Type: widgetType, Body: false}},
	}
	if !slices.EqualFunc(inputs.asked, want, slices.Equal[[]checks.Want]) {
		t.Fatalf("observed %+v, want %+v", inputs.asked, want)
	}
}

// The floor slows how often a clock check is judged again. It changes neither what it reads as now nor what is refused.
func TestTheClockFloorSlowsAClockCheck(t *testing.T) {
	inBubble(t, checks.Options{MinClockStep: time.Minute}, func(t *testing.T, r *rig) {
		c := widgetCheck()
		c.Clock = "1s"
		c.When = `now >= timestamp("2000-01-01T00:00:00Z")`
		c.Evidence = map[string]string{"at": "now"}
		r.load(t, c)
		r.inputs.Put(connA(), widgetType, object("w1", "failed"))
		r.observe(t, connA())
		before := r.engine.Evaluations()
		passes := func(advance time.Duration) uint64 {
			for range int(advance / (500 * time.Millisecond)) {
				r.clock.Advance(500 * time.Millisecond)
				r.settle()
			}
			return r.engine.Evaluations() - before
		}
		if got := passes(59 * time.Second); got != 0 {
			t.Fatalf("%d evaluations before the floor passed", got)
		}
		if got := passes(31500 * time.Millisecond); got != 1 {
			t.Fatalf("%d evaluations in 90 s, want one", got)
		}
		found := r.engine.Findings(checks.Query{Connection: "conn-a"}).At(0)
		if got, want := string(found.Evidence[0].Value), `"`+rigEpoch().Add(time.Minute).Format(time.RFC3339)+`"`; got != want {
			t.Fatalf("now = %s, want %s", got, want)
		}
	})
}

// Objects that come and go past the budget of a plugin quarantine nothing.
func TestAChurningSourceQuarantinesNoCheck(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: more than 20,000 findings")
	}
	inBubble(t, checks.Options{}, func(t *testing.T, r *rig) {
		r.load(t, widgetCheck())
		r.observe(t, connA())
		for round := range 21 {
			prefix := "r" + strconv.Itoa(round)
			list := objects(prefix, 1000, failAll)
			r.inputs.Put(connA(), widgetType, list...)
			keys := make([]string, len(list))
			for i := range list {
				keys[i] = list[i].Key
			}
			r.inputs.Remove(connA(), widgetType, keys...)
		}
		r.settle()
		if stopped := budgetQuarantines(t, r); len(stopped) != 0 {
			t.Fatalf("quarantined %v", stopped)
		}
	})
}
