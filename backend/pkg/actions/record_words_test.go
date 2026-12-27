package actions

import (
	"testing"

	hostactivity "github.com/omniviewdev/omniview/backend/pkg/activity"

	"github.com/stretchr/testify/require"

	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The words of a run that did not succeed are its cause. What the host said of the yes stays beside them, both in members that an older build reads.
func TestTheRecordOfAFailedRunSaysItsCauseAndNotWhoSaidYes(t *testing.T) {
	refusal := resourcev2.NewError("CONFLICT", "The budget allows no disruption.")
	fixture := newRegistryFixture(t, 1, 1)
	_, _, ctx := newPipelineGuardHub(t, fixture, nil)
	recorder := newNativeRecorderForTest(t, newRecorderTestService(t), nil)
	begin := func(note string) Recording {
		request := recorderInstanceRequest(fixture, "object", new("incarnation"))
		presentation := actionRecordPresentation(&request)
		presentation.Message = note
		recording, err := recorder.Begin(ctx, pipelineGuardPlugin, request, &presentation, "")
		require.NoError(t, err)
		return recording
	}
	words := func(recording Recording) [2]string {
		presentation := recording.Current().Presentation
		return [2]string{presentation.Message, presentation.Details}
	}
	detail := failedActionSnapshot(refusal, "request").Event.Error.Detail

	failed := begin(hostactivity.StartedFromForm)
	recordActionSnapshot(failed, failedActionSnapshot(refusal, "request"))
	require.Equal(t, [2]string{detail, hostactivity.StartedFromForm}, words(failed))

	// What a plugin said while it ran is not why it failed.
	reported := begin(hostactivity.ConfirmedInDialog)
	progress := resourcev2.ActivityPresentation{Title: "Restart", Message: "Waiting for the rollout."}
	reported.Observe(ActionSnapshot{Sequence: 1, Event: ActionEventDTO{Type: sdkaction.EventProgress, Activity: &progress}})
	reported.Observe(failedActionSnapshot(refusal, "request"))
	require.Equal(t, [2]string{detail, "Last message: Waiting for the rollout."}, words(reported))

	// The plugin's own last words are its cause.
	told := begin(hostactivity.StartedFromForm)
	final := failedActionSnapshot(refusal, "request")
	final.Event.Activity = &resourcev2.ActivityPresentation{Title: "Restart", Message: "Two Pods did not start."}
	told.Observe(final)
	require.Equal(t, [2]string{"Two Pods did not start.", detail}, words(told))

	lost := begin(hostactivity.StartedFromPage)
	lost.Observe(ActionSnapshot{Sequence: 1, Event: actionObservationLostEvent("request"), Terminal: true})
	require.Equal(t, hostactivity.StartedFromPage, words(lost)[1])
	require.NotEqual(t, hostactivity.StartedFromPage, words(lost)[0])
	require.NotEmpty(t, words(lost)[0])

	forbidden := resourcev2.NewError(actionForbiddenCode, "You may not restart this.")
	denied := begin(hostactivity.ConfirmedOnSheet)
	recordPredispatchFailure(ctx, denied, forbidden)
	require.Equal(t, [2]string{failedActionSnapshot(forbidden, "request").Event.Error.Detail, hostactivity.ConfirmedOnSheet}, words(denied))
}
