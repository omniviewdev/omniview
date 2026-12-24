package checks_test

import (
	"encoding/json"
	"slices"
	"strconv"
	"testing"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/checks/memports"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	"github.com/omniviewdev/plugin-sdk/pkg/check/eval"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// widgetFacts types the facts of widgets that declare a status and no other fact.
func widgetFacts(t *testing.T) eval.Env {
	t.Helper()
	facts, err := eval.NewFacts(resourcev2.ResourceType{
		Type:  widgetType,
		Facts: []resourcev2.FactField{{Name: "status", Kind: resourcev2.FactKindString}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return eval.Env{Facts: facts, Body: nil}
}

// A fact that the type does not declare refuses the check for the type: it judges none of its objects, the coverage names
// the fact once, and the other checks of the plugin run.
func TestAnUndeclaredFactRefusesTheCheckForTheType(t *testing.T) {
	inBubble(t, checks.Options{}, func(t *testing.T, r *rig) {
		typo := widgetCheck()
		typo.ID = demo + "/widget.typo"
		typo.When = `self.facts.stauts == "failed" || self.facts.stauts == "gone"`
		r.load(t, typo, widgetCheck())
		r.inputs.SetSchema(connA(), widgetType, widgetFacts(t), nil)
		r.inputs.Put(connA(), widgetType, object("w1", "failed"), object("w2", "failed"))
		r.observe(t, connA())

		wantLive(t, r, "conn-a", demo+"/widget.failed|w1", demo+"/widget.failed|w2")
		for _, row := range r.engine.Coverage(connA().ID).Rows {
			switch row.Check {
			case typo.ID:
				if row.Evaluated != 0 || len(row.Refused) != 1 {
					t.Fatalf("refused check = %+v, want no evaluation and one reason", row)
				}
				if want := `when: the check reads the fact stauts, which the type does not declare`; row.Refused[0] != want {
					t.Fatalf("reason = %q, want %q", row.Refused[0], want)
				}
			default:
				if row.Evaluated != 2 || len(row.Refused) != 0 {
					t.Fatalf("other check = %+v, want 2 evaluations", row)
				}
			}
		}
	})
}

// A rule of the check format that the engine holds refuses a check when it loads, and leaves the others of its pack.
func TestAFixEligibleForAutomationWithoutRollbackIsRefused(t *testing.T) {
	inBubble(t, checks.Options{}, func(t *testing.T, r *rig) {
		unsafe := widgetCheck()
		unsafe.ID = demo + "/widget.unsafe"
		unsafe.Fixes = []check.Fix{{
			ID: "restart", Title: "Restart", Action: &check.ActionRef{Plugin: demo, ID: "restart"}, Automation: check.AutomationEligible,
		}}
		issues := r.engine.LoadPacks(demo, []check.Pack{{Schema: check.PackSchema, Checks: []check.Check{unsafe, widgetCheck()}}})
		if !slices.ContainsFunc(issues, func(i check.Issue) bool {
			return i.Check == unsafe.ID && i.Field == "fixes[0].automation" && !i.AuthorOnly
		}) {
			t.Fatalf("issues = %v, want the automation of the fix without rollback refused", issues)
		}
		r.inputs.Put(connA(), widgetType, object("w1", "failed"))
		r.observe(t, connA())
		wantLive(t, r, "conn-a", demo+"/widget.failed|w1")
	})
}

// halfFailed is the objects of one connection, every other one of which failed, and which half depends on the connection.
func halfFailed(n int) []memports.Object {
	objects := make([]memports.Object, 0, 32)
	for i := range 32 {
		value := "ok"
		if i%2 == n%2 {
			value = "failed"
		}
		objects = append(objects, object(strconv.Itoa(n)+"-"+strconv.Itoa(i), value))
	}
	return objects
}

// wantOwnEvidence asks that a connection has the 16 findings of its own failed objects, each with what its subject says.
func wantOwnEvidence(t *testing.T, r *rig, connection string) {
	t.Helper()
	found := 0
	for f := range r.engine.Findings(checks.Query{Connection: connection}).All() {
		found++
		var status string
		if err := json.Unmarshal(f.Evidence[0].Value, &status); err != nil || status != "failed" || f.Message != "status is failed" {
			t.Fatalf("%s: evidence %s, message %q", f.Key, f.Evidence[0].Value, f.Message)
		}
	}
	if found != 16 {
		t.Fatalf("%s: %d findings, want 16", connection, found)
	}
}

// The programs of a check are shared by the workers. Many workers judge the objects of many connections with the one
// check at once, and each finding carries what its own subject has.
func TestWorkersShareTheProgramsOfACheck(t *testing.T) {
	inBubble(t, checks.Options{Workers: 8, Turn: 1}, func(t *testing.T, r *rig) {
		c := widgetCheck()
		c.Params = nil
		c.Evidence = map[string]string{"status": "self.facts.status"}
		c.Message = "status is {evidence.status}"
		r.load(t, c)
		var connections []checks.Connection
		for n := range 8 {
			connection := checks.Connection{ID: "conn-" + strconv.Itoa(n), Provider: demo}
			connections = append(connections, connection)
			r.inputs.Put(connection, widgetType, halfFailed(n)...)
		}
		for _, connection := range connections {
			go func() {
				if err := r.engine.Observe(connection); err != nil {
					t.Error(err)
				}
			}()
		}
		r.settle()
		for _, connection := range connections {
			wantOwnEvidence(t, r, connection.ID)
		}
	})
}
