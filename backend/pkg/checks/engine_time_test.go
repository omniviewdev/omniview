package checks_test

import (
	"errors"
	"testing"
	"time"

	"cel.dev/cel-go/cel"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/checks/memports"
	"github.com/omniviewdev/omniview/backend/pkg/resourcecatalog/celtypes"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// lateCheck fires on an object once its deadline has passed. It reads the clock, in steps of 30 seconds.
func lateCheck() check.Check {
	c := widgetCheck()
	c.ID = demo + "/widget.late"
	c.Clock = "30s"
	c.When = `timestamp(self.facts.deadline) <= now`
	return c
}

func deadlineObject(key string, after time.Duration) memports.Object {
	o := object(key, "ok")
	o.Facts["deadline"] = resourcev2.StringFact(rigEpoch().Add(after).Format(time.RFC3339))
	return o
}

// Nothing is judged, nothing runs and no timer is armed while nothing changes.
func TestIdleQuiet(t *testing.T) {
	inBubble(t, checks.Options{}, func(t *testing.T, r *rig) {
		r.load(t, widgetCheck(), gadgetCheck())
		r.inputs.Replace(connA(), widgetType, objects("w", 50, evenFail)...)
		r.inputs.Replace(connA(), gadgetType, objects("g", 50, evenFail)...)
		r.observe(t, connA())
		passes, evaluations, findings := r.engine.Coverage("conn-a").Passes, r.engine.Evaluations(), len(r.live("conn-a"))
		if passes != 2 || evaluations != 100 || findings != 50 {
			t.Fatalf("after the first lists: %d passes, %d evaluations, %d findings, want 2, 100 and 50", passes, evaluations, findings)
		}
		// settle joins the scans, settings reads and sink deliveries. With no timer armed, the timer
		// goroutines must also have exited, not just blocked until Close cancels them.
		if got := r.clock.Timers(); got != 0 {
			t.Fatalf("armed timers at rest = %d, want 0", got)
		}
		r.engine.WaitForTimers()
		for range 60 {
			r.clock.Advance(time.Second)
			r.settle()
		}
		if got := r.engine.Coverage("conn-a").Passes; got != passes {
			t.Fatalf("passes after 60 seconds = %d, want %d", got, passes)
		}
		if got := r.engine.Evaluations(); got != evaluations {
			t.Fatalf("evaluations after 60 seconds = %d, want %d", got, evaluations)
		}
		if got := r.clock.Timers(); got != 0 {
			t.Fatalf("armed timers after 60 seconds = %d, want 0", got)
		}
		r.engine.WaitForTimers()
	})
}

// A check that reads the clock is the one thing that wakes the engine, once for each step and not once for each object.
func TestClockCheckIsJudgedAtItsCadence(t *testing.T) {
	inBubble(t, checks.Options{}, func(t *testing.T, r *rig) {
		r.load(t, lateCheck(), widgetCheck())
		r.inputs.Replace(connA(), widgetType,
			deadlineObject("w1", 80*time.Second), deadlineObject("w2", 200*time.Second), deadlineObject("w3", time.Hour))
		r.observe(t, connA())
		wantLive(t, r, "conn-a")
		if got := r.clock.Timers(); got != 1 {
			t.Fatalf("armed timers = %d, want the one for the step of the clock", got)
		}
		start := r.engine.Evaluations()
		passes := r.engine.Coverage("conn-a").Passes

		for _, step := range []struct {
			advance time.Duration
			live    int
		}{{30 * time.Second, 0}, {30 * time.Second, 0}, {30 * time.Second, 1}, {time.Minute, 1}, {time.Minute, 2}} {
			r.clock.Advance(step.advance)
			r.settle()
			if got := len(r.live("conn-a")); got != step.live {
				t.Fatalf("live findings after %s more = %d, want %d", step.advance, got, step.live)
			}
			if got := r.clock.Timers(); got != 1 {
				t.Fatalf("armed timers = %d, want one", got)
			}
		}
		// Five seconds on the clock are ten steps; a step is one tick, and a tick judges the three objects with the one check.
		// The advance of a minute makes one tick, not two: the engine judges at the time it is woken.
		if got := r.engine.Evaluations() - start; got != 3*5 {
			t.Fatalf("evaluations of the clock = %d, want 15: three objects, five ticks", got)
		}
		if got := r.engine.Coverage("conn-a").Passes - passes; got != 5 {
			t.Fatalf("passes of the clock = %d, want 5", got)
		}

		// Turned off, the check is not judged again, and the timer that was armed ends without arming another.
		r.settings.Enable("conn-a", lateCheck().ID, false)
		r.settle()
		r.clock.Advance(time.Minute)
		r.settle()
		if got := r.clock.Timers(); got != 0 {
			t.Fatalf("armed timers after the check turned off = %d, want 0", got)
		}
	})
}

func TestOneTimerServesASuppressionAndAClock(t *testing.T) {
	inBubble(t, checks.Options{}, func(t *testing.T, r *rig) {
		r.load(t, lateCheck(), widgetCheck())
		r.inputs.Replace(connA(), widgetType, deadlineObject("w1", time.Hour))
		r.observe(t, connA())
		r.settings.SetSuppressions("conn-a", checks.Suppression{
			ID: "s1", Scope: checks.SuppressByConnection, Reason: checks.SuppressOther, Expires: rigEpoch().Add(10 * time.Second),
		})
		r.settle()
		if got := r.clock.Timers(); got != 2 {
			t.Fatalf("armed timers = %d, want the clock's and the earlier one for the suppression", got)
		}
		r.clock.Advance(10 * time.Second)
		r.settle()
		if got := r.clock.Timers(); got != 1 {
			t.Fatalf("armed timers after the suppression ended = %d, want the clock's", got)
		}
	})
}

// The schema of a type decides how a check that reads the body is compiled. A new revision rescans those checks, and a
// schema that is not available makes them unknown, never healthy.
func TestSchemaRevisionRescansTheChecksThatReadTheBody(t *testing.T) {
	inBubble(t, checks.Options{}, func(t *testing.T, r *rig) {
		c := widgetCheck()
		c.ID, c.Needs, c.When = demo+"/widget.body", []check.Need{check.NeedBody}, `self.body.state == "bad"`
		r.load(t, c, widgetCheck())
		bad := object("w1", "ok")
		bad.Body, bad.BodyRevision = bodyOf("bad"), "1"
		good := object("w2", "ok")
		good.Body, good.BodyRevision = bodyOf("good"), "1"
		r.inputs.Replace(connA(), widgetType, bad, good)
		r.inputs.SetSchema(connA(), widgetType, environment("k1"), nil)
		r.observe(t, connA())
		wantLive(t, r, "conn-a", c.ID+"|w1")
		before := r.engine.Evaluations()

		r.inputs.SetSchema(connA(), widgetType, environment("k2"), nil)
		r.settle()
		if got := r.engine.Evaluations() - before; got != 2 {
			t.Fatalf("evaluations after a new revision = %d, want the 2 objects with the check that reads the body", got)
		}
		wantLive(t, r, "conn-a", c.ID+"|w1")

		// The same revision again, and a type without a schema, change nothing that was judged.
		r.inputs.SetSchema(connA(), widgetType, environment("k2"), nil)
		r.settle()
		if got := r.engine.Evaluations() - before; got != 2 {
			t.Fatalf("evaluations after the same revision = %d, want 2", got)
		}

		r.inputs.SetSchema(connA(), widgetType, nil, errors.New("the schema is not available"))
		r.settle()
		wantLive(t, r, "conn-a", c.ID+"|w1|stale:unavailable")
		r.inputs.SetSchema(connA(), widgetType, environment("k2"), nil)
		r.settle()
		wantLive(t, r, "conn-a", c.ID+"|w1")
	})
}

func environment(key string) *celtypes.Environment {
	return &celtypes.Environment{Options: []cel.EnvOption{cel.Variable("resource", cel.DynType)}, ContentKey: key, Revision: key}
}
