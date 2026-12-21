package checks_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/checks/memports"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// byOwner splits live findings, as r.live says them, into those of the checks of a plugin and those of the checks of the person.
func byOwner(lines []string) ([]string, []string) {
	var shipped, mine []string
	for _, line := range lines {
		if strings.HasPrefix(line, "user/") {
			mine = append(mine, line)
		} else {
			shipped = append(shipped, line)
		}
	}
	return shipped, mine
}

// wantStale fails the test unless every line says its finding is stale, or, for stale false, none does.
func wantStale(t *testing.T, lines []string, stale bool) {
	t.Helper()
	for _, line := range lines {
		if strings.Contains(line, "|stale:") != stale {
			t.Fatalf("%s: stale = %v, want %v", line, !stale, stale)
		}
	}
}

// budgetQuarantines returns the ids of the checks that the sink was told were quarantined, which must all be for the budget of a
// plugin on conn-a, ordered.
func budgetQuarantines(t *testing.T, r *rig) []string {
	t.Helper()
	var stopped []string
	for _, quarantine := range quarantines(r) {
		if quarantine.Cause != checks.QuarantineBudget || quarantine.Connection != "conn-a" {
			t.Fatalf("quarantine %+v, want one for the budget of a plugin", quarantine)
		}
		stopped = append(stopped, quarantine.Check)
	}
	slices.Sort(stopped)
	return stopped
}

func TestAPluginWhoseFindingsFillItsBudgetOnAConnectionIsStoppedWhole(t *testing.T) {
	inBubble(t, checks.Options{PluginFindings: 5}, func(t *testing.T, r *rig) {
		second := widgetCheck()
		second.ID = demo + "/widget.second"
		own := widgetCheck()
		own.ID = "user/widget.mine"
		r.load(t, widgetCheck(), second, own)
		r.inputs.Replace(connA(), widgetType, objects("w", 4, failAll)...)
		r.observe(t, connA())

		// Two checks that fire on four objects are eight findings. The store took five and had no room for the sixth, which
		// stopped both checks of the plugin, and their findings are not confirmed any more.
		shipped, mine := byOwner(r.live("conn-a"))
		if len(shipped) != 5 {
			t.Fatalf("the plugin holds %d findings, want the 5 of its budget: %v", len(shipped), shipped)
		}
		wantStale(t, shipped, true)
		// What a person wrote is the person's own, and has a budget of its own.
		if len(mine) != 4 {
			t.Fatalf("the findings of the person's check = %v, want four", mine)
		}
		wantStale(t, mine, false)
		if stopped := budgetQuarantines(t, r); !slices.Equal(stopped, []string{widgetCheck().ID, second.ID}) {
			t.Fatalf("quarantined checks = %v, want each check of the plugin once and none of the person's", stopped)
		}
		if coverage := r.engine.Coverage("conn-a"); len(coverage.Quarantines) != 2 {
			t.Fatalf("coverage quarantines = %+v, want the two checks of the plugin", coverage.Quarantines)
		}

		// A change of an object is judged by the check of the person and by none of the plugin.
		before := r.engine.Evaluations()
		r.inputs.Put(connA(), widgetType, object("w-0", "ok"))
		if got := r.engine.Evaluations() - before; got != 1 {
			t.Fatalf("evaluations after the quarantine = %d, want only the check of the person", got)
		}
	})
}

func TestTheResolvedFindingsOfAPluginCountAgainstItsBudget(t *testing.T) {
	inBubble(t, checks.Options{PluginFindings: 4}, func(t *testing.T, r *rig) {
		r.load(t, widgetCheck())
		r.inputs.Replace(connA(), widgetType, objects("w", 3, failAll)...)
		r.observe(t, connA())
		// The objects go. The store keeps their findings resolved, for Retention.
		r.inputs.Remove(connA(), widgetType, "w-0", "w-1", "w-2")
		r.settle()
		if stats := r.engine.Stats(); stats.Open != 0 || stats.Resolved != 3 {
			t.Fatalf("stats = %+v, want three resolved findings kept", stats)
		}
		if got := quarantines(r); len(got) != 0 {
			t.Fatalf("quarantined within the budget: %+v", got)
		}

		// There is room for one more finding, and two objects fire: the store refuses the second.
		r.inputs.Put(connA(), widgetType, objects("n", 2, failAll)...)
		r.settle()
		live := r.live("conn-a")
		if len(live) != 1 || !strings.HasSuffix(live[0], "|stale:over-budget") {
			t.Fatalf("live findings = %v, want the one that fitted, stale", live)
		}
		if stats := r.engine.Stats(); stats.Resolved != 3 {
			t.Fatalf("stats = %+v, want the resolved findings still held", stats)
		}
		if got := quarantines(r); len(got) != 1 || got[0].Cause != checks.QuarantineBudget {
			t.Fatalf("quarantines = %+v, want the one check of the plugin, for its budget", got)
		}
	})
}

func TestAnEngineThatDropsResolvedFindingsKeepsOnlyWhatIsLive(t *testing.T) {
	inBubble(t, checks.Options{PluginFindings: 3, DropResolved: true}, func(t *testing.T, r *rig) {
		r.load(t, widgetCheck())
		r.observe(t, connA())
		r.inputs.Put(connA(), widgetType, object("cleared", "failed"))
		r.inputs.Put(connA(), widgetType, object("cleared", "ok"))
		// Objects come and go one at a time, many more than the budget holds: nothing that resolved is kept, so none of them
		// takes room from the next.
		for i := range 10 {
			key := fmt.Sprintf("w-%d", i)
			r.inputs.Put(connA(), widgetType, object(key, "failed"))
			r.inputs.Remove(connA(), widgetType, key)
		}
		r.settle()
		if stats := r.engine.Stats(); stats.Open+stats.Suppressed+stats.Resolved != 0 {
			t.Fatalf("stats = %+v, want no finding held", stats)
		}
		if got := quarantines(r); len(got) != 0 {
			t.Fatalf("quarantined with no finding held: %+v", got)
		}
		// The sink heard of each of them all the same.
		kinds := r.kinds("conn-a")
		want := []checks.TransitionKind{checks.TransitionOpened, checks.TransitionCleared}
		for range 10 {
			want = append(want, checks.TransitionOpened, checks.TransitionSubjectGone)
		}
		if !slices.Equal(kinds, want) {
			t.Fatalf("transitions = %v, want %v", kinds, want)
		}
		// A finding that fires again opens as a new one: there is no history to reopen.
		r.inputs.Put(connA(), widgetType, object("cleared", "failed"))
		r.settle()
		wantLive(t, r, "conn-a", widgetCheck().ID+"|cleared")
		if finding := r.engine.Findings(checks.Query{}).At(0); finding.Count != 1 {
			t.Fatalf("finding opened %d times, want 1", finding.Count)
		}
	})
}

// A check with Each gives one evaluation for each part of a subject. A turn ends when it holds as many evaluations as the
// turn allows, and not as many subjects: what it holds is what the store has to take in one hold of its lock, and a list of
// 256 parts for each of 4,096 subjects is a million findings.
func TestATurnCountsEachPartOfASubjectAsAnEvaluation(t *testing.T) {
	inBubble(t, checks.Options{Turn: 4, PluginFindings: 5}, func(t *testing.T, r *rig) {
		tags := widgetCheck()
		tags.ID = demo + "/widget.tags"
		tags.When = `t.startsWith("bad")`
		tags.Each = &check.Each{In: "self.facts.tags", As: "t", Key: "t", Part: "tag"}
		tags.Message = "tag {t} is bad"
		r.load(t, tags)
		list := make([]memports.Object, 100)
		for i := range list {
			list[i] = object(fmt.Sprintf("w-%02d", i), "ok")
			list[i].Facts["tags"] = resourcev2.StringsFact([]string{"bad-a", "bad-b", "bad-c"})
		}
		r.inputs.Replace(connA(), widgetType, list...)
		r.observe(t, connA())

		// Three parts for each subject: the turn of four ends after the second subject, whose third part the store has no room
		// for, and the check is stopped before the third is judged.
		if got := r.engine.Evaluations(); got != 2 {
			t.Fatalf("subjects judged = %d, want the 2 that a turn of four evaluations holds", got)
		}
		if live := r.live("conn-a"); len(live) != 5 {
			t.Fatalf("findings = %d, want the 5 of the budget: %v", len(live), live)
		}
		coverage := r.engine.Coverage("conn-a")
		if len(coverage.Rows) != 1 || coverage.Rows[0].Skipped != 98 || !coverage.Rows[0].Quarantined {
			t.Fatalf("coverage = %+v, want 98 subjects skipped by a quarantined check", coverage.Rows)
		}
	})
}
