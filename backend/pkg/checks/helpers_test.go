package checks

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/omniviewdev/plugin-sdk/pkg/check"
	"github.com/omniviewdev/plugin-sdk/pkg/check/eval"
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
func load(t testing.TB, data check.Check) *eval.Check {
	t.Helper()
	lib := newLibrary()
	issues := lib.load(testPlugin, []check.Pack{{Schema: check.PackSchema, Checks: []check.Check{data}}})
	if len(issues) != 0 {
		t.Fatalf("load issues: %v", issues)
	}
	loaded := lib.checks()
	if len(loaded) != 1 {
		t.Fatalf("loaded %d checks, want 1", len(loaded))
	}
	return loaded[0]
}

// epoch is the time of the evaluations of the tests, unless one says otherwise.
func epoch() time.Time { return time.Date(2026, time.December, 14, 10, 7, 31, 0, time.UTC) }
