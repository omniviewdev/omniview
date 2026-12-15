package checks

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/omniviewdev/plugin-sdk/pkg/check"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
)

// facts is a subject's facts, by name.
type facts map[string]resourcev2.FactValue

func (f facts) Lookup(name string) (resourcev2.FactValue, bool) {
	value, ok := f[name]
	return value, ok
}

// passthrough is a Redactor that keeps every value.
type passthrough struct{}

func (passthrough) Redact(_ context.Context, _ *Subject, _ string, value json.RawMessage) (json.RawMessage, error) {
	return value, nil
}

const testPlugin = "demo"

// widgetCheck is a valid check of the demo plugin that fires when the fact
// status is "failed". A test changes the fields it is about.
func widgetCheck() check.Check {
	return check.Check{
		ID:          testPlugin + "/widget.failed",
		Version:     "1.0.0",
		Title:       "Widget has failed",
		Description: "",
		Category:    check.CategoryReliability,
		Class:       "",
		Severity:    severity.Warning,
		Maturity:    check.MaturityStable,
		Target:      check.Target{Provider: testPlugin, Type: "widget"},
		Params:      nil,
		Needs:       nil,
		Each:        nil,
		Clock:       "",
		When:        `self.facts.status == "failed"`,
		Evidence:    nil,
		Message:     "",
	}
}

// widget is a subject of the demo plugin with the facts it is given.
func widget(f facts) Subject {
	return Subject{
		Connection: "conn", Provider: testPlugin, Type: "widget", Key: "widget-1", Durable: false,
		Reference: resourcev2.ResourceReference{}, Version: 1, BodyRevision: "", Sensitive: false,
		Facts: f, Body: nil,
	}
}

// load loads one check of the demo plugin and fails the test if it is refused.
func load(t testing.TB, data check.Check) *compiled {
	t.Helper()
	lib := newLibrary()
	errs := lib.load(testPlugin, []check.Pack{{Schema: check.PackSchema, Checks: []check.Check{data}}})
	if len(errs) != 0 {
		t.Fatalf("load errors: %v", errs)
	}
	loaded := lib.checks()
	if len(loaded) != 1 {
		t.Fatalf("loaded %d checks, want 1", len(loaded))
	}
	return loaded[0]
}

// loadErrors loads one check of the demo plugin and returns what refused it.
func loadErrors(data check.Check) []LoadError {
	return newLibrary().load(testPlugin, []check.Pack{{Schema: check.PackSchema, Checks: []check.Check{data}}})
}

// epoch is the time of the evaluations of the tests, unless one says otherwise.
func epoch() time.Time { return time.Date(2026, time.December, 14, 10, 7, 31, 0, time.UTC) }

// evaluation is the outcome of one evaluate call.
type evaluation struct {
	results []Evaluation
	spent   uint64
}

// evaluateWith evaluates a loaded check on a subject with a binding of its own.
func evaluateWith(t testing.TB, c *compiled, subject Subject, r request) evaluation {
	t.Helper()
	p, errs := c.programFor(nil)
	if len(errs) != 0 {
		t.Fatalf("compile errors: %v", errs)
	}
	b := newBinding(passthrough{})
	b.reset(subject)
	results, spent, err := b.evaluate(context.Background(), p, r, make([]Evaluation, 0, 4))
	if err != nil {
		t.Fatal(err)
	}
	return evaluation{results: results, spent: spent}
}

// evaluate evaluates a loaded check on a subject with its default parameters at
// the epoch, and returns the one result of a check that judges the subject whole.
func evaluate(t testing.TB, c *compiled, subject Subject) check.Result {
	t.Helper()
	got := evaluateWith(t, c, subject, request{params: c.params.defaults, now: epoch(), fired: nil})
	if len(got.results) != 1 || got.results[0].Part != nil {
		t.Fatalf("results = %+v, want one result with no part", got.results)
	}
	return got.results[0].Result
}

func text(s string) resourcev2.FactValue { return resourcev2.StringFact(s) }

func wantUnknown(t *testing.T, got check.Result, reason check.Reason) {
	t.Helper()
	if got.Outcome != check.OutcomeUnknown || got.Reason != reason {
		t.Fatalf("result = %+v, want unknown (%s)", got, reason)
	}
	if got.Detail == "" || len(got.Detail) > MaxDetailBytes || got.Message != "" || len(got.Evidence) != 0 {
		t.Fatalf("an unknown result carries a detail and nothing else: %+v", got)
	}
}
