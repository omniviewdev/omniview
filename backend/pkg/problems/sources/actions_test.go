package sources_test

import (
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/activity"
	"github.com/omniviewdev/omniview/backend/pkg/problems"
	"github.com/omniviewdev/omniview/backend/pkg/problems/query"
	"github.com/omniviewdev/omniview/backend/pkg/problems/sources"
	"github.com/omniviewdev/omniview/internal/appstate"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	sdk "github.com/omniviewdev/plugin-sdk/pkg/activity"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
)

const runsOwner = "native:fixture-plugin"

// runsRig is the activity service, the list and the source over both.
type runsRig struct {
	t       *testing.T
	service *activity.Service
	list    *problems.Registry
	// authority is the one of the objects of the next runs, where it is not the fixture's.
	authority string
}

// rigOf starts the source. It is called inside a synctest bubble.
func rigOf(t *testing.T) *runsRig {
	t.Helper()
	state, err := appstate.New(appstate.WithRoot(t.TempDir()))
	require.NoError(t, err)
	rig := rigOver(t, state.RootDir())
	rig.listen()
	return rig
}

// rigOver is the activity service over root and a list, with no source yet.
func rigOver(t *testing.T, root *appstate.ScopedRoot) *runsRig {
	t.Helper()
	service, err := activity.NewService(root, nil)
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, service.Shutdown()) })
	return &runsRig{t: t, service: service, list: list(t)}
}

// listen starts the source.
func (r *runsRig) listen() {
	source := sources.NewActions(sources.ActionsConfig{
		Registry: r.list, Runs: r.service.TroubledRuns,
		PluginName: func(string) string { return "Fixture" },
		ConnectionName: func(_, connection string) (string, bool) {
			return "Shelf " + connection, connection == "c1"
		},
		TypeNames: func(string, string, string) [3]string { return [3]string{"Widget"} },
		CheckTitle: func(check string) string {
			return map[string]string{"fixture-plugin/widget.paused": "Paused widget"}[check]
		},
	})
	r.service.OnTroubleChange(source.Changed)
	r.t.Cleanup(source.Close)
	settle()
}

func findings(plugin, connection string) problems.Source {
	return problems.Source{Name: "checks", Plugin: plugin, Connection: connection}
}

func widget(id string) *resourcev2.ResourceNavigationIntent {
	return &resourcev2.ResourceNavigationIntent{
		PluginID: "fixture-plugin", TargetID: "widgets", Representation: "default", Route: resourcev2.AccessRoute{Connection: "c1"},
		Reference: resourcev2.ResourceReference{
			Address: resourcev2.ResourceAddress{
				Provider: "fixture-plugin", Authority: "authority", Type: "widgets", ID: id,
				Scope: []resourcev2.ScopeEntry{{Dimension: "zone", Value: "a"}},
			},
		},
	}
}

func (r *runsRig) begin(title, object string, origin *access.Origin) sdk.Record {
	r.t.Helper()
	return r.attempt("restart", title, object, origin)
}

func (r *runsRig) beginAction(id, title, object string) sdk.Record {
	r.t.Helper()
	return r.attempt(id, title, object, nil)
}

func (r *runsRig) attempt(id, title, object string, origin *access.Origin) sdk.Record {
	r.t.Helper()
	// Runs of one object are told apart by when they began.
	time.Sleep(time.Millisecond)
	on := widget(object)
	if r.authority != "" {
		on.Reference.Address.Authority = r.authority
	}
	spec := sdk.Spec{
		Presentation: resourcev2.ActivityPresentation{Title: title},
		Source:       &sdk.Source{PluginID: "fixture-plugin", ConnectionID: "c1", Resource: on},
	}
	pin := sdk.ActionPin{ID: id, Label: title, Effect: sdkaction.EffectWrite, Scope: string(sdkaction.ScopeInstance), Digest: strings.Repeat("a", 64)}
	record, err := r.service.BeginUserActionAttempt(runsOwner, spec, pin, "", origin)
	require.NoError(r.t, err)
	return record
}

func (r *runsRig) end(record sdk.Record, state, message string) {
	r.t.Helper()
	request := sdk.FinishTaskRequest{ID: record.ID, State: state}
	if message != "" {
		request.Presentation = &resourcev2.ActivityPresentation{Title: record.Presentation.Title, Message: message}
	}
	_, err := r.service.FinishOwnedTask(runsOwner, request)
	require.NoError(r.t, err)
	settle()
}

// report says how a run that goes on stands: reason "Stalled" is the producer's word that it is stuck.
func (r *runsRig) report(record sdk.Record, state resourcev2.ActivityState, reason, message string) {
	r.t.Helper()
	_, err := r.service.ReportOwnedTask(runsOwner, sdk.ReportTaskRequest{
		ID: record.ID, State: "running",
		Presentation: resourcev2.ActivityPresentation{
			Title: record.Presentation.Title, Message: message,
			Run: &resourcev2.ActivityRun{Phases: []resourcev2.ActivityPhase{{ID: "p", Title: "Roll out", State: state, Reason: reason}}},
		},
	})
	require.NoError(r.t, err)
	settle()
}

func (r *runsRig) dismiss(record sdk.Record) {
	r.t.Helper()
	yes := true
	_, err := r.service.SetPresentation(sdk.SetPresentationRequest{ID: record.ID, ToastDismissed: &yes})
	require.NoError(r.t, err)
	settle()
}

// open are the rows that are not cooling down.
func (r *runsRig) open() []*problems.Record {
	var out []*problems.Record
	for _, record := range r.list.Snapshot().Records {
		// One that is snoozed stays so while it clears.
		if record.State != problems.StateResolving && record.State != problems.StateSnoozed {
			out = append(out, record)
		}
	}
	return out
}

func (r *runsRig) only() *problems.Record {
	r.t.Helper()
	records := r.list.Snapshot().Records
	require.Len(r.t, records, 1)
	return records[0]
}

func TestAFailedRunIsAProblemAndGoesWhenItIsDismissed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := rigOf(t)
		run := r.begin("Restart", "w1", nil)
		settle()
		assert.Empty(t, r.list.Snapshot().Records, "a run that goes on is none")

		r.end(run, "failed", "The budget allows no disruption.")

		got := r.only()
		assert.Equal(t, sources.ActionsSource, got.Source.Name)
		assert.Equal(t, "run:"+run.ID, got.Key)
		assert.Equal(t, "action.failed", got.Class)
		assert.Equal(t, severity.Error, got.Severity)
		assert.Equal(t, "Failed", got.Label)
		assert.Equal(t, "Restart. The budget allows no disruption.", got.Title)
		assert.Equal(t, "w1", got.TargetName)
		assert.Equal(t, "Shelf c1", got.ConnectionName)
		assert.Equal(t, "Fixture", got.SourceName)
		assert.Equal(t, problems.SubjectResource, got.Subject.Kind)
		assert.Equal(t, "c1", got.Subject.Connection)
		assert.NotEmpty(t, got.Subject.AddressKey)
		require.NotNil(t, got.Subject.Reference)
		assert.Equal(t, "a", got.Labels["scope.zone"])
		assert.NotContains(t, got.Labels, "finding")

		r.dismiss(run)

		assert.Empty(t, r.list.Snapshot().Records, "one that a person cleared leaves at once")
	})
}

// The row of a connection that the host lists no such thing as goes to the plugin, and still says whose it is.
func TestARunOfAConnectionThatIsNotListedKeepsWhichItIsOf(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		state, err := appstate.New(appstate.WithRoot(t.TempDir()))
		require.NoError(t, err)
		r := rigOver(t, state.RootDir())
		source := sources.NewActions(sources.ActionsConfig{
			Registry: r.list, Runs: r.service.TroubledRuns, PluginName: func(string) string { return "Fixture" },
			ConnectionName: func(string, string) (string, bool) { return "", false },
			TypeNames:      func(string, string, string) [3]string { return [3]string{"Widget"} },
			CheckTitle:     func(string) string { return "" },
		})
		r.service.OnTroubleChange(source.Changed)
		t.Cleanup(source.Close)
		settle()
		r.end(r.begin("Restart", "w1", nil), "failed", "No.")

		got := r.only()
		assert.Equal(t, problems.SubjectPlugin, got.Subject.Kind)
		assert.Empty(t, got.Subject.Connection)
		assert.Equal(t, "c1", got.Unlisted)
	})
}

func TestAnUnknownOutcomeIsSaidAsUnknown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := rigOf(t)
		run := r.begin("Delete", "w1", nil)

		r.end(run, "unknown", "")

		got := r.only()
		assert.Equal(t, "action.unknown", got.Class)
		assert.Equal(t, "Outcome unknown", got.Label)
		assert.Equal(t, severity.Warning, got.Severity)
		assert.False(t, got.Unknown, "it was not an evaluation that could not be made")
		assert.NotContains(t, strings.ToLower(got.Title+got.Label+got.Class), "fail")
	})
}

func TestAStalledRunIsAProblemUntilItEnds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := rigOf(t)
		run := r.begin("Restart", "w1", nil)
		time.Sleep(time.Hour)
		synctest.Wait()
		assert.Empty(t, r.list.Snapshot().Records, "age alone does not make a run stuck")

		r.report(run, resourcev2.ActivityBlocked, "Stalled", "2 of 3 replaced")

		got := r.only()
		assert.Equal(t, "action.stuck", got.Class)
		assert.Equal(t, "Stalled", got.Label)
		assert.Equal(t, severity.Warning, got.Severity)
		assert.Equal(t, "Restart. 2 of 3 replaced", got.Title)

		r.end(run, "succeeded", "")

		assert.Empty(t, r.open())
		time.Sleep(2 * time.Minute)
		synctest.Wait()
		assert.Empty(t, r.list.Snapshot().Records)
		resolved, _ := r.list.Resolved(time.Time{})
		require.Len(t, resolved, 1, "it got well")
	})
}

func TestARunThatIsStalledNoMoreLeaves(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := rigOf(t)
		run := r.begin("Restart", "w1", nil)
		r.report(run, resourcev2.ActivityBlocked, "Stalled", "")
		require.Len(t, r.open(), 1)

		r.report(run, resourcev2.ActivityRunning, "", "")

		assert.Empty(t, r.open())
		assert.Equal(t, problems.StateResolving, r.only().State)
	})
}

func TestAWaitingRunIsNotStuck(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := rigOf(t)
		run := r.begin("Restart", "w1", nil)

		r.report(run, resourcev2.ActivityWaiting, "Paused", "")

		assert.Empty(t, r.list.Snapshot().Records)
	})
}

func TestAStalledRunThatFailsIsOneRowOfTheFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := rigOf(t)
		run := r.begin("Restart", "w1", nil)
		r.report(run, resourcev2.ActivityBlocked, "Stalled", "")

		r.end(run, "failed", "It did not come up.")

		assert.Equal(t, "action.failed", r.only().Class)
	})
}

func TestAStalledRunThatIsStoppedLeavesAtOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := rigOf(t)
		run := r.begin("Restart", "w1", nil)
		r.report(run, resourcev2.ActivityBlocked, "Stalled", "")

		r.end(run, "cancelled", "")

		assert.Empty(t, r.list.Snapshot().Records, "it did not get well")
	})
}

// resolved are the keys of the rows that are listed as resolved, once their cooldown has passed.
func (r *runsRig) resolved() []string {
	time.Sleep(2 * time.Minute)
	synctest.Wait()
	entries, _ := r.list.Resolved(time.Time{})
	out := []string{}
	for _, entry := range entries {
		out = append(out, entry.Record.Key)
	}
	return out
}

func TestALaterSuccessOfTheSameActionOnTheObjectResolvesTheFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := rigOf(t)
		failed := r.begin("Restart", "w1", nil)
		r.end(failed, "failed", "no")
		r.end(r.begin("Restart", "w2", nil), "succeeded", "")
		require.Len(t, r.open(), 1, "another object repairs nothing")

		r.end(r.begin("Restart", "w1", nil), "succeeded", "")

		assert.Empty(t, r.open())
		assert.Equal(t, []string{"run:" + failed.ID}, r.resolved())
	})
}

// The host issues another authority for the same object each time its connection is made.
func TestASuccessAfterTheConnectionWasMadeAgainTakesTheRow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := rigOf(t)
		r.end(r.beginAction("upgrade", "Upgrade", "w1"), "failed", "no")
		r.authority = "issued-later"
		r.end(r.beginAction("rollback", "Roll back", "w2"), "succeeded", "")
		require.Len(t, r.open(), 1, "another object repairs nothing")

		r.end(r.beginAction("rollback", "Roll back", "w1"), "succeeded", "")

		assert.Empty(t, r.open())
	})
}

// move is a person's answer that the connection reaches another system, which has an authority of its own.
func (r *runsRig) move(authority string) {
	r.t.Helper()
	time.Sleep(time.Millisecond)
	require.NoError(r.t, r.service.ConnectionMoved("fixture-plugin", "c1"))
	r.authority = authority
}

func TestASuccessInTheSystemAConnectionMovedToLeavesTheFailureInTheOneBefore(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		state, err := appstate.New(appstate.WithRoot(t.TempDir()))
		require.NoError(t, err)
		root := state.RootDir()
		r := rigOver(t, root)
		r.listen()
		inFirst := r.beginAction("upgrade", "Upgrade", "w1")
		r.end(inFirst, "failed", "no")
		inFlight := r.beginAction("roll", "Roll out", "w2")
		repaired := r.beginAction("upgrade", "Upgrade", "w3")
		r.end(repaired, "failed", "no")
		r.end(r.beginAction("rollback", "Roll back", "w3"), "succeeded", "")

		r.move("second")
		r.end(inFlight, "failed", "The connection ended.")
		for _, object := range []string{"w1", "w2"} {
			r.end(r.beginAction("rollback", "Roll back", object), "succeeded", "")
		}
		inSecond := r.beginAction("upgrade", "Upgrade", "w4")
		r.end(inSecond, "failed", "no")
		first := []string{"run:" + inFirst.ID, "run:" + inFlight.ID}
		assert.ElementsMatch(t, append([]string{"run:" + inSecond.ID}, first...), r.keys())

		// The answer to the second move is taken at the second try alone.
		r.move("third")
		r.move("third")
		r.end(r.beginAction("rollback", "Roll back", "w4"), "succeeded", "")
		assert.ElementsMatch(t, append([]string{"run:" + inSecond.ID}, first...), r.keys())
		require.NoError(t, r.service.Shutdown())

		again := rigOver(t, root)
		again.authority = "third-again"
		again.listen()
		for _, object := range []string{"w1", "w2", "w4"} {
			again.end(again.beginAction("rollback", "Roll back", object), "succeeded", "")
		}
		assert.ElementsMatch(t, append([]string{"run:" + inSecond.ID}, first...), again.keys())

		again.end(again.beginAction("upgrade", "Upgrade", "w5"), "failed", "no")
		again.authority = "third-once-more"
		again.end(again.beginAction("rollback", "Roll back", "w5"), "succeeded", "")
		assert.Len(t, again.open(), 3, "a connection that was only made again is the same system")
	})
}

func TestARunBeforeTheMovesWereKnownIsRepairedUnderItsAuthorityAlone(t *testing.T) {
	for name, damage := range map[string]func(*testing.T, *appstate.ScopedRoot){
		"none were kept": func(t *testing.T, root *appstate.ScopedRoot) {
			t.Helper()
			require.NoError(t, root.Remove("activity-moves.json"))
		},
		"they cannot be read": func(t *testing.T, root *appstate.ScopedRoot) {
			t.Helper()
			require.NoError(t, root.WriteFile("activity-moves.json", []byte(`{"version":1`), 0o600))
		},
		"one is of a time to come": func(t *testing.T, root *appstate.ScopedRoot) {
			t.Helper()
			require.NoError(t, root.WriteFile("activity-moves.json", []byte(`{"version":1,"since":"1999-01-01T00:00:00Z","moves":{"fixture-plugin":{"c1":["2999-01-01T00:00:00Z"]}}}`), 0o600))
		},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				state, err := appstate.New(appstate.WithRoot(t.TempDir()))
				require.NoError(t, err)
				root := state.RootDir()
				r := rigOver(t, root)
				r.listen()
				failed := r.beginAction("upgrade", "Upgrade", "w1")
				r.end(failed, "failed", "no")
				r.end(r.beginAction("upgrade", "Upgrade", "w3"), "failed", "no")
				require.NoError(t, r.service.Shutdown())
				damage(t, root)

				again := rigOver(t, root)
				time.Sleep(time.Millisecond)
				again.listen()
				again.end(again.beginAction("rollback", "Roll back", "w3"), "succeeded", "")
				assert.Equal(t, []string{"run:" + failed.ID}, again.keys(), "the authority is the same")
				again.authority = "issued-later"
				again.end(again.beginAction("rollback", "Roll back", "w1"), "succeeded", "")
				assert.Equal(t, []string{"run:" + failed.ID}, again.keys())

				again.end(again.beginAction("upgrade", "Upgrade", "w2"), "failed", "no")
				again.authority = "issued-last"
				again.end(again.beginAction("rollback", "Roll back", "w2"), "succeeded", "")
				assert.Len(t, again.open(), 1, "what ran since is known")
			})
		})
	}
}

func (r *runsRig) keys() []string {
	r.t.Helper()
	keys := []string{}
	for _, record := range r.open() {
		keys = append(keys, record.Key)
	}
	return keys
}

func TestASuccessOfAnotherActionTakesTheRowAndResolvesNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := rigOf(t)
		r.end(r.begin("Delete", "w1", nil), "failed", "no")

		r.end(r.beginAction("scale", "Scale", "w1"), "succeeded", "")

		assert.Empty(t, r.list.Snapshot().Records)
		assert.Empty(t, r.resolved())
	})
}

func TestARunThatFailsAfterASuccessThatBeganBeforeItEndedStays(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := rigOf(t)
		slow := r.begin("Restart", "w1", nil)
		r.report(slow, resourcev2.ActivityBlocked, "Stalled", "")
		r.end(r.beginAction("label", "Label", "w1"), "succeeded", "")
		require.Len(t, r.open(), 1, "the run is still stalled")

		r.end(slow, "failed", "It did not come up.")

		require.Len(t, r.open(), 1)
		assert.Equal(t, "action.failed", r.open()[0].Class)
	})
}

// A run that names no object, as an agent's and an automation's, repairs none and is repaired by none: two of one title
// may be on two objects.
func TestARunWithNoObjectIsNotRepairedByOneOfTheSameTitle(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := rigOf(t)
		source := sdk.Source{PluginID: "fixture-plugin", ConnectionID: "c1"}
		agent := func() sdk.Record {
			time.Sleep(time.Millisecond)
			record, err := r.service.BeginAgentTask(runsOwner, source, "Restart", "11111111-1111-4111-8111-111111111111", nil)
			require.NoError(t, err)
			return record
		}
		automation := func() sdk.Record {
			time.Sleep(time.Millisecond)
			record, err := r.service.BeginAutomationTask(runsOwner, sdk.Spec{
				Presentation: resourcev2.ActivityPresentation{Title: "Restart"}, Source: &source,
			}, "22222222-2222-4222-8222-222222222222", nil)
			require.NoError(t, err)
			return record
		}

		for _, begin := range []func() sdk.Record{agent, automation} {
			lost := begin()
			r.end(lost, "unknown", "")
			r.end(begin(), "succeeded", "")
		}

		assert.Len(t, r.open(), 2)
		assert.Empty(t, r.resolved())
	})
}

func TestTheHostsUpkeepIsNoAction(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := rigOf(t)
		record, err := r.service.BeginOwnedTask(activity.GraphHistoryOwner, sdk.Spec{
			Presentation: resourcev2.ActivityPresentation{Title: "Compact history"},
		}, nil)
		require.NoError(t, err)
		_, err = r.service.FinishOwnedTask(activity.GraphHistoryOwner, sdk.FinishTaskRequest{ID: record.ID, State: "failed"})
		require.NoError(t, err)
		settle()

		assert.Empty(t, r.list.Snapshot().Records)
	})
}

func TestAFixRunNamesItsFinding(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := rigOf(t)
		origin := &access.Origin{
			Kind: "fix", CheckID: "fixture-plugin/widget.paused", CheckVersion: "1", FindingID: "finding-1", FixID: "resume",
			EvidenceHash: strings.Repeat("b", 64),
		}
		run := r.begin("Resume", "w1", origin)

		r.end(run, "failed", "Refused.")

		got := r.only()
		assert.Equal(t, "Fix failed", got.Label)
		assert.Equal(t, "Paused widget: Resume. Refused.", got.Title)
		assert.Equal(t, "finding-1", got.Labels["finding"])
		assert.Equal(t, "fixture-plugin/widget.paused", got.Labels["check"])
		for name, value := range got.Labels {
			assert.NotContains(t, value, origin.EvidenceHash, name)
		}
	})
}

func TestARowSaysNoMoreThanTheRecord(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := rigOf(t)
		run := r.begin("Restart", "w1", nil)

		r.end(run, "failed", activity.ConfirmedInDialog)

		assert.Equal(t, "Restart", r.only().Title, "who said yes is no reason")

		other := r.begin("Restart", "w2", nil)
		r.end(other, "failed", "line one\nline two\u202e password=hunter2")
		for _, record := range r.open() {
			assert.NotContains(t, record.Title, "\n")
			assert.NotContains(t, record.Title, "\u202e")
			assert.NotContains(t, record.Title, "hunter2", "what the record redacts stays out")
		}
	})
}

func TestARunOfAPluginsOwnWorkIsNoActionRun(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := rigOf(t)
		reporter := r.service.Reporter("fixture-plugin", "generation")
		record, err := reporter.BeginTask(t.Context(), sdk.BeginTaskRequest{Spec: sdk.Spec{
			Presentation: resourcev2.ActivityPresentation{Title: "Index"},
		}})
		require.NoError(t, err)
		_, err = reporter.FinishTask(t.Context(), sdk.FinishTaskRequest{ID: record.ID, State: "failed"})
		require.NoError(t, err)
		settle()

		assert.Empty(t, r.list.Snapshot().Records)
	})
}

func TestClearingTheHistoryEmptiesTheSource(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := rigOf(t)
		r.end(r.begin("Restart", "w1", nil), "failed", "")
		r.end(r.begin("Restart", "w2", nil), "unknown", "")
		require.Len(t, r.list.Snapshot().Records, 2)

		require.NoError(t, r.service.ClearHistory())
		settle()

		assert.Empty(t, r.list.Snapshot().Records)
	})
}

func TestARetryTakesTheRowOfTheRunItReplaces(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := rigOf(t)
		first := r.begin("Restart", "w1", nil)
		r.end(first, "failed", "no")
		spec := sdk.Spec{Presentation: first.Presentation, Source: &first.Source}
		_, err := r.service.BeginUserActionAttempt(runsOwner, spec, *first.Action, first.ID, nil)
		require.NoError(t, err)
		settle()

		assert.Empty(t, r.list.Snapshot().Records)
	})
}

// batchOf begins a batch of restarts of the objects.
func (r *runsRig) batchOf(objects ...string) (sdk.Record, []sdk.Record) {
	r.t.Helper()
	time.Sleep(time.Millisecond)
	specs := make([]sdk.Spec, len(objects))
	for i, object := range objects {
		specs[i] = sdk.Spec{
			Presentation: resourcev2.ActivityPresentation{Title: "Restart"},
			Source:       &sdk.Source{PluginID: "fixture-plugin", ConnectionID: "c1", Resource: widget(object)},
		}
	}
	parent := sdk.Spec{
		Presentation: resourcev2.ActivityPresentation{Title: "Restart widgets"},
		Source:       &sdk.Source{PluginID: "fixture-plugin", ConnectionID: "c1"},
	}
	batch, members, err := r.service.BeginUserActionBatch(runsOwner, parent, specs, func() error { return nil })
	require.NoError(r.t, err)
	return batch, members
}

func TestTheFailedMembersOfABatchAreOneRowWithTheirCounts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := rigOf(t)
		batch, members := r.batchOf("w1", "w2", "w3", "w4")
		r.end(members[0], "failed", "no")
		r.end(members[1], "failed", "another reason")
		r.end(members[2], "unknown", "")
		r.end(members[3], "succeeded", "")
		r.end(batch, "failed", "")

		got := r.only()
		assert.Equal(t, "run:"+batch.ID, got.Key)
		assert.Equal(t, "Restart widgets. 2 failed, 1 outcome unknown", got.Title)
		assert.Equal(t, "action.failed", got.Class)
		assert.Equal(t, problems.SubjectConnection, got.Subject.Kind)

		r.dismiss(batch)

		assert.Empty(t, r.list.Snapshot().Records, "a batch that was cleared was cleared with its members")
		assert.Empty(t, r.resolved())
	})
}

func TestTheOneFailedMemberOfABatchIsSaidOfItsObject(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := rigOf(t)
		batch, members := r.batchOf("w1", "w2")
		r.end(members[0], "failed", "no")
		r.end(members[1], "succeeded", "")
		r.end(batch, "failed", "")

		got := r.only()
		assert.Equal(t, "run:"+batch.ID, got.Key)
		assert.Equal(t, "Restart. no", got.Title)
		assert.Equal(t, "w1", got.TargetName)
		assert.Equal(t, problems.SubjectResource, got.Subject.Kind)

		r.end(r.begin("Restart", "w1", nil), "succeeded", "")

		assert.Empty(t, r.open())
		assert.Equal(t, []string{"run:" + batch.ID}, r.resolved())
	})
}

func TestAnUnknownMemberKeepsItsBatchFromBeingSaidAsFailed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := rigOf(t)
		batch, members := r.batchOf("w1", "w2")
		r.end(members[0], "unknown", "")
		r.end(members[1], "unknown", "")
		r.end(batch, "unknown", "")

		got := r.only()
		assert.Equal(t, "Outcome unknown", got.Label)
		assert.Equal(t, "Restart widgets. 2 outcome unknown", got.Title)
	})
}

func TestASnoozedStalledRunStaysSnoozedThroughItsProgressAndNotThroughItsFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := rigOf(t)
		run := r.begin("Restart", "w1", nil)
		r.report(run, resourcev2.ActivityBlocked, "Stalled", "1 of 3 replaced")
		record := r.only()
		seen, ok := r.list.Seen(record.Source, record.Key)
		require.True(t, ok)
		require.NoError(t, r.list.SnoozeSeen(seen, time.Time{}, true))

		r.report(run, resourcev2.ActivityBlocked, "Stalled", "2 of 3 replaced")
		require.Equal(t, problems.StateSnoozed, r.only().State)

		r.end(run, "failed", "It did not come up.")

		assert.Equal(t, problems.StateOpen, r.only().State)
	})
}

// What had ended before runs were first listed here is history: no row, and no badge. A stall that goes on shows, and
// what ends later is listed, across a restart.
func TestRunsThatEndedBeforeTheyWereFirstListedAreHistory(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		state, err := appstate.New(appstate.WithRoot(t.TempDir()))
		require.NoError(t, err)
		root := state.RootDir()
		r := rigOver(t, root)
		r.end(r.begin("Restart", "w1", nil), "failed", "no")
		r.end(r.begin("Restart", "w2", nil), "unknown", "")
		stalled := r.begin("Restart", "w3", nil)
		r.report(stalled, resourcev2.ActivityBlocked, "Stalled", "")

		r.listen()

		assert.Equal(t, "run:"+stalled.ID, r.only().Key)

		r.end(stalled, "failed", "It did not come up.")
		later := r.begin("Restart", "w4", nil)
		r.end(later, "failed", "no")
		require.NoError(t, r.service.Shutdown())

		again := rigOver(t, root)
		again.listen()

		keys := []string{}
		for _, record := range again.open() {
			keys = append(keys, record.Key)
		}
		assert.ElementsMatch(t, []string{"run:" + stalled.ID, "run:" + later.ID}, keys)
	})
}

// badge is what the Problems tab counts, as the window's search of the list says it.
func (r *runsRig) badge() int {
	r.t.Helper()
	asked, err := query.Parse("-is:snoozed -is:suppressed -is:note", time.Now(), time.UTC)
	require.NoError(r.t, err)
	asked.Causes = true
	every := query.Access{Record: func(*problems.Record) bool { return true }, Source: func(problems.Source) bool { return true }}
	found, err := query.Search(r.list.Snapshot(), every, asked, "", 100)
	require.NoError(r.t, err)
	return found.Open
}

func fixOf(finding string) *access.Origin {
	return &access.Origin{
		Kind: "fix", CheckID: "fixture-plugin/widget.paused", CheckVersion: "1", FindingID: finding, FixID: "resume",
		EvidenceHash: strings.Repeat("b", 64),
	}
}

// A failed fix beside its finding is one trouble, whatever the finding's severity. It is a row of its own while the
// finding is snoozed, and when it is gone.
func TestAFailedFixAndItsFindingAreCountedOnce(t *testing.T) {
	for _, level := range []severity.Severity{severity.Error, severity.Warning} {
		synctest.Test(t, func(t *testing.T) {
			r := rigOf(t)
			of := findings("fixture-plugin", "c1")
			r.list.Publish(of, []problems.Record{{Key: "f:finding-1", Severity: level, Title: "The widget is paused"}}, nil)
			r.end(r.begin("Resume", "w1", fixOf("finding-1")), "failed", "Refused.")
			require.Len(t, r.open(), 2, "both rows stand")

			assert.Equal(t, 1, r.badge(), level)

			require.NoError(t, r.list.Snooze(of, "f:finding-1", time.Time{}))
			assert.Equal(t, 1, r.badge(), "the run alone")

			r.list.Publish(of, nil, []string{"f:finding-1"})
			settle()
			assert.Equal(t, 1, r.badge(), "the finding is gone")
			for _, record := range r.open() {
				assert.Equal(t, severity.Error, record.Severity)
			}
		})
	}
}

func TestASnoozedStalledFixStaysSnoozedThroughItsProgress(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := rigOf(t)
		run := r.begin("Resume", "w1", fixOf("finding-1"))
		r.report(run, resourcev2.ActivityBlocked, "Stalled", "1 of 3 replaced")
		record := r.only()
		require.Equal(t, "Fix stalled", record.Label)
		seen, ok := r.list.Seen(record.Source, record.Key)
		require.True(t, ok)
		require.NoError(t, r.list.SnoozeSeen(seen, time.Time{}, true))

		r.report(run, resourcev2.ActivityBlocked, "Stalled", "2 of 3 replaced")

		assert.Equal(t, problems.StateSnoozed, r.only().State)
	})
}

// A time to come was written by a wrong clock, and is no time: later failures are listed.
func TestAListingTimeToComeHidesNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		state, err := appstate.New(appstate.WithRoot(t.TempDir()))
		require.NoError(t, err)
		root := state.RootDir()
		require.NoError(t, root.WriteFile("activity-problems.json", []byte(`{"version":1,"since":"2999-01-01T00:00:00Z"}`), 0o600))
		r := rigOver(t, root)
		r.listen()

		r.end(r.begin("Restart", "w1", nil), "failed", "no")

		assert.Len(t, r.open(), 1)
	})
}

func TestARunOfAnAgentOrAnAutomationSaysItsObjectWhereTheHostWasToldIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := rigOf(t)
		source := sdk.Source{PluginID: "fixture-plugin", ConnectionID: "c1"}
		named, err := r.service.BeginAgentTask(runsOwner, source, "Restart Widget w1", "11111111-1111-4111-8111-111111111111", nil)
		require.NoError(t, err)
		r.service.NameRunObject(named.ID, "w1")
		unnamed, err := r.service.BeginAutomationTask(runsOwner, sdk.Spec{
			Presentation: resourcev2.ActivityPresentation{Title: "Restart"}, Source: &source,
		}, "22222222-2222-4222-8222-222222222222", nil)
		require.NoError(t, err)
		r.end(named, "unknown", "")
		r.end(unnamed, "failed", "")

		targets := map[string]string{}
		for _, record := range r.open() {
			targets[record.Key] = record.TargetName
			assert.Equal(t, "Shelf c1", record.ConnectionName)
		}
		assert.Equal(t, map[string]string{"run:" + named.ID: "w1", "run:" + unnamed.ID: "object not known"}, targets)
	})
}
