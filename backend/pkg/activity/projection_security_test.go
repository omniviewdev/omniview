package activity

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	sdk "github.com/omniviewdev/plugin-sdk/pkg/activity"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func TestFailedProducerRetirementWithdrawsAlertFixesWithoutEditingDisk(t *testing.T) {
	s, root := newActionBaselineService(t)
	var changes []Change
	watchActionBaseline(t, s, func(_ string, change Change) { changes = append(changes, change) })
	var empty resourcev2.Value
	empty.Kind = "null"
	presentation := actionIntentPresentation(empty)
	request := presentation.Actions[0].Intent.Request
	presentation.Actions = append(presentation.Actions, resourcev2.ActivityAction{
		ID: "open", Kind: "navigate-resource", Label: "Open", Intent: nil, TaskID: "",
		Target: &resourcev2.ResourceNavigationIntent{
			PluginID: "alpha", TargetID: "record", Representation: "default", Route: request.Route, Reference: request.Reference,
		},
	})
	at := time.Unix(1800000000, 0).UTC()
	input := sdk.AlertRequest{Spec: taskSpec("Pressure"), Key: "pressure", ObservedAt: at.Format(time.RFC3339Nano)}
	input.Presentation = presentation
	prior := s.Reporter("alpha", "retiring")
	first, err := prior.UpsertAlert(t.Context(), input)
	require.NoError(t, err)
	input.Key = "other rule"
	live := s.Reporter("alpha", "other")
	other, err := live.UpsertAlert(t.Context(), input)
	require.NoError(t, err)
	require.Len(t, nativeActionView(t, s.Snapshot(), first.ID).Presentation.Actions, 2)
	before, err := root.ReadFile("activity-history.json")
	require.NoError(t, err)
	changes = nil

	restore := obstructActionProgressStore(t, root)
	err = s.RetireProducer("alpha", "retiring")
	restore()
	require.Error(t, err)
	after, err := root.ReadFile("activity-history.json")
	require.NoError(t, err)
	require.Equal(t, before, after)
	require.Len(t, changes, 1)
	require.Equal(t, other.Revision, changes[0].Revision)
	require.Empty(t, changes[0].RemovedIDs)
	require.Len(t, changes[0].Records, 1)
	assertWithdrawn := func(view Record) {
		require.Equal(t, first.ID, view.ID)
		require.Equal(t, first.Revision, view.Revision)
		require.Equal(t, stateFiring, view.Alert.State)
		require.Equal(t, presentation.Actions[1:], view.Presentation.Actions)
	}
	assertWithdrawn(changes[0].Records[0])
	assertWithdrawn(nativeActionView(t, s.Snapshot(), first.ID))

	replacement := s.Reporter("alpha", "replacement")
	sub, err := s.Subscribe("fresh window")
	require.NoError(t, err)
	assertWithdrawn(nativeActionView(t, sub.Snapshot, first.ID))
	require.Len(t, nativeActionView(t, sub.Snapshot, other.ID).Presentation.Actions, 2)
	attached, err := s.Attach("fresh window", sub.ID)
	require.NoError(t, err)
	assertWithdrawn(nativeActionView(t, attached, first.ID))

	resolved, err := replacement.ResolveAlert(t.Context(), sdk.ResolveAlertRequest{
		Key: "pressure", ObservedAt: at.Add(time.Second).Format(time.RFC3339Nano),
	})
	require.NoError(t, err)
	require.Equal(t, first.ID, resolved.ID)
	require.Equal(t, stateResolved, resolved.Alert.State)
	require.Equal(t, presentation.Actions[1:], resolved.Presentation.Actions)
	require.Equal(t, presentation.Actions[1:], nativeActionView(t, s.Snapshot(), first.ID).Presentation.Actions)
	input.Key, input.ObservedAt = "pressure", at.Add(2*time.Second).Format(time.RFC3339Nano)
	newAlert, err := replacement.UpsertAlert(t.Context(), input)
	require.NoError(t, err)
	require.Equal(t, first.ID, newAlert.ID)
	view := nativeActionView(t, s.Snapshot(), first.ID)
	require.EqualValues(t, 2, view.Alert.Occurrences)
	require.Len(t, view.Presentation.Actions, 2)
}

func TestBatchRejectionDoesNotCommitEmptyIncarnation(t *testing.T) {
	s, root := newActionBaselineService(t)
	parent, child := nativeAttemptSpec(), nativeAttemptSpec()
	child.Source.Resource = &resourcev2.ResourceNavigationIntent{
		PluginID: "alpha", TargetID: "type", Representation: "default", Route: resourcev2.AccessRoute{Connection: "cluster"},
		Reference: resourcev2.ResourceReference{
			Address:     resourcev2.ResourceAddress{Provider: "provider", Authority: "authority", Type: "type", Scope: nil, ID: "item"},
			Incarnation: new(""),
		},
	}
	before := s.Snapshot()
	_, _, err := s.BeginUserActionBatch(nativeAttemptOwner, parent, []sdk.Spec{child}, nil)
	require.Error(t, err)
	require.Equal(t, before, s.Snapshot())
	require.Equal(t, before, readActionBaselineSnapshot(t, root))
}

func TestBatchSkipIsDistinctFromDispatchedCancellation(t *testing.T) {
	s, root := newActionBaselineService(t)
	parent, children, err := s.BeginUserActionBatch(nativeAttemptOwner, taskSpec("Batch"),
		[]sdk.Spec{taskSpec("First"), taskSpec("Second")}, nil)
	require.NoError(t, err)
	_, err = s.FinishSkippedActionChild(nativeAttemptOwner, parent.ID, nil)
	require.Error(t, err)
	invalid := taskSpec("").Presentation
	_, err = s.FinishSkippedActionChild(nativeAttemptOwner, children[0].ID, &invalid)
	require.ErrorIs(t, err, ErrTaskPresentation)
	_, err = s.FinishSkippedActionChild(nativeAttemptOwner, children[0].ID, nil)
	require.NoError(t, err)
	_, err = s.ReportOwnedTask(nativeAttemptOwner, sdk.ReportTaskRequest{
		ID: children[1].ID, State: stateRunning, Presentation: children[1].Presentation, ObservedAt: "", Data: nil,
	})
	require.NoError(t, err)
	_, err = s.FinishSkippedActionChild(nativeAttemptOwner, children[1].ID, nil)
	require.Error(t, err)
	finishNativeAttempt(t, s, children[1], stateCancelled)

	reopened, err := NewService(root, nil)
	require.NoError(t, err)
	require.Nil(t, reopened.LoadFailure())
	for i, child := range children {
		view := nativeActionView(t, reopened.Snapshot(), child.ID)
		require.Equal(t, stateCancelled, view.Task.State)
		require.Equal(t, i == 0, view.BatchSkipped)
	}
}
