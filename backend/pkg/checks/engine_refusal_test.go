package checks_test

import (
	"strconv"
	"strings"
	"testing"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/plugin-sdk/pkg/check/eval"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func declaredFacts(t *testing.T, typ string, names ...string) eval.Env {
	t.Helper()
	described := resourcev2.ResourceType{Type: typ}
	for _, name := range names {
		described.Facts = append(described.Facts, resourcev2.FactField{Name: name, Kind: resourcev2.FactKindString})
	}
	facts, err := eval.NewFacts(described)
	if err != nil {
		t.Fatal(err)
	}
	return eval.Env{Facts: facts, Body: nil}
}

// A check that the facts of one type come to refuse confirms nothing there: its findings on that type are stale, and
// those on other types stay. A new version of a check that reads what a type does not declare does the same.
func TestTheFindingsOfARefusedCheckGoStale(t *testing.T) {
	inBubble(t, checks.Options{}, func(t *testing.T, r *rig) {
		c := widgetCheck()
		c.Target.Type = "*"
		r.load(t, c)
		r.inputs.SetSchema(connA(), widgetType, declaredFacts(t, widgetType, "status"), nil)
		r.inputs.SetSchema(connA(), gadgetType, declaredFacts(t, gadgetType, "status"), nil)
		r.inputs.Put(connA(), widgetType, object("w1", "failed"))
		r.inputs.Put(connA(), gadgetType, object("g1", "failed"))
		r.observe(t, connA())
		wantLive(t, r, "conn-a", c.ID+"|g1", c.ID+"|w1")

		r.inputs.SetSchema(connA(), widgetType, declaredFacts(t, widgetType, "other"), nil)
		r.settle()
		wantLive(t, r, "conn-a", c.ID+"|g1", c.ID+"|w1|stale:invalid")
		// The check ran nothing on the type: its stale findings are no evaluations.
		for _, row := range r.engine.Coverage(connA().ID).Rows {
			if row.Type == widgetType && (row.Evaluated != 0 || len(row.Unknown) != 0) {
				t.Errorf("row of the refused type = %+v, want no evaluation", row)
			}
		}
		// A relist and its list say nothing new of a finding that is stale because its check is refused.
		steps := r.transitions(t, connA(), "w1")
		r.inputs.Reset(connA(), widgetType)
		r.inputs.Replace(connA(), widgetType, object("w1", "failed"))
		r.settle()
		if got := r.transitions(t, connA(), "w1"); got != steps {
			t.Errorf("a relist added %d transitions to a finding of a refused check", got-steps)
		}
		wantLive(t, r, "conn-a", c.ID+"|g1", c.ID+"|w1|stale:invalid")

		r.inputs.SetSchema(connA(), widgetType, declaredFacts(t, widgetType, "status"), nil)
		r.settle()
		wantLive(t, r, "conn-a", c.ID+"|g1", c.ID+"|w1")

		next := c
		next.Version = "1.1.0"
		next.When = `self.facts.stauts == "failed"`
		r.load(t, next)
		wantLive(t, r, "conn-a", c.ID+"|g1|stale:invalid", c.ID+"|w1|stale:invalid")
	})
}

// transitions counts the transitions of the one finding on a subject.
func (r *rig) transitions(t *testing.T, connection checks.Connection, key string) int {
	t.Helper()
	for f := range r.engine.Findings(checks.Query{Connection: connection.ID}).All() {
		if f.Key == key {
			return len(f.Transitions)
		}
	}
	t.Fatalf("no finding on %s", key)
	return 0
}

// A type that is first seen through a change of an object, not a list, says its refusals too.
func TestATypeFirstSeenThroughAChangeSaysItsRefusals(t *testing.T) {
	inBubble(t, checks.Options{}, func(t *testing.T, r *rig) {
		c := widgetCheck()
		r.load(t, c)
		r.observe(t, connA())
		r.inputs.SetSchema(connA(), widgetType, declaredFacts(t, widgetType, "other"), nil)
		r.inputs.Put(connA(), widgetType, object("w1", "failed"))
		r.settle()

		rows := r.engine.Coverage(connA().ID).Rows
		if len(rows) != 1 || len(rows[0].Refused) != 1 {
			t.Fatalf("rows = %+v, want the refusal", rows)
		}
	})
}

// A refusal is said once for each fact, whatever the number of expressions that read it, and a type with no object says
// it too.
func TestARefusalIsOneReasonForEachFact(t *testing.T) {
	inBubble(t, checks.Options{}, func(t *testing.T, r *rig) {
		typo := widgetCheck()
		typo.When = `self.facts.stauts == "failed"`
		typo.Evidence = map[string]string{"a": "self.facts.stauts", "b": "self.facts.stauts"}
		many := widgetCheck()
		many.ID = demo + "/widget.many"
		terms := make([]string, 70)
		for i := range terms {
			terms[i] = "has(self.facts.f" + strconv.Itoa(i) + ")"
		}
		many.When = strings.Join(terms, " || ")
		r.load(t, typo, many)
		r.inputs.SetSchema(connA(), widgetType, declaredFacts(t, widgetType, "status"), nil)
		r.observe(t, connA())

		rows := r.engine.Coverage(connA().ID).Rows
		if len(rows) != 2 {
			t.Fatalf("rows = %+v, want one for each refused check", rows)
		}
		for _, row := range rows {
			if row.Check == typo.ID && len(row.Refused) != 1 {
				t.Errorf("reasons = %q, want one", row.Refused)
			}
			for _, reason := range row.Refused {
				if strings.HasPrefix(reason, ": ") {
					t.Errorf("reason %q names an empty field", reason)
				}
			}
		}
	})
}
