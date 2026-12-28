package resource_test

import (
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/checks"
	checksdesktop "github.com/omniviewdev/omniview/backend/pkg/checks/desktop"
	"github.com/omniviewdev/omniview/backend/pkg/checks/fix"
	"github.com/omniviewdev/omniview/backend/pkg/checks/hostactions"
	"github.com/omniviewdev/omniview/backend/pkg/checks/problemsource"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	"github.com/omniviewdev/omniview/backend/pkg/problems"
	problemsdesktop "github.com/omniviewdev/omniview/backend/pkg/problems/desktop"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
)

// journey is a window over the checks, their fixes, the list of problems and the host's actions, composed as main
// composes them, on a clock that the test moves.
type journey struct {
	repairWindow
	list     *problemsdesktop.Service
	registry *problems.Registry
	actions  *actions.Service
}

func newJourney(t *testing.T) journey {
	t.Helper()
	rig := resource.NewRepairRig(t, ordinaryChange())
	registry := problems.New(nil)
	t.Cleanup(registry.Close)
	source := problemsource.New(problemsource.Config{
		Host: rig.Host, Registry: registry, Checks: rig.Host.Engine().Checks, Damaged: rig.CheckStore().Damaged,
		Background: func() bool { return true }, Holding: nil,
	})
	t.Cleanup(source.Close)
	rig.Host.OnChange(source.Changed)
	list, err := problemsdesktop.New(problemsdesktop.Config{
		Registry: registry, Windows: rig.Windows, Host: rig.Host,
		Checks: func() ([]problemsdesktop.Read, bool) {
			var reads []problemsdesktop.Read
			for _, one := range rig.Host.Reads() {
				reads = append(reads, problemsdesktop.Read{Plugin: one.PluginID, Connection: one.Connection, Answered: one.Answered, Off: one.Off})
			}
			return reads, source.Behind("", "")
		},
		FollowChecks: source.Follow, Behind: source.Behind, Emit: func(string, string) {},
	})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, list.ServiceShutdown()) })

	catalog := actions.NewHostCatalog()
	t.Cleanup(catalog.Close)
	entries, err := hostactions.Entries(hostactions.Config{Store: rig.CheckStore(), Host: rig.Host, Engine: rig.Host.Engine(), Clock: checks.SystemClock()})
	require.NoError(t, err)
	for _, entry := range append(entries, problemsdesktop.SnoozeEntry(list)) {
		require.NoError(t, catalog.RegisterHub(entry))
	}

	fixes := windowFixes(t, rig.Host)
	service, err := checksdesktop.New(checksdesktop.Config{
		Engine: rig.Host.Engine(), Host: rig.Host, Settings: rig.CheckStore(), Packs: noPacks{}, Windows: rig.Windows,
		Events: checksdesktop.NewEvents(func(string, string) {}), Fixes: fixes,
		Press: noPress,
	})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, service.ServiceShutdown()) })
	j := journey{repairWindow: repairWindow{RepairRig: rig, service: service, of: ""}, list: list, registry: registry, actions: rig.HostActions(catalog)}
	j.of = rig.Find(t)
	return j
}

// after lets this long pass, and what it woke be done.
func after(wait time.Duration) {
	time.Sleep(wait)
	synctest.Wait()
}

// rows are the problems that a search finds.
func (j journey) rows(t *testing.T, query string) []problemsdesktop.Row {
	t.Helper()
	after(time.Second)
	answer, err := j.list.Search(j.Window, `{"query":"`+query+`"}`)
	require.NoError(t, err)
	return answer.Rows
}

// resolved is how many problems the list has said are resolved.
func (j journey) resolved() int {
	resolved, _ := j.registry.Resolved(time.Time{})
	return len(resolved)
}

// ask runs a host action, of which the person is asked once.
func (j journey) ask(t *testing.T, action, input string) {
	t.Helper()
	asked := len(j.Asked)
	_, err := j.actions.Run(j.Window, "omniview", "host", `{"action":"`+action+`","input":{`+input+`}}`)
	require.NoError(t, err)
	require.Len(t, j.Asked, asked+1)
	after(time.Second)
}

func (j journey) run(t *testing.T) checksdesktop.FixRun {
	t.Helper()
	fixes, err := j.service.Fixes(j.Window, "{"+j.of+"}")
	require.NoError(t, err)
	require.NotEmpty(t, fixes.Runs)
	return fixes.Runs[len(fixes.Runs)-1]
}

const ofConnection = `"plugin":"p1","connection":"conn-1"`

// The journey of one finding: found, searched, previewed, refused where the offer is stale, fixed without clearing,
// fixed and cleared, rolled back, snoozed, suppressed, its check turned off and its connection stopped.
func TestAFindingFromItsFirstSightToTheStopOfItsConnection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		j := newJourney(t)

		open := j.rows(t, "is:open")
		require.Len(t, open, 1)
		assert.Equal(t, "Body", open[0].Title)
		assert.Len(t, j.rows(t, "severity:warning body"), 1)

		stale := j.offer(t)
		require.Zero(t, j.DryRuns(), "offers ask the plugin for no dry run")
		previewed, err := j.service.PreviewFix(j.Window, "{"+j.of+`,"fix":"repair"}`)
		require.NoError(t, err)
		require.EqualValues(t, 1, j.DryRuns(), "a preview is one dry run")
		assert.Equal(t, string(checks.ProjectedClear), previewed.Projected)

		// The object is another one under its name: the offer that was read is not applied.
		j.Holding("uid-2", "broken")
		refused, err := j.apply(stale)
		require.NoError(t, err)
		require.NotNil(t, refused.Fresh)
		require.Zero(t, j.Writes())
		require.Empty(t, j.Asked)
		require.EqualValues(t, 1, j.DryRuns())

		// The write is made and the object stays broken.
		_, err = j.apply(j.offer(t))
		require.NoError(t, err)
		require.Len(t, j.Asked, 1)
		assert.Contains(t, notesOf(j.Asked[0]), "Projected: this change clears the finding.")
		require.EqualValues(t, 1, j.Writes())
		require.EqualValues(t, 3, j.DryRuns(), "an approved apply is two dry runs and one write")
		assert.Equal(t, string(fix.StateVerifying), j.run(t).State)
		after(10 * time.Minute)
		assert.Equal(t, string(fix.StateNotCleared), j.run(t).State)
		assert.Len(t, j.rows(t, "is:open"), 1)

		// The write is made and the check clears.
		applied, err := j.apply(j.offer(t))
		require.NoError(t, err)
		j.Holding("uid-2", "fine")
		after(time.Second)
		assert.Equal(t, string(fix.StateCleared), j.run(t).State)
		after(10 * time.Minute)
		assert.Empty(t, j.rows(t, "is:open"))

		// A rollback is a run that is asked about, and the finding is back.
		j.Holds(resource.CheckBodyOf("fine"))
		j.Previews(sdkaction.Change{Path: "/spec/mode", Op: sdkaction.ChangeReplace, Before: `"fine"`, After: `"broken"`})
		_, err = j.service.Rollback(j.Window, `{`+ofConnection+`,"run":"`+applied.Record+`"}`)
		require.NoError(t, err)
		synctest.Wait()
		require.Len(t, j.Asked, 3)
		require.EqualValues(t, 3, j.Writes(), "a rollback is one write")
		require.EqualValues(t, 7, j.DryRuns(), "and two dry runs")
		j.Holding("uid-2", "broken")
		assert.Equal(t, string(fix.StateRolledBack), j.run(t).State)
		back := j.rows(t, "is:open")
		require.Len(t, back, 1)

		j.ask(t, problemsdesktop.SnoozeID, `"id":"`+back[0].ID+`"`)
		assert.Empty(t, j.rows(t, "is:open -is:snoozed"))
		assert.Len(t, j.rows(t, "is:snoozed"), 1)

		j.ask(t, "omniview/checks.suppress.v1", ofConnection+`,"finding":"`+findingOf(j.of)+`","scope":"finding","reason":"accepted-risk"`)
		assert.Len(t, j.rows(t, "is:suppressed"), 1)

		// What leaves because nobody looks any more is not said to be resolved.
		resolved := j.resolved()
		j.ask(t, "omniview/checks.set_enabled.v1", ofConnection+`,"check":"p1/broken","enabled":false`)
		after(10 * time.Minute)
		assert.Empty(t, j.rows(t, ""))
		assert.Equal(t, resolved, j.resolved())

		j.ask(t, "omniview/checks.set_enabled.v1", ofConnection+`,"check":"p1/broken","enabled":true`)
		j.Lists(t, "uid-2", "broken")
		require.Len(t, j.rows(t, "is:suppressed"), 1, "the check is on again, and its finding still suppressed")
		j.Stop()
		after(10 * time.Minute)
		assert.Empty(t, j.rows(t, ""))
		assert.Equal(t, resolved, j.resolved(), "nothing of a stopped connection reads as fixed")
		offers, err := j.service.Offers(j.Window, "{"+j.of+"}")
		require.NoError(t, err)
		assert.Equal(t, string(checks.JudgeUnproven), offers.State)
		assert.Equal(t, string(checks.JudgeStopped), offers.Unproven)
	})
}

// findingOf is the finding that a request names.
func findingOf(of string) string {
	_, id, _ := strings.Cut(of, `"id":"`)
	return strings.TrimSuffix(id, `"`)
}

func notesOf(question access.Confirmation) []string {
	var notes []string
	for _, note := range question.Context.Notes {
		notes = append(notes, note.Text)
	}
	return notes
}
