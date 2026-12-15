package checks_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/checks/memports"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// heavyCheck is a check that spends more than the cost limit of one evaluation on an object whose list holds 64 names: three
// nested comprehensions that run 64 cubed times.
func heavyCheck() check.Check {
	c := widgetCheck()
	c.ID = demo + "/widget.heavy"
	c.When = `self.facts.names.all(a, self.facts.names.all(b, self.facts.names.all(c, a + b + c != "")))`
	return c
}

// middleCheck spends a few thousand units on an object whose list holds 40 names: more than the budget of a subject in a
// pass, and far less than the limit of an evaluation.
func middleCheck() check.Check {
	c := widgetCheck()
	c.ID = demo + "/widget.middle"
	c.When = `self.facts.names.all(a, self.facts.names.all(b, a != b + "x"))`
	return c
}

func namesObject(key string, serial, names int) memports.Object {
	list := make([]string, names)
	for i := range list {
		list[i] = "n"
	}
	o := object(key, "ok")
	o.Facts["names"] = resourcev2.StringsFact(list)
	o.Facts["serial"] = resourcev2.NumberFact(float64(serial))
	return o
}

func quarantines(r *rig) []checks.Quarantine {
	var out []checks.Quarantine
	for _, call := range r.sink.Calls() {
		if call.Quarantined != nil {
			out = append(out, *call.Quarantined)
		}
	}
	return out
}

func TestQuarantineAfterThreeBreachesInTenMinutes(t *testing.T) {
	inBubble(t, checks.Options{}, func(t *testing.T, r *rig) {
		r.load(t, heavyCheck(), widgetCheck())
		r.observe(t, connA())
		r.inputs.Replace(connA(), widgetType, namesObject("w1", 0, 64))
		r.inputs.Put(connA(), widgetType, object("w2", "failed"))
		// Each change of the object is an evaluation that the cost limit stops: a breach, at 0, 4 and 8 minutes.
		r.clock.Advance(4 * time.Minute)
		r.inputs.Put(connA(), widgetType, namesObject("w1", 1, 64))
		r.settle()
		if got := quarantines(r); len(got) != 0 {
			t.Fatalf("quarantined after two breaches: %v", got)
		}
		r.clock.Advance(4 * time.Minute)
		r.inputs.Put(connA(), widgetType, namesObject("w1", 2, 64))
		r.settle()
		got := quarantines(r)
		if len(got) != 1 || got[0].Check != heavyCheck().ID || got[0].Cause != checks.QuarantineBreaches || got[0].Connection != "conn-a" {
			t.Fatalf("quarantines = %+v, want the heavy check, for its breaches", got)
		}
		coverage := r.engine.Coverage("conn-a")
		if len(coverage.Quarantines) != 1 {
			t.Fatalf("coverage quarantines = %+v", coverage.Quarantines)
		}
		// The other check goes on, and a quarantined check judges nothing.
		before := r.engine.Evaluations()
		r.inputs.Put(connA(), widgetType, namesObject("w1", 9, 64))
		if got := r.engine.Evaluations() - before; got != 1 {
			t.Fatalf("evaluations after the quarantine = %d, want only the other check's", got)
		}
	})
}

func TestQuarantineBreachesLeaveTheWindow(t *testing.T) {
	inBubble(t, checks.Options{}, func(t *testing.T, r *rig) {
		r.load(t, heavyCheck())
		r.observe(t, connA())
		r.inputs.Replace(connA(), widgetType, namesObject("w1", 0, 64))
		for i := 1; i <= 2; i++ {
			r.clock.Advance(6 * time.Minute)
			r.inputs.Put(connA(), widgetType, namesObject("w1", i, 64))
		}
		r.settle()
		// Breaches at 0, 6 and 12 minutes: the first is out of the window by the third.
		if got := quarantines(r); len(got) != 0 {
			t.Fatalf("quarantined with two breaches in the window: %v", got)
		}
		r.clock.Advance(time.Minute)
		r.inputs.Put(connA(), widgetType, namesObject("w1", 3, 64))
		r.settle()
		if got := quarantines(r); len(got) != 1 {
			t.Fatalf("quarantines = %v, want one after the breaches at 6, 12 and 13 minutes", got)
		}
	})
}

func TestQuarantineMarksFindingsStaleAndReenableJudgesAgain(t *testing.T) {
	inBubble(t, checks.Options{}, func(t *testing.T, r *rig) {
		// A check that fires on an object, and then breaks its budget on the same object.
		c := widgetCheck()
		c.ID = demo + "/widget.mixed"
		c.When = `self.facts.names.size() < 70 && (self.facts.status == "failed" || self.facts.names.all(a, self.facts.names.all(b, self.facts.names.all(c, a + b + c != ""))))`
		r.load(t, c)
		first := namesObject("w1", 0, 3)
		first.Facts["status"] = resourcev2.StringFact("failed")
		r.inputs.Replace(connA(), widgetType, first)
		r.observe(t, connA())
		wantLive(t, r, "conn-a", c.ID+"|w1")
		for i := 1; i <= 3; i++ {
			o := namesObject("w1", i, 64)
			o.Facts["status"] = resourcev2.StringFact("ok")
			r.inputs.Put(connA(), widgetType, o)
		}
		r.settle()
		wantLive(t, r, "conn-a", c.ID+"|w1|stale:over-budget")

		r.engine.Reenable(c.ID, "conn-a")
		r.settle()
		if r.engine.Coverage("conn-a").Quarantines != nil {
			t.Fatal("the check is quarantined after Reenable")
		}
		// The object still breaks the budget, so the finding is still stale: nothing resolved it.
		wantLive(t, r, "conn-a", c.ID+"|w1|stale:over-budget")
		released := false
		for _, call := range r.sink.Calls() {
			released = released || call.Released != nil
		}
		if !released {
			t.Fatal("the sink was not told the quarantine ended")
		}
	})
}

func TestQuarantineWhenACheckHoldsTooManyFindings(t *testing.T) {
	inBubble(t, checks.Options{Turn: 1024}, func(t *testing.T, r *rig) {
		r.load(t, widgetCheck())
		r.inputs.Replace(connA(), widgetType, objects("w", 6000, failAll)...)
		r.observe(t, connA())
		// The check is stopped at the end of the first turn that leaves it over 5,000 findings, and the rest is skipped.
		stats := len(r.live("conn-a"))
		if stats != 5120 {
			t.Fatalf("findings = %d, want 5,120: the turn that passed %d", stats, checks.MaxOpenFindings)
		}
		got := quarantines(r)
		if len(got) != 1 || got[0].Cause != checks.QuarantineFindings {
			t.Fatalf("quarantines = %+v, want one for its findings", got)
		}
		coverage := r.engine.Coverage("conn-a")
		if len(coverage.Rows) != 1 || coverage.Rows[0].Skipped != 880 || !coverage.Rows[0].Quarantined {
			t.Fatalf("coverage = %+v, want 880 subjects skipped by a quarantined check", coverage.Rows)
		}
		for _, line := range r.live("conn-a") {
			if line[len(line)-len("|stale:over-budget"):] != "|stale:over-budget" {
				t.Fatalf("%s is not stale after the quarantine", line)
			}
		}
	})
}

func TestPassBudgetStopsACheckThatSpendsMoreThanItsShare(t *testing.T) {
	inBubble(t, checks.Options{}, func(t *testing.T, r *rig) {
		r.load(t, middleCheck(), widgetCheck())
		list := make([]memports.Object, 30)
		for i := range list {
			list[i] = namesObject(fmt.Sprintf("w-%02d", i), i, 40)
		}
		r.inputs.Replace(connA(), widgetType, list...)
		r.observe(t, connA())
		var middle, cheap checks.CoverageRow
		for _, row := range r.engine.Coverage("conn-a").Rows {
			if row.Check == middleCheck().ID {
				middle = row
			} else {
				cheap = row
			}
		}
		if middle.Skipped == 0 || middle.Skipped+middle.Evaluated != 30 || middle.Quarantined {
			t.Fatalf("the check over its budget: %+v, want some subjects skipped and none judged twice", middle)
		}
		if cheap.Skipped != 0 || cheap.Evaluated != 30 {
			t.Fatalf("the check within its budget: %+v, want all 30 judged", cheap)
		}
		// Between passes the limit of one evaluation is the only one: a change is judged though the check went over.
		before := r.engine.Evaluations()
		r.inputs.Put(connA(), widgetType, namesObject("w-29", 99, 40))
		if r.engine.Evaluations()-before != 2 {
			t.Fatalf("evaluations of one change = %d, want 2", r.engine.Evaluations()-before)
		}
	})
}
