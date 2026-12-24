package checks_test

import (
	"fmt"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/checks/memports"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
)

const (
	demo       = "demo"
	widgetType = "widget"
	gadgetType = "gadget"
)

func connA() checks.Connection { return checks.Connection{ID: "conn-a", Provider: demo} }
func connB() checks.Connection { return checks.Connection{ID: "conn-b", Provider: demo} }

// rig is an engine over the in-memory ports, with a fake clock.
type rig struct {
	clock    *memports.Clock
	inputs   *memports.Inputs
	settings *memports.Settings
	sink     *memports.Sink
	redactor *memports.Redactor
	engine   *checks.Engine
}

func rigEpoch() time.Time { return time.Date(2026, time.December, 14, 10, 0, 0, 0, time.UTC) }

// newBareRig returns an engine over the in-memory ports that the caller closes.
func newBareRig(t *testing.T, options ...checks.Options) *rig {
	t.Helper()
	var chosen checks.Options
	if len(options) > 0 {
		chosen = options[0]
	}
	r := &rig{
		clock:    memports.NewClock(rigEpoch()),
		inputs:   memports.NewInputs(),
		settings: memports.NewSettings(),
		sink:     new(memports.Sink),
		redactor: memports.NewRedactor(),
		engine:   nil,
	}
	r.engine = checks.New(t.Context(), checks.Ports{
		Inputs: r.inputs, Settings: r.settings, Clock: r.clock, Sink: r.sink, Redactor: r.redactor,
	}, chosen)
	return r
}

// newRig returns an engine over the in-memory ports that is closed when the test ends. It fails the test if the engine changed
// what the adapter lent it.
func newRig(t *testing.T, options checks.Options) *rig {
	t.Helper()
	r := newBareRig(t, options)
	t.Cleanup(func() {
		if err := r.engine.Close(); err != nil {
			t.Error(err)
		}
		if violations := r.inputs.Violations(); len(violations) > 0 {
			t.Errorf("the engine changed what the adapter lent it: %v", violations)
		}
	})
	return r
}

// inBubble runs a test in a synctest bubble: the engine's goroutines are in it, so the test can wait for all of them to
// be idle, and it fails if one is left running after Close.
func inBubble(t *testing.T, options checks.Options, body func(t *testing.T, r *rig)) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) { body(t, newRig(t, options)) })
}

// settle waits until the engine has nothing running: the scans that were asked for have ended, the timers that fired have
// done their work and the sink has been told.
func (r *rig) settle() {
	r.engine.Flush()
	synctest.Wait()
	r.engine.Flush()
}

func (r *rig) load(t *testing.T, list ...check.Check) {
	t.Helper()
	if errs := r.engine.LoadPacks(demo, []check.Pack{{Schema: check.PackSchema, Checks: list}}); len(errs) != 0 {
		t.Fatalf("load errors: %v", errs)
	}
	r.settle()
}

func (r *rig) observe(t *testing.T, connection checks.Connection) {
	t.Helper()
	if err := r.engine.Observe(connection); err != nil {
		t.Fatal(err)
	}
	r.settle()
}

// live returns the live findings of a connection as "check|key" or "check|key|kind:name", in the order of a snapshot.
func (r *rig) live(connection string) []string {
	var out []string
	for f := range r.engine.Findings(checks.Query{Connection: connection, Check: "", Subject: "", ID: "", State: "", MinSeverity: ""}).All() {
		out = append(out, findingLine(f))
	}
	return out
}

func findingLine(f *checks.Finding) string {
	text := f.Check + "|" + f.Key
	if f.Part != nil {
		text += "|" + f.Part.Kind + ":" + f.Part.Name
	}
	if f.IsStale() {
		text += "|stale:" + string(f.Stale.Cause)
	}
	if f.State == checks.StateSuppressed {
		text += "|suppressed"
	}
	return text
}

// kinds returns the kinds of the transitions the sink was told about a connection, once the engine settled.
func (r *rig) kinds(connection string) []checks.TransitionKind {
	r.settle()
	return r.sink.Kinds(connection)
}

func widgetCheck() check.Check {
	return check.Check{
		ID: demo + "/widget.failed", Version: "1.0.0", Title: "Widget has failed", Description: "", Class: "",
		Category: check.CategoryReliability, Severity: severity.Warning, Maturity: check.MaturityStable,
		Target: check.Target{Provider: demo, Type: widgetType},
		Params: nil, Needs: nil, Each: nil, Clock: "",
		When: `self.facts.status == "failed"`, Evidence: nil, Message: "the widget has failed",
	}
}

func gadgetCheck() check.Check {
	c := widgetCheck()
	c.ID = demo + "/gadget.failed"
	c.Target.Type = gadgetType
	return c
}

func status(value string) map[string]resourcev2.FactValue {
	return map[string]resourcev2.FactValue{"status": resourcev2.StringFact(value)}
}

func object(key, value string) memports.Object {
	return memports.Object{Key: key, Durable: true, Facts: status(value), Body: nil, BodyRevision: "", Sensitive: false}
}

// objects returns n objects named prefix-0 to prefix-n, whose status is "failed" where fail says so.
func objects(prefix string, n int, fail func(i int) bool) []memports.Object {
	list := make([]memports.Object, n)
	for i := range list {
		value := "ok"
		if fail(i) {
			value = "failed"
		}
		list[i] = object(fmt.Sprintf("%s-%d", prefix, i), value)
	}
	return list
}

func failAll(int) bool { return true }

func evenFail(i int) bool { return i%2 == 0 }

func wantLive(t *testing.T, r *rig, connection string, want ...string) {
	t.Helper()
	got := r.live(connection)
	if !slices.Equal(got, want) {
		t.Fatalf("live findings of %s = %v, want %v", connection, got, want)
	}
}

func wantKinds(t *testing.T, r *rig, connection string, want ...checks.TransitionKind) {
	t.Helper()
	got := r.kinds(connection)
	if !slices.Equal(got, want) {
		t.Fatalf("transitions of %s = %v, want %v", connection, got, want)
	}
}
