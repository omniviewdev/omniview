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
}

// rigOf starts the source. It is called inside a synctest bubble.
func rigOf(t *testing.T) *runsRig {
	t.Helper()
	state, err := appstate.New(appstate.WithRoot(t.TempDir()))
	require.NoError(t, err)
	service, err := activity.NewService(state.RootDir(), nil)
	require.NoError(t, err)
	rig := &runsRig{t: t, service: service, list: list(t)}
	source := sources.NewActions(sources.ActionsConfig{
		Registry: rig.list, Runs: service.TroubledRuns,
		PluginName: func(string) string { return "Fixture" },
		ConnectionName: func(_, connection string) (string, bool) {
			return "Shelf " + connection, connection == "c1"
		},
		TypeNames:  func(string, string, string) [3]string { return [3]string{"Widget"} },
		CheckTitle: func(check string) string { return map[string]string{"fixture-plugin/widget.paused": "Paused widget"}[check] },
	})
	service.OnTroubleChange(source.Changed)
	t.Cleanup(func() {
		source.Close()
		assert.NoError(t, service.Shutdown())
	})
	settle()
	return rig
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
	// Runs of one object are told apart by when they began.
	time.Sleep(time.Millisecond)
	spec := sdk.Spec{
		Presentation: resourcev2.ActivityPresentation{Title: title},
		Source:       &sdk.Source{PluginID: "fixture-plugin", ConnectionID: "c1", Resource: widget(object)},
	}
	pin := sdk.ActionPin{ID: "restart", Label: title, Effect: sdkaction.EffectWrite, Scope: string(sdkaction.ScopeInstance), Digest: strings.Repeat("a", 64)}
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
		if record.State != problems.StateResolving {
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

func TestALaterSuccessOnTheObjectRepairsTheFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := rigOf(t)
		failed := r.begin("Restart", "w1", nil)
		r.end(failed, "failed", "no")
		other := r.begin("Restart", "w2", nil)
		r.end(other, "succeeded", "")
		require.Len(t, r.open(), 1, "another object repairs nothing")

		again := r.begin("Restart", "w1", nil)
		r.end(again, "succeeded", "")

		assert.Empty(t, r.open())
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

func TestAFailedMemberOfABatchIsItsRowAndTheBatchIsNone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := rigOf(t)
		spec := func(object string) sdk.Spec {
			return sdk.Spec{
				Presentation: resourcev2.ActivityPresentation{Title: "Restart"},
				Source:       &sdk.Source{PluginID: "fixture-plugin", ConnectionID: "c1", Resource: widget(object)},
			}
		}
		parent := sdk.Spec{Presentation: resourcev2.ActivityPresentation{Title: "Restart 2"}, Source: &sdk.Source{PluginID: "fixture-plugin", ConnectionID: "c1"}}
		batch, members, err := r.service.BeginUserActionBatch(runsOwner, parent, []sdk.Spec{spec("w1"), spec("w2")}, func() error { return nil })
		require.NoError(t, err)
		r.end(members[0], "failed", "no")
		r.end(members[1], "failed", "no")
		r.end(batch, "failed", "")
		require.Len(t, r.open(), 2)
		for _, record := range r.open() {
			assert.NotEqual(t, "run:"+batch.ID, record.Key)
		}

		r.dismiss(batch)

		assert.Empty(t, r.list.Snapshot().Records, "a batch that was cleared was cleared with its members")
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
