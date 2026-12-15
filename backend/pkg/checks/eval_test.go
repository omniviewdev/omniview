package checks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/celprofile"
	"github.com/omniviewdev/plugin-sdk/pkg/action"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func TestEvaluateFireClearAndAbsent(t *testing.T) {
	c := load(t, widgetCheck())

	fired := evaluate(t, c, widget(facts{"status": text("failed")}))
	if fired.Outcome != check.OutcomeFire || fired.Reason != "" || fired.Detail != "" {
		t.Fatalf("a failed widget: %+v, want fire", fired)
	}
	if fired.Cost == 0 {
		t.Fatal("an evaluation reports the CEL cost it spent")
	}

	cleared := evaluate(t, c, widget(facts{"status": text("running")}))
	if cleared.Outcome != check.OutcomeClear || cleared.Message != "" {
		t.Fatalf("a running widget: %+v, want clear", cleared)
	}

	// A fact the predicate reads and the subject lacks is unknown, never a clear.
	wantUnknown(t, evaluate(t, c, widget(facts{})), check.ReasonMissing)
	if got := evaluate(t, c, widget(nil)); got.Reason != check.ReasonMissing || got.Detail != "the fact status is absent" {
		t.Fatalf("a subject without facts: %+v", got)
	}
}

func TestEveryKindOfFact(t *testing.T) {
	data := widgetCheck()
	data.When = `self.facts.tags.exists(t, t == "prod") && self.facts.labels["app"] == "web" && self.facts.paused && self.facts.restarts > 2`
	c := load(t, data)
	subject := widget(facts{
		"tags":     resourcev2.StringsFact([]string{"dev", "prod"}),
		"labels":   resourcev2.StringMapFact(map[string]string{"app": "web"}),
		"paused":   resourcev2.BoolFact(true),
		"restarts": resourcev2.NumberFact(3),
	})
	if got := evaluate(t, c, subject); got.Outcome != check.OutcomeFire {
		t.Fatalf("result = %+v, want fire", got)
	}
	// A value that has no kind is not a fact.
	subject.Facts = facts{"tags": {}, "labels": {}, "paused": {}, "restarts": {}}
	wantUnknown(t, evaluate(t, c, subject), check.ReasonMissing)
}

// The type provider of a check adds the types of self and params to the one of
// the schema, and must leave what the standard library needs of a provider alone.
func TestTheStandardLibraryWorksUnderTheTypeProvider(t *testing.T) {
	subject := widget(facts{
		"status": text("failed"),
		"n":      resourcev2.NumberFact(3),
		"tags":   resourcev2.StringsFact([]string{"a", "b"}),
		"labels": resourcev2.StringMapFact(map[string]string{"app": "web"}),
	})
	for _, when := range []string{
		`type(self.facts.status) == string`,
		`type(self.facts.n) == double && type(self.facts.tags) == list`,
		`int(self.facts.n) == 3 && string(self.facts.n) == "3"`,
		`self.facts.tags.map(t, t + "x") == ["ax", "bx"]`,
		`self.facts.tags.filter(t, t > "a") == ["b"]`,
		`self.facts.status.matches("^fail") && self.facts.status.endsWith("ed")`,
		`size(self.facts.labels) == 1 && "app" in self.facts.labels`,
		`duration("1h") > duration("30m") && timestamp("2026-01-01T00:00:00Z") < timestamp("2027-01-01T00:00:00Z")`,
		`[1, 2, 3].exists_one(x, x > 2) && {"a": 1}["a"] == 1`,
		`has(self.facts.labels.app) && !has(self.facts.labels.tier)`,
		`self.facts.n == 3 && 3 == self.facts.n && self.facts.n > 2u`,
		`self.facts.status in ["failed", "error"] ? true : false`,
	} {
		data := widgetCheck()
		data.When = when
		if got := evaluate(t, load(t, data), subject); got.Outcome != check.OutcomeFire {
			t.Errorf("%s = %+v, want fire", when, got)
		}
	}
}

func TestHasIsHowACheckHandlesAbsence(t *testing.T) {
	data := widgetCheck()
	data.When = `has(self.facts.reason) && self.facts.reason == "OOMKilled"`
	c := load(t, data)
	if got := evaluate(t, c, widget(facts{})); got.Outcome != check.OutcomeClear {
		t.Fatalf("a check that tests for presence handles an absent fact: %+v", got)
	}
	if got := evaluate(t, c, widget(facts{"reason": text("OOMKilled")})); got.Outcome != check.OutcomeFire {
		t.Fatalf("present: %+v", got)
	}
	if got := evaluate(t, c, widget(facts{"reason": text("Completed")})); got.Outcome != check.OutcomeClear {
		t.Fatalf("other: %+v", got)
	}

	// The in operator against a literal name is the same test.
	data.When = `"reason" in self.facts && self.facts["reason"] == "OOMKilled"`
	c = load(t, data)
	if got := evaluate(t, c, widget(facts{})); got.Outcome != check.OutcomeClear {
		t.Fatalf("in: %+v", got)
	}
	if got := evaluate(t, c, widget(facts{"reason": text("OOMKilled")})); got.Outcome != check.OutcomeFire {
		t.Fatalf("in, present: %+v", got)
	}

	// A fact that is tested in one place and read in another is not required, and
	// a read that CEL reaches for an absent fact is unknown, and says missing.
	data.When = `has(self.facts.reason) || self.facts.reason == "x"`
	c = load(t, data)
	got := evaluate(t, c, widget(facts{}))
	wantUnknown(t, got, check.ReasonMissing)
	if got.Detail != detailAbsent {
		t.Fatalf("detail = %q", got.Detail)
	}

	// A fact that only the evidence reads is not required of the predicate.
	data = widgetCheck()
	data.Evidence = map[string]string{"owner": "self.facts.owner"}
	c = load(t, data)
	fired := evaluate(t, c, widget(facts{"status": text("failed")}))
	if fired.Outcome != check.OutcomeFire || len(fired.Evidence) != 1 || fired.Evidence[0].Reason != check.ReasonMissing {
		t.Fatalf("result = %+v", fired)
	}
}

func TestEveryReasonForUnknown(t *testing.T) {
	bodyCheck := func(when string) check.Check {
		data := widgetCheck()
		data.Needs = []check.Need{check.NeedBody}
		data.When = when
		return data
	}
	bodyOf := func(subject Subject) Subject {
		return withBody(subject, vObject(map[string]resourcev2.Value{"spec": vObject(map[string]resourcev2.Value{"replicas": vInt(0)})}))
	}
	heavy := `self.facts.names.all(a, self.facts.names.all(b, self.facts.names.all(c, a + b + c != "")))`
	names := make([]string, 40)
	for i := range names {
		names[i] = "n"
	}
	tests := []struct {
		name    string
		data    check.Check
		subject Subject
		reason  check.Reason
	}{
		{"an absent fact", widgetCheck(), widget(facts{}), check.ReasonMissing},
		{"a field of the body that is absent", bodyCheck(`self.body.spec.nodeName == ""`), bodyOf(widget(nil)), check.ReasonMissing},
		{"a subject without a body", bodyCheck(`self.body.spec.replicas == 0`), widget(nil), check.ReasonMissing},
		{"a sensitive type", bodyCheck(`self.body.spec.replicas == 0`), func() Subject {
			s := bodyOf(widget(nil))
			s.Sensitive = true
			return s
		}(), check.ReasonForbidden},
		{"work that passes the cost limit", func() check.Check {
			data := widgetCheck()
			data.When = heavy
			return data
		}(), widget(facts{"names": resourcev2.StringsFact(names)}), check.ReasonOverBudget},
		{"a body that cannot be read", bodyCheck(`self.body.spec.replicas == 0`), func() Subject {
			s := widget(nil)
			s.Body = func(context.Context) (resourcev2.Value, error) {
				return resourcev2.Value{}, errors.New("the connection dropped")
			}
			return s
		}(), check.ReasonUnavailable},
		{"a body that holds a value CEL cannot read", bodyCheck(`self.body.spec.replicas == 0`), withBody(widget(nil), resourcev2.Value{Kind: "bogus"}), check.ReasonInvalid},
		{"a result that is not Boolean", func() check.Check {
			data := widgetCheck()
			data.When = `dyn(self.facts.status)`
			return data
		}(), widget(facts{"status": text("failed")}), check.ReasonInvalid},
		{"an expression that fails on the data", func() check.Check {
			data := widgetCheck()
			data.When = `10 / int(self.facts.zero) > 1`
			return data
		}(), widget(facts{"zero": resourcev2.NumberFact(0)}), check.ReasonInvalid},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := evaluate(t, load(t, test.data), test.subject)
			wantUnknown(t, got, test.reason)
		})
	}
}

func TestDetailsNeverCarryTheData(t *testing.T) {
	data := widgetCheck()
	data.When = `int(self.facts.status) > 1`
	got := evaluate(t, load(t, data), widget(facts{"status": text("secret-token-value")}))
	wantUnknown(t, got, check.ReasonInvalid)
	if strings.Contains(got.Detail, "secret") {
		t.Fatalf("detail %q holds data of the subject", got.Detail)
	}
}

func TestACanceledContextStopsTheEvaluation(t *testing.T) {
	c := load(t, widgetCheck())
	p, _ := c.programFor(nil)
	b := newBinding(passthrough{})
	b.reset(widget(facts{"status": text("failed")}))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	out, _, err := b.evaluate(ctx, p, request{params: nil, now: epoch(), fired: nil}, nil)
	if !errors.Is(err, context.Canceled) || len(out) != 0 {
		t.Fatalf("evaluate = %v, %v", out, err)
	}
}

func TestParamsAndOverrides(t *testing.T) {
	data := widgetCheck()
	data.Params = map[string]check.Param{"limit": integerParam()}
	data.When = `self.facts.restarts > params.limit`
	c := load(t, data)
	subject := widget(facts{"restarts": resourcev2.NumberFact(5)})

	if got := evaluate(t, c, subject); got.Outcome != check.OutcomeFire {
		t.Fatalf("with the default of 3: %+v", got)
	}
	values, err := c.params.bind(map[string]json.RawMessage{"limit": json.RawMessage("10")})
	if err != nil {
		t.Fatal(err)
	}
	got := evaluateWith(t, c, subject, request{params: values, now: epoch(), fired: nil})
	if got.results[0].Result.Outcome != check.OutcomeClear {
		t.Fatalf("with an override of 10: %+v", got.results)
	}
	// The override did not change the defaults that other connections share.
	if got := evaluate(t, c, subject); got.Outcome != check.OutcomeFire {
		t.Fatalf("the defaults changed: %+v", got)
	}

	for _, test := range []struct {
		name      string
		overrides map[string]json.RawMessage
		want      string
	}{
		{"a value of the wrong type", map[string]json.RawMessage{"limit": json.RawMessage(`"ten"`)}, "the value of limit"},
		{"a value below the minimum", map[string]json.RawMessage{"limit": json.RawMessage("0")}, "the value of limit"},
		{"a value that is not JSON", map[string]json.RawMessage{"limit": json.RawMessage("1,")}, "the value of limit"},
		{"an override with no value", map[string]json.RawMessage{"limit": nil}, "the value of limit"},
		{"a parameter the check does not have", map[string]json.RawMessage{"other": json.RawMessage("1")}, "the value of other: the check has no such parameter"},
	} {
		if _, bindErr := c.params.bind(test.overrides); bindErr == nil || !strings.Contains(bindErr.Error(), test.want) {
			t.Errorf("%s: err = %v, want it to contain %q", test.name, bindErr, test.want)
		}
	}
}

func TestParamsOfEveryType(t *testing.T) {
	data := widgetCheck()
	data.Params = map[string]check.Param{
		"name":    {Schema: action.SchemaProperty{Type: action.SchemaString, Enum: []string{"a", "b"}}, Default: json.RawMessage(`"a"`)},
		"ratio":   {Schema: action.SchemaProperty{Type: action.SchemaNumber}, Default: json.RawMessage("0.5")},
		"strict":  {Schema: action.SchemaProperty{Type: action.SchemaBoolean}, Default: json.RawMessage("true")},
		"allowed": {Schema: action.SchemaProperty{Type: action.SchemaArray, Items: &action.SchemaProperty{Type: action.SchemaString}}, Default: json.RawMessage(`["x","y"]`)},
		"sizes":   {Schema: action.SchemaProperty{Type: action.SchemaArray}, Default: json.RawMessage(`[1, 2.5]`)},
		"limits":  {Schema: action.SchemaProperty{Type: action.SchemaObject, Properties: map[string]action.SchemaProperty{"cpu": {Type: action.SchemaInteger}}}, Default: json.RawMessage(`{"cpu": 2, "other": "x"}`)},
		"unset":   {Schema: action.SchemaProperty{Type: action.SchemaString}, Default: nil},
	}
	data.When = `params.name == "a" && params.ratio < 1.0 && params.strict && params.allowed.exists(a, a == self.facts.status) && ` +
		`params.sizes[1] == 2.5 && params.limits.cpu == 2 && params.limits.other == "x"`
	c := load(t, data)
	if got := evaluate(t, c, widget(facts{"status": text("y")})); got.Outcome != check.OutcomeFire {
		t.Fatalf("result = %+v, want fire", got)
	}
	// A parameter with neither a default nor an override has no value, and a check
	// that reads it is unknown, and says it is missing.
	data.When = `params.unset == "x"`
	wantUnknown(t, evaluate(t, load(t, data), widget(nil)), check.ReasonMissing)
}

func TestClockRoundsDownToItsStep(t *testing.T) {
	data := widgetCheck()
	data.Clock = "1m"
	data.When = "true"
	data.Evidence = map[string]string{"at": "now"}
	c := load(t, data)
	at := func(now time.Time) string {
		t.Helper()
		got := evaluateWith(t, c, widget(nil), request{params: c.params.defaults, now: now, fired: nil})
		return string(got.results[0].Result.Evidence[0].Value)
	}
	if got := at(epoch()); got != `"2026-12-14T10:07:00Z"` {
		t.Fatalf("at 10:07:31 now = %s", got)
	}
	if at(epoch().Add(28*time.Second)) != at(epoch()) {
		t.Fatal("two readings in one step must see the same now")
	}
	if got := at(epoch().Add(29 * time.Second)); got != `"2026-12-14T10:08:00Z"` {
		t.Fatalf("at the next step: %s", got)
	}
	// A zone does not move the step: now is UTC.
	if got := at(epoch().In(time.FixedZone("far", 5*3600+30*60))); got != `"2026-12-14T10:07:00Z"` {
		t.Fatalf("in another zone: %s", got)
	}

	// A check that compares ages: the step is what makes the answer repeat.
	data.When = `now - timestamp(self.facts.since) > duration("5m")`
	data.Evidence = nil
	c = load(t, data)
	since := widget(facts{"since": text("2026-12-14T10:02:00Z")})
	if got := evaluateWith(t, c, since, request{params: c.params.defaults, now: epoch(), fired: nil}); got.results[0].Result.Outcome != check.OutcomeClear {
		t.Fatalf("exactly five minutes is not more: %+v", got.results[0].Result)
	}
	if got := evaluateWith(t, c, since, request{params: c.params.defaults, now: epoch().Add(29 * time.Second), fired: nil}); got.results[0].Result.Outcome != check.OutcomeFire {
		t.Fatalf("a step later: %+v", got.results[0].Result)
	}
}

func TestCostLimitIsPerEvaluationInCostUnits(t *testing.T) {
	data := widgetCheck()
	data.When = `self.facts.names.all(a, self.facts.names.all(b, self.facts.names.all(c, a + b + c != "")))`
	c := load(t, data)
	list := func(n int) Subject {
		names := make([]string, n)
		for i := range names {
			names[i] = "n"
		}
		return widget(facts{"names": resourcev2.StringsFact(names)})
	}
	// The cost is counted, so the boundary is the same on every machine: the
	// largest list that fits, and the smallest that does not.
	var fits check.Result
	for n := 1; ; n++ {
		if n > resourcev2.MaxFactListItems {
			t.Fatalf("a list of %d names still fits", n-1)
		}
		got := evaluate(t, c, list(n))
		if got.Outcome == check.OutcomeUnknown {
			wantUnknown(t, got, check.ReasonOverBudget)
			if got.Detail != detailCost || got.Cost <= celprofile.MaxCost || n < 2 {
				t.Fatalf("%d names: %+v", n, got)
			}
			break
		}
		fits = got
	}
	if fits.Outcome != check.OutcomeFire || fits.Cost == 0 || fits.Cost > celprofile.MaxCost {
		t.Fatalf("the largest list that fits: %+v", fits)
	}
}

func TestAnEvaluationIsAFunctionOfItsInputs(t *testing.T) {
	data := widgetCheck()
	data.Evidence = map[string]string{"zeta": "self.facts.status", "alpha": `{"b": 2, "a": [1, 2.5, "x"]}`}
	data.Message = "{evidence.zeta} ({evidence.alpha})"
	c := load(t, data)
	p, _ := c.programFor(nil)
	subject := widget(facts{"status": text("failed")})
	r := request{params: c.params.defaults, now: epoch(), fired: nil}

	// One binding after another subject, and a new binding, give the same result.
	b := newBinding(passthrough{})
	b.reset(widget(facts{"status": text("running")}))
	if _, _, err := b.evaluate(context.Background(), p, r, nil); err != nil {
		t.Fatal(err)
	}
	b.reset(subject)
	first, spentFirst, _ := b.evaluate(context.Background(), p, r, nil)
	second := evaluateWith(t, c, subject, r)
	if !reflect.DeepEqual(first, second.results) || spentFirst != second.spent {
		t.Fatalf("replay differs:\n%+v\n%+v", first, second.results)
	}
	if first[0].Result.Message != `failed ({"a":[1,2.5,"x"],"b":2})` {
		t.Fatalf("message = %q", first[0].Result.Message)
	}
}

func TestABindingLetsGoOfASubjectItWasLent(t *testing.T) {
	c := load(t, widgetCheck())
	p, _ := c.programFor(nil)
	b := newBinding(passthrough{})
	b.reset(withBody(widget(facts{"status": text("failed")}), podBody(1)))
	if _, _, err := b.evaluate(context.Background(), p, request{params: nil, now: epoch(), fired: nil}, nil); err != nil {
		t.Fatal(err)
	}
	b.release()
	if b.subject.Facts != nil || b.subject.Body != nil || len(b.facts) != 0 || len(b.absent) != 0 || len(b.self) != 1 || b.act.element != nil {
		t.Fatalf("a released binding holds the subject: %+v, %d facts, %d members of self", b.subject, len(b.facts), len(b.self))
	}
}

func TestABindingKeepsNothingOfTheLastSubject(t *testing.T) {
	c := load(t, widgetCheck())
	p, _ := c.programFor(nil)
	b := newBinding(passthrough{})
	r := request{params: c.params.defaults, now: epoch(), fired: nil}
	b.reset(widget(facts{"status": text("failed")}))
	if got, _, _ := b.evaluate(context.Background(), p, r, nil); got[0].Result.Outcome != check.OutcomeFire {
		t.Fatalf("first: %+v", got)
	}
	b.reset(widget(facts{}))
	if got, _, _ := b.evaluate(context.Background(), p, r, nil); got[0].Result.Reason != check.ReasonMissing {
		t.Fatalf("the facts of the last subject are still there: %+v", got)
	}
}

// countingFacts counts how often each fact is asked for.
type countingFacts struct {
	facts
	asked map[string]int
}

func (c *countingFacts) Lookup(name string) (resourcev2.FactValue, bool) {
	c.asked[name]++
	return c.facts.Lookup(name)
}

func TestASubjectIsAskedForAFactOnceForAllItsChecks(t *testing.T) {
	first, second := widgetCheck(), widgetCheck()
	second.ID = "demo/widget.second"
	second.When = `self.facts.status != "failed" && has(self.facts.gone)`
	lib := newLibrary()
	if errs := lib.load(testPlugin, []check.Pack{{Schema: check.PackSchema, Checks: []check.Check{first, second}}}); len(errs) != 0 {
		t.Fatal(errs)
	}
	reader := &countingFacts{facts: facts{"status": text("failed")}, asked: map[string]int{}}
	b := newBinding(passthrough{})
	b.reset(widget(nil))
	b.subject.Facts = reader
	for _, c := range lib.checks() {
		p, _ := c.programFor(nil)
		if _, _, err := b.evaluate(context.Background(), p, request{params: nil, now: epoch(), fired: nil}, nil); err != nil {
			t.Fatal(err)
		}
	}
	if reader.asked["status"] != 1 || reader.asked["gone"] != 1 {
		t.Fatalf("lookups = %v, want one for each name", reader.asked)
	}
}

func eachCheck() check.Check {
	data := widgetCheck()
	data.ID = "demo/widget.pods"
	data.Each = &check.Each{In: "self.facts.pods", As: "p", Key: "p", Part: "pod"}
	data.When = `p.startsWith("bad")`
	return data
}

func pods(names ...string) Subject {
	return widget(facts{"pods": resourcev2.StringsFact(names)})
}

func parts(evaluations []Evaluation) []string {
	out := make([]string, len(evaluations))
	for i, e := range evaluations {
		part := "-"
		if e.Part != nil {
			part = e.Part.Kind + "/" + e.Part.Name
		}
		out[i] = fmt.Sprintf("%s:%s", part, e.Result.Outcome)
	}
	return out
}

func TestEachJudgesEveryElementAndClearsThePartsThatAreGone(t *testing.T) {
	c := load(t, eachCheck())
	r := request{params: c.params.defaults, now: epoch(), fired: nil}

	got := evaluateWith(t, c, pods("ok-1", "bad-1", "bad-2"), r)
	if want := []string{"pod/ok-1:clear", "pod/bad-1:fire", "pod/bad-2:fire"}; !reflect.DeepEqual(parts(got.results), want) {
		t.Fatalf("results = %v, want %v", parts(got.results), want)
	}
	for _, e := range got.results {
		if e.Check != "demo/widget.pods" || e.Result.Cost == 0 {
			t.Fatalf("evaluation = %+v", e)
		}
	}

	// bad-2 and gone fired before, and so did a part of another kind. The list
	// no longer has bad-2: it clears, with the others, in the order of kind and name.
	r.fired = []resourcev2.Part{{Kind: "pod", Name: "gone"}, {Kind: "pod", Name: "bad-1"}, {Kind: "old", Name: "x"}}
	got = evaluateWith(t, c, pods("ok-1", "bad-1"), r)
	want := []string{"pod/ok-1:clear", "pod/bad-1:fire", "old/x:clear", "pod/gone:clear"}
	if !reflect.DeepEqual(parts(got.results), want) {
		t.Fatalf("results = %v, want %v", parts(got.results), want)
	}

	// An empty list clears every part that fired, and judges nothing.
	got = evaluateWith(t, c, pods(), r)
	if want = []string{"old/x:clear", "pod/bad-1:clear", "pod/gone:clear"}; !reflect.DeepEqual(parts(got.results), want) {
		t.Fatalf("results = %v, want %v", parts(got.results), want)
	}
}

func TestEachPartIsTheElementOfTheKey(t *testing.T) {
	data := eachCheck()
	data.Each = &check.Each{In: "self.facts.pods", As: "p", Key: `p + "/main"`, Part: ""}
	c := load(t, data)
	got := evaluateWith(t, c, pods("bad-1"), request{params: nil, now: epoch(), fired: nil})
	if part := got.results[0].Part; part == nil || part.Kind != "p" || part.Name != "bad-1/main" {
		t.Fatalf("part = %+v, want the kind p, the default kind, and the name of the key", part)
	}
}

func TestEachCannotJudgeTheListWhole(t *testing.T) {
	long := make([]string, MaxEachElements+1)
	for i := range long {
		long[i] = fmt.Sprintf("p%d", i)
	}
	empty := eachCheck()
	empty.Each.Key = `p`
	tests := []struct {
		name    string
		data    check.Check
		subject Subject
		reason  check.Reason
		detail  string
	}{
		{"two elements with one key", eachCheck(), pods("a", "b", "a"), check.ReasonInvalid, detailDuplicate},
		{"an element with no key", eachCheck(), pods("a", ""), check.ReasonInvalid, detailKey},
		{"a list that is too long", eachCheck(), pods(long...), check.ReasonOverBudget, detailEachSize},
		{"a list that is absent", eachCheck(), widget(facts{}), check.ReasonMissing, "the fact pods is absent"},
		{"a key that is not text", func() check.Check {
			data := eachCheck()
			data.Each.Key = "dyn(size(p))"
			return data
		}(), pods("a"), check.ReasonInvalid, detailKey},
		{"a list that is not a list", func() check.Check {
			data := eachCheck()
			data.Each.In = "dyn(self.facts.status)"
			data.Each.Key = "string(p)"
			return data
		}(), widget(facts{"status": text("x")}), check.ReasonInvalid, detailList},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			c := load(t, test.data)
			// Whatever was open stays open: nothing clears, and nothing is judged.
			r := request{params: nil, now: epoch(), fired: []resourcev2.Part{{Kind: "pod", Name: "a"}}}
			got := evaluateWith(t, c, test.subject, r)
			if len(got.results) != 1 || got.results[0].Part != nil {
				t.Fatalf("results = %v, want one unknown with no part", parts(got.results))
			}
			wantUnknown(t, got.results[0].Result, test.reason)
			if got.results[0].Result.Detail != test.detail {
				t.Fatalf("detail = %q, want %q", got.results[0].Result.Detail, test.detail)
			}
		})
	}
}

func TestEachCostIsCountedForTheWholeList(t *testing.T) {
	data := eachCheck()
	data.When = `self.facts.names.all(a, self.facts.names.all(b, self.facts.names.all(d, a + b + d != p)))`
	c := load(t, data)
	names := make([]string, 16)
	for i := range names {
		names[i] = "n"
	}
	subject := func(elements int) Subject {
		list := make([]string, elements)
		for i := range list {
			list[i] = fmt.Sprintf("p%d", i)
		}
		return widget(facts{"pods": resourcev2.StringsFact(list), "names": resourcev2.StringsFact(names)})
	}
	r := request{params: nil, now: epoch(), fired: nil}
	one := evaluateWith(t, c, subject(1), r)
	if one.results[0].Result.Outcome != check.OutcomeFire || one.spent == 0 || one.spent >= celprofile.MaxCost {
		t.Fatalf("one element: %+v, spent %d", one.results, one.spent)
	}
	// Every element is within the limit on its own. Together they are not, and no
	// element is judged: the ones not reached would be taken for gone.
	many := evaluateWith(t, c, subject(MaxEachElements), r)
	if len(many.results) != 1 || many.results[0].Part != nil {
		t.Fatalf("results = %d, want one unknown with no part", len(many.results))
	}
	wantUnknown(t, many.results[0].Result, check.ReasonOverBudget)
}

func TestEachOverTheBodyIsTypedBySchema(t *testing.T) {
	data := widgetCheck()
	data.ID = "demo/pod.restarts"
	data.Needs = []check.Need{check.NeedBody}
	data.Each = &check.Each{In: "self.body.status.containerStatuses", As: "c", Key: "", Part: "container"}
	data.When = `c.restartCount > 3 && has(c.lastState.terminated) && c.lastState.terminated.reason == "OOMKilled"`
	data.Evidence = map[string]string{"restarts": "c.restartCount", "reason": "c.lastState.terminated.reason"}
	data.Message = "{c.name} restarted {evidence.restarts} times and was {evidence.reason}"
	c := load(t, data)
	env := schemaEnvironment(t, "s/1", podSchema)
	p, errs := c.programFor(env)
	if len(errs) != 0 {
		t.Fatal(errs)
	}
	b := newBinding(passthrough{})
	b.reset(withBody(widget(nil), podBody(5)))
	out, _, err := b.evaluate(context.Background(), p, request{params: nil, now: epoch(), fired: nil}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"container/app:fire", "container/sidecar:clear"}; !reflect.DeepEqual(parts(out), want) {
		t.Fatalf("results = %v, want %v", parts(out), want)
	}
	if got := out[0].Result.Message; got != "app restarted 5 times and was OOMKilled" {
		t.Fatalf("message = %q", got)
	}
	// The same check against a schema that does not have the field is refused when
	// it compiles for it, and names the field.
	data.When = `c.restartCounts > 3`
	broken := load(t, data)
	if _, errs = broken.programFor(env); len(errs) != 1 || errs[0].Field != "when" || !strings.Contains(errs[0].Message, "undefined field 'restartCounts'") {
		t.Fatalf("errors = %v", errs)
	}
}

func TestTheBodyIsReadOnceForAllChecks(t *testing.T) {
	first, second := widgetCheck(), widgetCheck()
	for i, data := range []*check.Check{&first, &second} {
		data.ID = fmt.Sprintf("demo/widget.%d", i)
		data.Needs = []check.Need{check.NeedBody}
		data.When = `self.body.spec.replicas == 0`
	}
	reads := 0
	subject := widget(nil)
	subject.Body = func(context.Context) (resourcev2.Value, error) {
		reads++
		return vObject(map[string]resourcev2.Value{"spec": vObject(map[string]resourcev2.Value{"replicas": vInt(0)})}), nil
	}
	b := newBinding(passthrough{})
	b.reset(subject)
	for _, data := range []check.Check{first, second} {
		p, errs := load(t, data).programFor(nil)
		if len(errs) != 0 {
			t.Fatal(errs)
		}
		out, _, err := b.evaluate(context.Background(), p, request{params: nil, now: epoch(), fired: nil}, nil)
		if err != nil || out[0].Result.Outcome != check.OutcomeFire {
			t.Fatalf("%v, %v", out, err)
		}
	}
	// A check that does not need the body never asks for it.
	b.reset(subject)
	reads = 0
	p, _ := load(t, widgetCheck()).programFor(nil)
	if _, _, err := b.evaluate(context.Background(), p, request{params: nil, now: epoch(), fired: nil}, nil); err != nil || reads != 0 {
		t.Fatalf("reads = %d, err = %v", reads, err)
	}
}

func TestProgramsAreCachedByContentKey(t *testing.T) {
	data := widgetCheck()
	data.ID = "demo/pod.phase"
	data.Needs = []check.Need{check.NeedBody}
	data.When = `self.body.status.phase == "Running"`
	c := load(t, data)
	one, two := schemaEnvironment(t, "s/1", podSchema), schemaEnvironment(t, "s/2", podSchema+" ")
	if one.ContentKey == "" || one.ContentKey == two.ContentKey {
		t.Fatalf("content keys: %q and %q", one.ContentKey, two.ContentKey)
	}
	first, errs := c.programFor(one)
	if len(errs) != 0 {
		t.Fatal(errs)
	}
	again, _ := c.programFor(one)
	other, _ := c.programFor(two)
	dyn, _ := c.programFor(nil)
	if first != again || first == other || first == dyn || other == dyn {
		t.Fatalf("programs: %p %p %p %p", first, again, other, dyn)
	}
	// A revision that the catalog retired is let go, and compiles again if it is asked for.
	c.release(one.ContentKey)
	if rebuilt, _ := c.programFor(one); rebuilt == first {
		t.Fatal("a released program must be compiled again")
	}

	// A check that does not read the body has one program for every environment.
	plain := load(t, widgetCheck())
	a, _ := plain.programFor(one)
	b, _ := plain.programFor(two)
	n, _ := plain.programFor(nil)
	if a != b || a != n {
		t.Fatalf("a check without a body has one program: %p %p %p", a, b, n)
	}

	// A check that does not compile for a revision is not compiled again for every subject.
	data.When = `self.body.status.fase == "Running"`
	broken := load(t, data)
	_, firstErrs := broken.programFor(one)
	_, secondErrs := broken.programFor(one)
	if len(firstErrs) != 1 || &firstErrs[0] != &secondErrs[0] {
		t.Fatalf("errors: %v", firstErrs)
	}
}
