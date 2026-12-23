package checks_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/checks/memports"
	"github.com/omniviewdev/plugin-sdk/pkg/action"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
)

func TestEngineJudgesWhatTheAdapterFeeds(t *testing.T) {
	inBubble(t, checks.Options{}, func(t *testing.T, r *rig) {
		r.load(t, widgetCheck())
		r.inputs.Replace(connA(), widgetType, object("w1", "failed"), object("w2", "ok"))
		r.observe(t, connA())
		wantLive(t, r, "conn-a", "demo/widget.failed|w1")

		r.inputs.Put(connA(), widgetType, object("w2", "failed"), object("w1", "ok"))
		wantLive(t, r, "conn-a", "demo/widget.failed|w2")

		r.inputs.Remove(connA(), widgetType, "w2")
		wantLive(t, r, "conn-a")
		r.inputs.Put(connA(), widgetType, object("w2", "failed"))
		wantLive(t, r, "conn-a", "demo/widget.failed|w2")

		wantKinds(t, r, "conn-a",
			checks.TransitionOpened,  // w1
			checks.TransitionOpened,  // w2
			checks.TransitionCleared, // w1
			checks.TransitionSubjectGone,
			checks.TransitionReopened,
		)
	})
}

func TestEngineDoesNotJudgeAnObjectThatDidNotChange(t *testing.T) {
	inBubble(t, checks.Options{}, func(t *testing.T, r *rig) {
		r.load(t, widgetCheck())
		list := objects("w", 20, evenFail)
		r.inputs.Replace(connA(), widgetType, list...)
		r.observe(t, connA())
		if got := r.engine.Evaluations(); got != 20 {
			t.Fatalf("evaluations after the first list = %d, want 20", got)
		}

		r.inputs.Put(connA(), widgetType, list[3])
		r.inputs.Replace(connA(), widgetType, list...)
		if got := r.engine.Evaluations(); got != 20 {
			t.Fatalf("evaluations after the same objects again = %d, want 20", got)
		}

		changed := append([]memports.Object(nil), list...)
		changed[3] = object("w-3", "failed")
		r.inputs.Replace(connA(), widgetType, changed...)
		if got := r.engine.Evaluations(); got != 21 {
			t.Fatalf("evaluations after one object changed = %d, want 21", got)
		}
		if coverage := r.engine.Coverage("conn-a"); coverage.Passes != 3 {
			t.Fatalf("passes = %d, want one for each of the three lists", coverage.Passes)
		}
	})
}

// A check judges an object again when what it reads changed: facts for a check that reads facts, the body for a check that
// needs it, and a check that reads neither only when the object is new.
func TestEngineJudgesAgainOnlyWhatTheChangeConcerns(t *testing.T) {
	inBubble(t, checks.Options{}, func(t *testing.T, r *rig) {
		facts, body, neither := widgetCheck(), widgetCheck(), widgetCheck()
		facts.ID = demo + "/a.facts"
		body.ID, body.Needs, body.When = demo+"/b.body", []check.Need{check.NeedBody}, `self.body.state == "bad"`
		neither.ID, neither.When = demo+"/c.neither", "true"
		r.load(t, facts, body, neither)
		first := object("w1", "ok")
		first.Body, first.BodyRevision = bodyOf("good"), "1"
		r.inputs.Put(connA(), widgetType, first)
		r.observe(t, connA())
		base := r.engine.Evaluations()
		if base != 3 {
			t.Fatalf("evaluations for a new object = %d, want 3", base)
		}

		changed := first
		changed.Facts = status("failed")
		r.inputs.Put(connA(), widgetType, changed)
		if got := r.engine.Evaluations() - base; got != 1 {
			t.Fatalf("evaluations after the facts changed = %d, want only the check that reads facts", got)
		}

		changed.Body, changed.BodyRevision = bodyOf("bad"), "2"
		r.inputs.Put(connA(), widgetType, changed)
		if got := r.engine.Evaluations() - base; got != 2 {
			t.Fatalf("evaluations after the body changed = %d, want one more, for the check that needs it", got)
		}
		wantLive(t, r, "conn-a", "demo/a.facts|w1", "demo/b.body|w1", "demo/c.neither|w1")
	})
}

func bodyOf(state string) *resourcev2.Value {
	return &resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{"state": {Kind: "string", String: state}}}
}

func integerSchema() action.SchemaProperty { return action.SchemaProperty{Type: action.SchemaInteger} }

func TestEngineKeepsAFindingStaleAcrossARelistAndSettlesIt(t *testing.T) {
	inBubble(t, checks.Options{}, func(t *testing.T, r *rig) {
		r.load(t, widgetCheck())
		list := objects("w", 6, failAll)
		r.inputs.Replace(connA(), widgetType, list...)
		r.observe(t, connA())
		wantLive(t, r, "conn-a",
			"demo/widget.failed|w-0", "demo/widget.failed|w-1", "demo/widget.failed|w-2",
			"demo/widget.failed|w-3", "demo/widget.failed|w-4", "demo/widget.failed|w-5")

		r.inputs.Reset(connA(), widgetType)
		if coverage := r.engine.Coverage("conn-a"); !coverage.Stale {
			t.Fatal("the connection is not stale after a reset")
		}
		for _, line := range r.live("conn-a") {
			if line[len(line)-len("|stale:relist"):] != "|stale:relist" {
				t.Fatalf("%s is not stale after a reset", line)
			}
		}

		// One object no longer fails, one is gone, one changed to another failure, and three did not change.
		next := append([]memports.Object(nil), list...)
		next[1] = object("w-1", "ok")
		next[2] = object("w-2", "failed")
		next[2].Facts["extra"] = resourcev2.StringFact("more")
		next = append(next[:4], next[5:]...)
		before := r.engine.Evaluations()
		r.inputs.Replace(connA(), widgetType, next...)
		wantLive(t, r, "conn-a",
			"demo/widget.failed|w-0", "demo/widget.failed|w-2", "demo/widget.failed|w-3", "demo/widget.failed|w-5")
		if coverage := r.engine.Coverage("conn-a"); coverage.Stale {
			t.Fatal("the connection is stale after the list that followed the reset")
		}
		// The unchanged objects with a finding are judged again so that the finding is confirmed: five of the six.
		if got := r.engine.Evaluations() - before; got != 5 {
			t.Fatalf("evaluations after the relist = %d, want 5", got)
		}
		wantKinds(t, r, "conn-a",
			checks.TransitionOpened, checks.TransitionOpened, checks.TransitionOpened,
			checks.TransitionOpened, checks.TransitionOpened, checks.TransitionOpened,
			checks.TransitionStale, checks.TransitionStale, checks.TransitionStale,
			checks.TransitionStale, checks.TransitionStale, checks.TransitionStale,
			// The relist resolved what the list no longer names, before it judged the list, and then confirmed what was judged
			// again and fired, and resolved the rest.
			checks.TransitionSubjectGone, checks.TransitionConfirmed, checks.TransitionCleared,
			checks.TransitionConfirmed, checks.TransitionConfirmed, checks.TransitionConfirmed,
		)
	})
}

func TestEngineResolvesOnlyOnACompleteList(t *testing.T) {
	inBubble(t, checks.Options{}, func(t *testing.T, r *rig) {
		r.load(t, widgetCheck())
		r.inputs.Replace(connA(), widgetType, objects("w", 4, failAll)...)
		r.observe(t, connA())
		// A change that names one object says nothing of the others.
		r.inputs.Put(connA(), widgetType, object("w-1", "ok"))
		wantLive(t, r, "conn-a", "demo/widget.failed|w-0", "demo/widget.failed|w-2", "demo/widget.failed|w-3")
		// A list that names two does.
		r.inputs.Replace(connA(), widgetType, object("w-0", "failed"), object("w-3", "failed"))
		wantLive(t, r, "conn-a", "demo/widget.failed|w-0", "demo/widget.failed|w-3")
	})
}

func TestEngineRescansOnlyTheTypesOfACheckThatChanged(t *testing.T) {
	inBubble(t, checks.Options{}, func(t *testing.T, r *rig) {
		r.load(t, widgetCheck(), gadgetCheck())
		r.inputs.Replace(connA(), widgetType, objects("w", 10, failAll)...)
		r.inputs.Replace(connA(), gadgetType, objects("g", 7, failAll)...)
		r.observe(t, connA())
		before := r.engine.Evaluations()

		r.settings.Enable("conn-a", demo+"/gadget.failed", false)
		r.settle()
		if got := r.engine.Evaluations() - before; got != 0 {
			t.Fatalf("evaluations after a check turned off = %d, want 0", got)
		}
		if len(r.live("conn-a")) != 10 {
			t.Fatalf("live findings after the gadget check turned off = %v, want the widgets'", r.live("conn-a"))
		}

		r.settings.Enable("conn-a", demo+"/gadget.failed", true)
		r.settle()
		if got := r.engine.Evaluations() - before; got != 7 {
			t.Fatalf("evaluations after the check turned on = %d, want the 7 gadgets", got)
		}
		if len(r.live("conn-a")) != 17 {
			t.Fatalf("live findings = %d, want 17", len(r.live("conn-a")))
		}
	})
}

func TestEngineRebindsParametersAndSeverityOfACheck(t *testing.T) {
	inBubble(t, checks.Options{}, func(t *testing.T, r *rig) {
		limit := widgetCheck()
		limit.Params = map[string]check.Param{"limit": {Schema: integerSchema(), Default: json.RawMessage(`5`)}}
		limit.When = `self.facts.count > params.limit`
		r.load(t, limit)
		list := make([]memports.Object, 0, 10)
		for i := range 10 {
			o := object("w"+string(rune('0'+i)), "ok")
			o.Facts["count"] = resourcev2.NumberFact(float64(i))
			list = append(list, o)
		}
		r.inputs.Replace(connA(), widgetType, list...)
		r.observe(t, connA())
		if got := len(r.live("conn-a")); got != 4 {
			t.Fatalf("findings with the default limit = %d, want 4", got)
		}

		r.settings.SetParams("conn-a", limit.ID, map[string]json.RawMessage{"limit": json.RawMessage(`7`)})
		r.settle()
		if got := len(r.live("conn-a")); got != 2 {
			t.Fatalf("findings with the limit 7 = %d, want 2", got)
		}

		r.settings.SetSeverity("conn-a", limit.ID, severity.Fatal)
		r.settle()
		for f := range r.engine.Findings(checks.Query{Connection: "conn-a"}).All() {
			if f.Severity != severity.Fatal || f.Declared != severity.Warning {
				t.Fatalf("finding %s has severity %q (declared %q), want fatal over warning", f.Key, f.Severity, f.Declared)
			}
		}
		if kinds := r.kinds("conn-a"); kinds[len(kinds)-1] != checks.TransitionUpdated {
			t.Fatalf("the sink was not told of the change of severity: %v", kinds)
		}
	})
}

func TestEngineWithdrawsWhatAPackNoLongerHas(t *testing.T) {
	inBubble(t, checks.Options{}, func(t *testing.T, r *rig) {
		r.load(t, widgetCheck(), gadgetCheck())
		r.inputs.Replace(connA(), widgetType, objects("w", 3, failAll)...)
		r.inputs.Replace(connA(), gadgetType, objects("g", 2, failAll)...)
		r.observe(t, connA())
		before := r.engine.Evaluations()

		// The same pack again changes nothing.
		r.load(t, widgetCheck(), gadgetCheck())
		if got := r.engine.Evaluations() - before; got != 0 {
			t.Fatalf("evaluations after the same pack again = %d, want 0", got)
		}

		// A new minor version of a check is judged again, and keeps its findings.
		minor := widgetCheck()
		minor.Version = "1.1.0"
		minor.Message = "another sentence"
		r.load(t, minor, gadgetCheck())
		if got := r.engine.Evaluations() - before; got != 3 {
			t.Fatalf("evaluations after a minor version = %d, want the 3 widgets", got)
		}
		for f := range r.engine.Findings(checks.Query{Connection: "conn-a", Check: minor.ID}).All() {
			if f.Message != "another sentence" || f.Version != "1.1.0" || f.Count != 1 {
				t.Fatalf("finding %s = %q %s count %d, want the new sentence and version on the same finding", f.Key, f.Message, f.Version, f.Count)
			}
		}

		// A new major version has other fingerprints: the old findings are withdrawn, and new ones open.
		major := widgetCheck()
		major.Version = "2.0.0"
		r.load(t, major, gadgetCheck())
		wantLive(t, r, "conn-a",
			"demo/gadget.failed|g-0", "demo/gadget.failed|g-1",
			"demo/widget.failed|w-0", "demo/widget.failed|w-1", "demo/widget.failed|w-2")
		withdrawn := 0
		for _, kind := range r.kinds("conn-a") {
			if kind == checks.TransitionWithdrawn {
				withdrawn++
			}
		}
		if withdrawn != 3 {
			t.Fatalf("withdrawn findings = %d, want the 3 of the old major version", withdrawn)
		}

		// A pack without the widget check withdraws its findings, and the engine stops observing the type.
		r.load(t, gadgetCheck())
		wantLive(t, r, "conn-a", "demo/gadget.failed|g-0", "demo/gadget.failed|g-1")
	})
}

func TestEngineKeepsEvidenceOnlyThroughTheRedactor(t *testing.T) {
	inBubble(t, checks.Options{}, func(t *testing.T, r *rig) {
		c := widgetCheck()
		c.Evidence = map[string]string{"status": "self.facts.status", "secret": "self.facts.token"}
		c.Message = "{evidence.status}"
		r.redactor.Withhold("secret")
		r.load(t, c)
		o := object("w1", "failed")
		o.Facts["token"] = resourcev2.StringFact("hunter2")
		r.inputs.Replace(connA(), widgetType, o)
		r.observe(t, connA())
		found := r.engine.Findings(checks.Query{Connection: "conn-a"})
		if found.Len() != 1 {
			t.Fatalf("findings = %d, want 1", found.Len())
		}
		f := found.At(0)
		if f.Message != "failed" {
			t.Fatalf("message = %q, want the evidence value", f.Message)
		}
		secret := evidenceItem(f.Evidence, "secret")
		if secret.Reason != check.ReasonForbidden || len(secret.Value) != 0 {
			t.Fatalf("the withheld value was kept: %+v", secret)
		}
		if got := r.redactor.Asked(); len(got) == 0 {
			t.Fatal("the redactor was not asked")
		}
	})
}

func evidenceItem(items []check.EvidenceItem, name string) check.EvidenceItem {
	for _, item := range items {
		if item.Name == name {
			return item
		}
	}
	return check.EvidenceItem{}
}

func TestEvaluateJudgesOneSubjectNowAndRecordsIt(t *testing.T) {
	inBubble(t, checks.Options{}, func(t *testing.T, r *rig) {
		r.load(t, widgetCheck())
		r.observe(t, connA())
		subject := checks.Subject{
			Connection: "conn-a", Provider: demo, Type: widgetType, Key: "w1", Durable: true, Version: 1,
			Reference: resourcev2.ResourceReference{}, BodyRevision: "", Sensitive: false,
			Facts: factMap{"status": resourcev2.StringFact("failed")}, Body: nil,
		}
		got, err := r.engine.Evaluate(context.Background(), subject)
		if err != nil || len(got) != 1 || got[0].Result.Outcome != check.OutcomeFire {
			t.Fatalf("Evaluate = %+v, %v, want one firing", got, err)
		}
		wantLive(t, r, "conn-a", "demo/widget.failed|w1")
		subject.Connection = "nowhere"
		if _, evalErr := r.engine.Evaluate(context.Background(), subject); !errors.Is(evalErr, checks.ErrNotObserved) {
			t.Fatalf("Evaluate on a connection that is not observed = %v", evalErr)
		}
	})
}

type factMap map[string]resourcev2.FactValue

func (f factMap) Lookup(name string) (resourcev2.FactValue, bool) {
	value, ok := f[name]
	return value, ok
}

func TestEngineForgetsAConnection(t *testing.T) {
	inBubble(t, checks.Options{}, func(t *testing.T, r *rig) {
		r.load(t, widgetCheck())
		r.inputs.Replace(connA(), widgetType, objects("w", 3, failAll)...)
		r.inputs.Replace(connB(), widgetType, objects("w", 2, failAll)...)
		r.observe(t, connA())
		r.observe(t, connB())
		if err := r.engine.Observe(connA()); !errors.Is(err, checks.ErrObserved) {
			t.Fatalf("a second Observe = %v, want ErrObserved", err)
		}
		r.engine.Forget("conn-a")
		r.settle()
		wantLive(t, r, "conn-a")
		wantLive(t, r, "conn-b", "demo/widget.failed|w-0", "demo/widget.failed|w-1")
		// What the adapter feeds a connection that was forgotten is not judged.
		r.inputs.Put(connA(), widgetType, object("w-9", "failed"))
		wantLive(t, r, "conn-a")
	})
}

func TestEngineSettingsThatCannotBeReadKeepTheRunsItHas(t *testing.T) {
	inBubble(t, checks.Options{}, func(t *testing.T, r *rig) {
		r.load(t, widgetCheck())
		r.inputs.Replace(connA(), widgetType, objects("w", 2, failAll)...)
		r.observe(t, connA())
		r.settings.Fail(errors.New("the settings store is gone"))
		r.settings.Touch("")
		r.settle()
		r.inputs.Put(connA(), widgetType, object("w-0", "ok"))
		wantLive(t, r, "conn-a", "demo/widget.failed|w-1")
	})
}

func TestEngineSuppressionsHideAndExpire(t *testing.T) {
	inBubble(t, checks.Options{}, func(t *testing.T, r *rig) {
		r.load(t, widgetCheck())
		r.inputs.Replace(connA(), widgetType, objects("w", 2, failAll)...)
		r.observe(t, connA())
		r.settings.SetSuppressions("conn-a", checks.Suppression{
			ID: "s1", Scope: checks.SuppressBySubject, Subject: "w-0", Reason: checks.SuppressNotApplicable,
			Expires: rigEpoch().Add(time.Hour),
		})
		r.settle()
		wantLive(t, r, "conn-a", "demo/widget.failed|w-0|suppressed", "demo/widget.failed|w-1")
		if r.clock.Timers() != 1 {
			t.Fatalf("armed timers = %d, want the one for the end of the suppression", r.clock.Timers())
		}
		r.clock.Advance(59 * time.Minute)
		r.settle()
		wantLive(t, r, "conn-a", "demo/widget.failed|w-0|suppressed", "demo/widget.failed|w-1")
		r.clock.Advance(time.Minute)
		r.settle()
		wantLive(t, r, "conn-a", "demo/widget.failed|w-0", "demo/widget.failed|w-1")
		if r.clock.Timers() != 0 {
			t.Fatalf("armed timers after the suppression ended = %d, want 0", r.clock.Timers())
		}
	})
}
