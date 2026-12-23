package checks_test

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/checks/memports"
	"github.com/omniviewdev/plugin-sdk/pkg/action"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	"github.com/omniviewdev/plugin-sdk/pkg/check/eval"
)

// busyCheck fires on a widget whose load signal is above 1.
func busyCheck() check.Check {
	c := widgetCheck()
	c.ID = demo + "/widget.busy"
	c.Bind = map[string]check.Binding{"load": {Metric: &check.Metric{Signal: "load", Aggregate: check.AggregateAvg, Window: "5m"}}}
	c.When = "load.value > 1.0"
	c.Message = "the widget is busy"
	return c
}

func reading(value float64) eval.BindingValue {
	return eval.BindingValue{Metric: &check.MetricValue{Value: value, At: rigEpoch(), Unit: ""}}
}

// newBoundRig returns a rig whose engine has a port for metric bindings, which is closed when the test ends.
func newBoundRig(t *testing.T, port checks.Bindings) *rig {
	t.Helper()
	r := &rig{
		clock: memports.NewClock(rigEpoch()), inputs: memports.NewInputs(), settings: memports.NewSettings(),
		sink: new(memports.Sink), redactor: memports.NewRedactor(), engine: nil,
	}
	r.engine = checks.New(t.Context(), checks.Ports{
		Inputs: r.inputs, Settings: r.settings, Clock: r.clock, Sink: r.sink, Redactor: r.redactor, Bindings: port,
	}, checks.Options{})
	t.Cleanup(func() { closeEngine(t, r.engine) })
	return r
}

// inBoundBubble runs a test in a synctest bubble with a rig that answers metric bindings.
func inBoundBubble(t *testing.T, body func(t *testing.T, r *rig, port *memports.Bindings)) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		port := memports.NewBindings(check.KindMetric)
		body(t, newBoundRig(t, port), port)
	})
}

func (r *rig) put(connection checks.Connection, keys ...string) {
	for _, key := range keys {
		r.inputs.Put(connection, widgetType, object(key, "ok"))
	}
	r.settle()
}

func TestACheckWithABindingLoadsOnlyWithAPortOfItsKind(t *testing.T) {
	load := func(r *rig, c check.Check) []string {
		var said []string
		for _, issue := range r.engine.LoadPacks(demo, []check.Pack{{Schema: check.PackSchema, Checks: []check.Check{c}}}) {
			said = append(said, issue.Message)
		}
		return said
	}
	mixed := busyCheck()
	mixed.Bind["hosts"] = check.Binding{Related: &check.Related{Follow: []check.Hop{{Rel: "runs_on", Dir: "in", Type: gadgetType}}}}
	mixed.When = "load.value > 1.0 && hosts.size() > 0"
	for name, test := range map[string]struct {
		port  checks.Bindings
		check check.Check
		want  []string
	}{
		"metric with the port":     {port: memports.NewBindings(check.KindMetric), check: busyCheck(), want: nil},
		"metric without a port":    {port: nil, check: busyCheck(), want: []string{"unsupported binding kind metric"}},
		"metric and related":       {port: memports.NewBindings(check.KindMetric), check: mixed, want: []string{"unsupported binding kind related"}},
		"a port of another kind":   {port: memports.NewBindings(check.KindEvents), check: busyCheck(), want: []string{"unsupported binding kind metric"}},
		"a port that answers none": {port: memports.NewBindings(), check: busyCheck(), want: []string{"unsupported binding kind metric"}},
	} {
		t.Run(name, func(t *testing.T) {
			if got := load(newBoundRig(t, test.port), test.check); !slices.Equal(got, test.want) {
				t.Errorf("issues = %q, want %q", got, test.want)
			}
		})
	}
}

func TestABindingIsAnsweredByThePort(t *testing.T) {
	inBoundBubble(t, func(t *testing.T, r *rig, port *memports.Bindings) {
		port.Set(connA().ID, "a", "load", reading(2))
		port.Set(connA().ID, "b", "load", reading(0.5))
		r.load(t, busyCheck())
		r.observe(t, connA())
		r.put(connA(), "a", "b")
		wantLive(t, r, connA().ID, "demo/widget.busy|a")
	})
}

func TestRejudgeReadsAgainOnlyTheNamedChecks(t *testing.T) {
	inBoundBubble(t, func(t *testing.T, r *rig, port *memports.Bindings) {
		other := busyCheck()
		other.ID = demo + "/widget.loaded"
		r.load(t, busyCheck(), other)
		r.observe(t, connA())
		r.put(connA(), "a", "b")
		port.Asked()
		port.Set(connA().ID, "a", "load", reading(2))

		r.engine.Rejudge(connA().ID, []string{"demo/widget.busy", "demo/no.such.check"})
		r.engine.Rejudge("no such connection", []string{"demo/widget.busy"})
		r.settle()

		got := port.Asked()
		slices.SortFunc(got, func(a, b memports.Asked) int { return strings.Compare(a.Key, b.Key) })
		want := []memports.Asked{
			{Connection: connA().ID, Key: "a", Check: "demo/widget.busy", Name: "load"},
			{Connection: connA().ID, Key: "b", Check: "demo/widget.busy", Name: "load"},
		}
		if !slices.Equal(got, want) {
			t.Errorf("asked %v, want %v", got, want)
		}
		wantLive(t, r, connA().ID, "demo/widget.busy|a")
	})
}

// gated holds every answer of a port until the test lets it go.
type gated struct {
	*memports.Bindings
	hold, release chan struct{}
}

func (g gated) Binding(ctx context.Context, s *checks.Subject, request eval.BindingRequest) (eval.BindingValue, error) {
	select {
	case <-g.hold:
		<-g.release
	default:
	}
	return g.Bindings.Binding(ctx, s, request)
}

func TestRejudgeReturnsWhileItsScanIsHeld(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		port := gated{Bindings: memports.NewBindings(check.KindMetric), hold: make(chan struct{}), release: make(chan struct{})}
		r := newBoundRig(t, port)
		r.load(t, busyCheck())
		r.observe(t, connA())
		r.put(connA(), "a")
		port.Set(connA().ID, "a", "load", reading(2))
		close(port.hold)

		r.engine.Rejudge(connA().ID, []string{"demo/widget.busy"})
		synctest.Wait()
		wantLive(t, r, connA().ID)

		close(port.release)
		r.settle()
		wantLive(t, r, connA().ID, "demo/widget.busy|a")
	})
}

func TestReadsAreWhatTheRunningChecksAsk(t *testing.T) {
	inBoundBubble(t, func(t *testing.T, r *rig, port *memports.Bindings) {
		windowed := busyCheck()
		windowed.ID = demo + "/widget.windowed"
		windowed.Params = map[string]check.Param{"window": {Schema: action.SchemaProperty{Type: action.SchemaString}, Default: []byte(`"10m"`)}}
		windowed.Bind = map[string]check.Binding{"load": {Metric: &check.Metric{Signal: "load", Aggregate: check.AggregateMax, Window: "params.window"}}}
		r.load(t, busyCheck(), windowed)
		r.observe(t, connA())
		if got := r.engine.Reads(connA().ID); len(got) != 0 {
			t.Errorf("reads before a type is held = %v", got)
		}
		r.put(connA(), "a", "b", "c")

		wantReads := func(want ...string) {
			t.Helper()
			var got []string
			for _, read := range r.engine.Reads(connA().ID) {
				got = append(got, strings.Join([]string{read.Type, read.Check, read.Name, read.Binding.Metric.Signal, read.Window.String()}, " "))
			}
			if !slices.Equal(got, want) {
				t.Errorf("reads = %q, want %q", got, want)
			}
		}
		busy := "widget demo/widget.busy load load " + (5 * time.Minute).String()
		wantReads(busy, "widget demo/widget.windowed load load 10m0s")

		r.settings.SetParams(connA().ID, windowed.ID, map[string]json.RawMessage{"window": []byte(`"30m"`)})
		r.settle()
		wantReads(busy, "widget demo/widget.windowed load load 30m0s")

		// A window that cannot be read is never asked for.
		r.settings.SetParams(connA().ID, windowed.ID, map[string]json.RawMessage{"window": []byte(`"soon"`)})
		r.settle()
		wantReads(busy)
		r.settings.SetParams(connA().ID, windowed.ID, map[string]json.RawMessage{"window": []byte(`"30m"`)})
		r.settle()

		// Three answers over budget quarantine the check, which then asks nothing.
		for _, key := range []string{"a", "b", "c"} {
			port.Set(connA().ID, key, "load", eval.BindingValue{Reason: check.ReasonOverBudget})
		}
		port.Changes()
		r.engine.Rejudge(connA().ID, []string{"demo/widget.busy"})
		r.settle()
		wantReads("widget demo/widget.windowed load load 30m0s")
		if got := port.Changes(); !slices.Equal(got, []string{connA().ID}) {
			t.Errorf("changes of a quarantine = %q", got)
		}

		for _, key := range []string{"a", "b", "c"} {
			port.Set(connA().ID, key, "load", reading(0))
		}
		r.engine.Reenable("demo/widget.busy", connA().ID)
		r.settle()
		if got := port.Changes(); !slices.Equal(got, []string{connA().ID}) {
			t.Errorf("changes of a reenable = %q", got)
		}
		if got := r.engine.Reads("no such connection"); got != nil {
			t.Errorf("reads of no connection = %v", got)
		}
	})
}

func TestThePortHearsWhenTheReadsChange(t *testing.T) {
	inBoundBubble(t, func(t *testing.T, r *rig, port *memports.Bindings) {
		heard := func(when string, want bool) {
			t.Helper()
			r.settle()
			got := port.Changes()
			if (len(got) > 0) != want || slices.ContainsFunc(got, func(id string) bool { return id != connA().ID }) {
				t.Errorf("%s: heard %q, want a change: %t", when, got, want)
			}
		}
		r.load(t, busyCheck())
		r.observe(t, connA())
		heard("a check started", true)
		r.inputs.Replace(connA(), widgetType, object("a", "ok"))
		heard("a type was listed", true)
		r.inputs.Replace(connA(), widgetType, object("a", "ok"))
		heard("the type was listed again", false)
		r.put(connA(), "b")
		heard("an object was added", false)
		r.settings.Touch(connA().ID)
		heard("the settings were read and nothing differs", false)
		r.settings.Enable(connA().ID, "demo/widget.busy", false)
		heard("a check was turned off", true)
		r.settings.Enable(connA().ID, "demo/widget.busy", true)
		heard("a check was turned on", true)
		r.engine.Forget(connA().ID)
		heard("the connection was forgotten", true)
	})
}

func TestABindingThatCannotBeReadLeavesAFindingStale(t *testing.T) {
	inBoundBubble(t, func(t *testing.T, r *rig, port *memports.Bindings) {
		port.Set(connA().ID, "a", "load", reading(2))
		r.load(t, busyCheck())
		r.observe(t, connA())
		r.put(connA(), "a")
		for _, reason := range []check.Reason{check.ReasonUnavailable, check.ReasonMissing, check.ReasonInvalid} {
			port.Set(connA().ID, "a", "load", eval.BindingValue{Reason: reason})
			r.engine.Rejudge(connA().ID, []string{"demo/widget.busy"})
			r.settle()
			wantLive(t, r, connA().ID, "demo/widget.busy|a|stale:"+string(reason))
		}
		port.Set(connA().ID, "a", "load", reading(0))
		r.engine.Rejudge(connA().ID, []string{"demo/widget.busy"})
		r.settle()
		wantLive(t, r, connA().ID)
	})
}

// looking reads the findings of the engine from inside a binding.
type looking struct {
	*memports.Bindings
	look func()
}

func (l looking) Binding(ctx context.Context, s *checks.Subject, request eval.BindingRequest) (eval.BindingValue, error) {
	l.look()
	return l.Bindings.Binding(ctx, s, request)
}

func TestAPortMayReadTheFindingsWhileItAnswers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var r *rig
		looks := 0
		port := looking{Bindings: memports.NewBindings(check.KindMetric), look: func() {
			looks++
			r.engine.Findings(checks.Query{})
			r.engine.Coverage(connA().ID)
		}}
		r = newBoundRig(t, port)
		port.Set(connA().ID, "a", "load", reading(2))
		r.load(t, busyCheck())
		r.observe(t, connA())
		r.put(connA(), "a")
		wantLive(t, r, connA().ID, "demo/widget.busy|a")
		if looks == 0 {
			t.Error("the port was not asked")
		}
	})
}
