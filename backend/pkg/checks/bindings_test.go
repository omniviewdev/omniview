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
		for _, issue := range r.engine.LoadPacks(demo, []check.Pack{{Schema: check.PackSchema, Checks: []check.Check{c, explained()}}}) {
			said = append(said, issue.Message)
		}
		return said
	}
	mixed := busyCheck()
	mixed.Bind["hosts"] = check.Binding{Related: &check.Related{Follow: []check.Hop{{Rel: "runs_on", Dir: "in", Type: gadgetType}}}}
	mixed.When = "load.value > 1.0 && hosts.size() > 0"
	decides := explaining()
	decides.When = "load.value > 1.0 && hosts.size() > 0"
	for name, test := range map[string]struct {
		port  checks.Bindings
		check check.Check
		want  []string
	}{
		"related that only explains": {port: memports.NewBindings(check.KindMetric), check: explaining(), want: nil},
		"related that explains and decides": {
			port: memports.NewBindings(check.KindMetric), check: decides, want: []string{"unsupported binding kind related"},
		},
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

// explained is a check of the class that explaining names.
func explained() check.Check {
	c := gadgetCheck()
	c.Class = "gadget.failed"
	return c
}

// explaining is a check that reaches, by a related binding, the objects whose findings its own cause.
func explaining() check.Check {
	c := busyCheck()
	c.Class = "widget.busy"
	c.Bind["hosts"] = check.Binding{Related: &check.Related{
		Follow: []check.Hop{{Rel: "runs_on", Dir: check.DirectionIn, Type: gadgetType}}, Max: 0,
	}}
	c.Explains = []check.Explain{{Class: "gadget.*", Via: "hosts", Reason: "it runs on the widget"}}
	return c
}

// What only links findings is no part of a verdict: the engine asks no port for it, and keeps the reason of the link.
func TestARelatedBindingThatOnlyExplainsIsNotAsked(t *testing.T) {
	inBoundBubble(t, func(t *testing.T, r *rig, port *memports.Bindings) {
		port.Set(connA().ID, "a", "load", reading(2))
		r.load(t, explaining(), explained())
		r.observe(t, connA())
		r.put(connA(), "a")
		wantLive(t, r, connA().ID, "demo/widget.busy|a")
		for _, read := range r.engine.Reads(connA().ID) {
			if read.Name != "load" {
				t.Errorf("the engine asks for %s", read.Name)
			}
		}
		findings := r.engine.Findings(checks.Query{Connection: connA().ID})
		if got := findings.At(0).Reasons(); !slices.Equal(got, []string{"it runs on the widget"}) {
			t.Errorf("reasons = %q", got)
		}
		if _, ok := r.engine.Check("demo/widget.busy"); !ok {
			t.Error("the check is not found by its id")
		}
	})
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
		for _, reason := range []check.Reason{
			check.ReasonUnavailable, check.ReasonMissing, check.ReasonInvalid, check.ReasonForbidden, check.ReasonOverBudget,
		} {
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

// inHeldBubble runs a test in a synctest bubble with a rig whose scans wait, once they have listed the objects, until the
// test closes proceed.
func inHeldBubble(t *testing.T, body func(t *testing.T, r *rig, port *memports.Bindings, held *heldInputs)) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		port := memports.NewBindings(check.KindMetric)
		r := &rig{
			clock: memports.NewClock(rigEpoch()), inputs: memports.NewInputs(), settings: memports.NewSettings(),
			sink: new(memports.Sink), redactor: memports.NewRedactor(), engine: nil,
		}
		held := &heldInputs{Inputs: r.inputs, listed: make(chan struct{}, 1), proceed: make(chan struct{})}
		r.engine = checks.New(t.Context(), checks.Ports{
			Inputs: held, Settings: r.settings, Clock: r.clock, Sink: r.sink, Redactor: r.redactor, Bindings: port,
		}, checks.Options{})
		defer closeEngine(t, r.engine)
		body(t, r, port, held)
	})
}

// readsOf says which check reads which type, in the order of Reads.
func (r *rig) readsOf(connection string) []string {
	var out []string
	for _, read := range r.engine.Reads(connection) {
		out = append(out, read.Type+" "+read.Check)
	}
	return out
}

func wantReadsOf(t *testing.T, r *rig, want ...string) {
	t.Helper()
	r.settle()
	if got := r.readsOf(connA().ID); !slices.Equal(got, want) {
		t.Errorf("reads = %q, want %q", got, want)
	}
}

func windowedCheck() check.Check {
	c := busyCheck()
	c.ID = demo + "/widget.windowed"
	c.Params = map[string]check.Param{"window": {Schema: action.SchemaProperty{Type: action.SchemaString}, Default: []byte(`"10m"`)}}
	c.Bind = map[string]check.Binding{"load": {Metric: &check.Metric{Signal: "load", Aggregate: check.AggregateMax, Window: "params.window"}}}
	return c
}

// An object that is replaced under its key is another object: a check that reads no fact of it, only a binding, judges it
// again all the same.
func TestAChangedVersionIsJudgedAgainByACheckThatReadsOnlyABinding(t *testing.T) {
	inBoundBubble(t, func(t *testing.T, r *rig, port *memports.Bindings) {
		port.Set(connA().ID, "a", "load", reading(2))
		r.load(t, busyCheck())
		r.observe(t, connA())
		r.put(connA(), "a")
		wantLive(t, r, connA().ID, "demo/widget.busy|a")

		port.Set(connA().ID, "a", "load", reading(0))
		r.inputs.Put(connA(), widgetType, object("a", "replaced"))
		r.settle()
		wantLive(t, r, connA().ID)
	})
}

// A check that waits for a scan and is loaded again for another type judges no object of the type it left.
func TestAPendingRejudgeFollowsTheTargetOfTheCheckThatRuns(t *testing.T) {
	inHeldBubble(t, func(t *testing.T, r *rig, port *memports.Bindings, held *heldInputs) {
		other := busyCheck()
		other.ID = demo + "/widget.idle"
		other.Bind = map[string]check.Binding{"idle": {Metric: &check.Metric{Signal: "idle"}}}
		other.When = "idle.value > 1.0"
		r.load(t, busyCheck(), other)
		r.observe(t, connA())
		r.put(connA(), "a")

		r.engine.Rejudge(connA().ID, []string{other.ID})
		<-held.listed
		r.engine.Rejudge(connA().ID, []string{"demo/widget.busy"})
		port.Set(connA().ID, "a", "load", reading(2))
		moved := busyCheck()
		moved.Target.Type = gadgetType
		if issues := r.engine.LoadPacks(demo, []check.Pack{{Schema: check.PackSchema, Checks: []check.Check{moved, other}}}); len(issues) != 0 {
			t.Fatal(issues)
		}
		close(held.proceed)
		r.settle()
		wantLive(t, r, connA().ID)
	})
}

// An object that changes after a scan listed it is judged by its change, with the check that the scan was for.
func TestAnObjectThatChangesBetweenTheListingAndTheScanOfARejudgeIsJudged(t *testing.T) {
	inHeldBubble(t, func(t *testing.T, r *rig, port *memports.Bindings, held *heldInputs) {
		r.load(t, busyCheck())
		r.observe(t, connA())
		r.put(connA(), "a", "b")

		r.engine.Rejudge(connA().ID, []string{"demo/widget.busy"})
		<-held.listed
		port.Set(connA().ID, "a", "load", reading(2))
		port.Set(connA().ID, "b", "load", reading(2))
		r.inputs.Put(connA(), widgetType, object("a", "replaced"))
		close(held.proceed)
		r.settle()
		wantLive(t, r, connA().ID, "demo/widget.busy|a", "demo/widget.busy|b")
	})
}

// A check whose target is a pattern judges no sensitive object, so it asks nothing of a type whose objects are.
func TestReadsLeaveOutTheSensitiveTypesOfACheckWhoseTargetIsAPattern(t *testing.T) {
	inBoundBubble(t, func(t *testing.T, r *rig, port *memports.Bindings) {
		wildcard := busyCheck()
		wildcard.ID, wildcard.Target.Type = demo+"/any.busy", "*"
		r.load(t, busyCheck(), wildcard)
		secret := object("a", "ok")
		secret.Sensitive = true
		r.inputs.Replace(connA(), widgetType, secret)
		r.inputs.Replace(connA(), gadgetType, object("g", "ok"))
		r.observe(t, connA())
		wantReadsOf(t, r, "gadget demo/any.busy", "widget demo/widget.busy")

		port.Changes()
		secret = object("h", "ok")
		secret.Sensitive = true
		r.inputs.Put(connA(), gadgetType, secret)
		wantReadsOf(t, r, "widget demo/widget.busy")
		if got := port.Changes(); !slices.Equal(got, []string{connA().ID}) {
			t.Errorf("changes of a type that turned out sensitive = %q", got)
		}
	})
}

func TestReadsLeaveOutTheTypesWhoseFactsRefuseTheCheck(t *testing.T) {
	inBoundBubble(t, func(t *testing.T, r *rig, port *memports.Bindings) {
		red := busyCheck()
		red.ID = demo + "/widget.red"
		red.When = `self.facts.color == "red" && load.value > 1.0`
		r.inputs.SetSchema(connA(), widgetType, declaredFacts(t, widgetType, "status"), nil)
		r.load(t, busyCheck(), red)
		r.observe(t, connA())
		r.put(connA(), "a")
		wantReadsOf(t, r, "widget demo/widget.busy")

		for _, step := range []struct {
			facts []string
			want  []string
		}{
			{[]string{"status", "color"}, []string{"widget demo/widget.busy", "widget demo/widget.red"}},
			{[]string{"status"}, []string{"widget demo/widget.busy"}},
		} {
			port.Changes()
			r.inputs.SetSchema(connA(), widgetType, declaredFacts(t, widgetType, step.facts...), nil)
			wantReadsOf(t, r, step.want...)
			if got := port.Changes(); !slices.Equal(got, []string{connA().ID}) {
				t.Errorf("changes of the facts %q = %q", step.facts, got)
			}
		}
	})
}

func TestThePortHearsOnceOfATypeThatIsFirstSeenThroughAChange(t *testing.T) {
	inBoundBubble(t, func(t *testing.T, r *rig, port *memports.Bindings) {
		r.load(t, busyCheck())
		r.observe(t, connA())
		port.Changes()
		r.put(connA(), "a")
		if got := port.Changes(); !slices.Equal(got, []string{connA().ID}) {
			t.Errorf("changes of the first object = %q", got)
		}
		r.put(connA(), "b")
		if got := port.Changes(); len(got) != 0 {
			t.Errorf("changes of the second object = %q", got)
		}
	})
}

func TestThePortHearsOfAWithdrawnTypeOnceItsReadsAreGone(t *testing.T) {
	inBoundBubble(t, func(t *testing.T, r *rig, port *memports.Bindings) {
		r.load(t, busyCheck())
		r.observe(t, connA())
		r.put(connA(), "a")
		port.Changes()

		r.engine.WithdrawType(connA().ID, widgetType, nil)

		wantReadsOf(t, r)
		if got := port.Changes(); !slices.Equal(got, []string{connA().ID}) {
			t.Errorf("changes of a withdrawn type = %q", got)
		}
	})
}

// A window over the most that a binding may look back is a setting that the engine does not take: it is never asked for,
// and never counted against the check.
func TestAWindowThatIsTooLongIsNotTakenFromTheSettings(t *testing.T) {
	inBoundBubble(t, func(t *testing.T, r *rig, _ *memports.Bindings) {
		windowed := windowedCheck()
		tooLong := map[string]json.RawMessage{"window": []byte(`"2h"`)}
		r.settings.SetParams(connB().ID, windowed.ID, tooLong)
		r.load(t, windowed)
		for _, connection := range []checks.Connection{connA(), connB()} {
			r.observe(t, connection)
			r.put(connection, "a", "b", "c")
		}

		r.settings.SetParams(connA().ID, windowed.ID, tooLong)
		r.settle()

		if got := r.engine.Reads(connA().ID); len(got) != 1 || got[0].Window != 10*time.Minute {
			t.Errorf("reads after a window that is too long = %v, want the run it had", got)
		}
		if got := r.engine.Reads(connB().ID); len(got) != 0 {
			t.Errorf("reads of a check that never had a window it could run with = %v", got)
		}
		for _, call := range r.sink.Calls() {
			if call.Quarantined != nil {
				t.Errorf("quarantined: %v", *call.Quarantined)
			}
		}
	})
}

func TestAClosedEngineAsksForNothing(t *testing.T) {
	inBoundBubble(t, func(t *testing.T, r *rig, _ *memports.Bindings) {
		r.load(t, busyCheck())
		r.observe(t, connA())
		r.put(connA(), "a")
		closeEngine(t, r.engine)
		if got := r.engine.Reads(connA().ID); got != nil {
			t.Errorf("reads of a closed engine = %v", got)
		}
	})
}

// A scan that listed a type before it was withdrawn judges nothing of what it listed, so that nothing of the type as it
// was comes back.
func TestAScanThatListedAWithdrawnTypeBeforeJudgesNothingOfIt(t *testing.T) {
	inHeldBubble(t, func(t *testing.T, r *rig, port *memports.Bindings, held *heldInputs) {
		failed := busyCheck()
		failed.When = `self.facts.status == "failed" && load.value > 1.0`
		port.Set(connA().ID, "a", "load", reading(2))
		r.load(t, failed)
		r.observe(t, connA())
		r.inputs.Put(connA(), widgetType, object("a", "failed"))
		r.settle()
		wantLive(t, r, connA().ID, "demo/widget.busy|a")

		r.engine.Rejudge(connA().ID, []string{failed.ID})
		<-held.listed
		r.engine.Rejudge(connA().ID, []string{failed.ID})
		r.inputs.Reset(connA(), widgetType)
		r.engine.WithdrawType(connA().ID, widgetType, nil)
		r.inputs.Replace(connA(), widgetType, object("a", "ok"))
		close(held.proceed)
		r.settle()
		wantLive(t, r, connA().ID)
	})
}

// A type that was heard of before its facts were declared is heard of again when they are: they may refuse a check.
func TestThePortHearsWhenTheFirstDeclarationOfATypeComesLater(t *testing.T) {
	inBoundBubble(t, func(t *testing.T, r *rig, port *memports.Bindings) {
		red := busyCheck()
		red.ID = demo + "/widget.red"
		red.When = `self.facts.color == "red" && load.value > 1.0`
		r.load(t, red)
		r.observe(t, connA())
		r.inputs.SetSchema(connA(), widgetType, declaredFacts(t, widgetType, "status"), nil)
		r.inputs.Reset(connA(), widgetType)
		wantReadsOf(t, r, "widget demo/widget.red")
		port.Changes()

		r.put(connA(), "a")
		wantReadsOf(t, r)
		if got := port.Changes(); !slices.Equal(got, []string{connA().ID}) {
			t.Errorf("changes of the first declaration = %q", got)
		}
	})
}

// A window that a check could not read with is refused before it is saved, in words.
func TestParamsThatGiveABindingNoWindowAreNotToBeSaved(t *testing.T) {
	inBoundBubble(t, func(t *testing.T, r *rig, _ *memports.Bindings) {
		windowed := windowedCheck()
		r.load(t, windowed)
		wantRefusals(t, r.engine, windowed.ID)
	})
}

func wantRefusals(t *testing.T, engine *checks.Engine, id string) {
	t.Helper()
	for value, want := range map[string]string{
		`"30m"`:  "",
		`"1h"`:   "",
		`"2h"`:   "a window looks back further than a binding may: at most 1h0m0s",
		`"soon"`: "a window is not a duration above zero",
		`"-5m"`:  "a window is not a duration above zero",
		`5`:      "the value of a param does not satisfy its schema",
	} {
		got := ""
		if err := engine.ValidateParams(id, map[string]json.RawMessage{"window": []byte(value)}); err != nil {
			got = err.Error()
		}
		if got != want {
			t.Errorf("window %s: %q, want %q", value, got, want)
		}
	}
	if err := engine.ValidateParams(demo+"/no.such.check", nil); err == nil || err.Error() != "no check of this id is loaded" {
		t.Errorf("params of a check that is not loaded: %v", err)
	}
}
