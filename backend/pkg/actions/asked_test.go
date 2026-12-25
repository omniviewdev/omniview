package actions

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	hostactivity "github.com/omniviewdev/omniview/backend/pkg/activity"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"
)

type askedRig struct {
	service  *Service
	window   context.Context
	provider *pipelineGuardProvider
	request  resourcev2.ActionRequest
	apart    int
	records  *hostactivity.Service
}

// newAskedRig is a window's service over one action of the given effect, confirmation or not, with an approver apart that counts its questions and approves them.
func newAskedRig(t *testing.T, effect sdkaction.Effect, confirms bool) *askedRig {
	t.Helper()
	fixture := newRegistryFixture(t, 1, 1)
	requireActionConsent(fixture, false, effect)
	if !confirms {
		fixture.list[0].Confirmation = nil
	}
	hub, provider, _ := newPipelineGuardHub(t, fixture, nil)
	rig := &askedRig{provider: provider, request: pipelineGuardRequest(fixture), records: usePipelineGuardRecorder(t, hub)}
	hub.SetBroker(NewBroker(pipelineConsentApprover(func(context.Context, access.Confirmation) (bool, error) {
		rig.apart++
		return true, nil
	})))
	first := &wailsDeleteWindow{id: 1}
	realm := invocation.NewWindowRealm(nil, invocation.WithNativeWindowCreation(func(add func(application.Window)) { add(first) }))
	controller := hubLanes{wailsLaneController: &wailsLaneController{Hub: hub}}
	controller.hub = hub
	rig.service = NewService(&controller, invocation.NewAuthenticatedWindows(realm), nil, NewHostCatalog())
	rig.window = invocation.WithNativeWindowID(context.WithValue(t.Context(), application.WindowKey, first), first.ID())
	return rig
}

func (r *askedRig) encoded(t *testing.T) string {
	t.Helper()
	encoded, err := json.Marshal(r.request)
	require.NoError(t, err)
	return string(encoded)
}

// The host refuses a run that needs the person's yes and has none: the window is answered with the question, and nothing runs.
func TestARunThatNeedsAYesAnswersTheQuestionAndRunsNothing(t *testing.T) {
	rig := newAskedRig(t, sdkaction.EffectDestructive, true)
	encoded := rig.encoded(t)

	answer, err := rig.service.Run(rig.window, pipelineGuardPlugin, laneUnary, encoded)
	require.NoError(t, err)
	require.NotNil(t, answer.Question)
	require.NotEmpty(t, answer.Question.ID)
	require.NotEmpty(t, answer.Question.Title)
	require.NotEmpty(t, answer.Question.Label)
	require.True(t, answer.Question.Destructive)
	require.Zero(t, rig.apart, "a window's own run asks no window apart")
	require.Zero(t, int(rig.provider.dispatches.Load()))

	ran, err := rig.service.RunApproved(rig.window, pipelineGuardPlugin, laneUnary, encoded, answer.Question.ID)
	require.NoError(t, err)
	require.Nil(t, ran.Question)
	require.Equal(t, 1, int(rig.provider.dispatches.Load()))

	// A question is good once.
	again, err := rig.service.RunApproved(rig.window, pipelineGuardPlugin, laneUnary, encoded, answer.Question.ID)
	require.NoError(t, err)
	require.NotNil(t, again.Question)
	require.Equal(t, 1, int(rig.provider.dispatches.Load()))
}

// A yes is for what was asked: the same question with another input is a new question.
func TestAYesIsBoundToWhatWasAsked(t *testing.T) {
	rig := newAskedRig(t, sdkaction.EffectDestructive, true)
	answer, err := rig.service.Run(rig.window, pipelineGuardPlugin, laneUnary, rig.encoded(t))
	require.NoError(t, err)
	require.NotNil(t, answer.Question)

	// What is sent with the yes is not what was asked.
	other, err := rig.service.RunApproved(rig.window, pipelineGuardPlugin, laneUnary, rig.encoded(t)+" ", answer.Question.ID)
	require.NoError(t, err)
	require.NotNil(t, other.Question)
	require.Zero(t, int(rig.provider.dispatches.Load()))
}

// A form's button is the yes; a change that needs none runs on its press.
func TestAFormsButtonAndAChangeThatNeedsNoYesRunAtOnce(t *testing.T) {
	rig := newAskedRig(t, sdkaction.EffectDestructive, true)
	ran, err := rig.service.RunApproved(rig.window, pipelineGuardPlugin, laneUnary, rig.encoded(t), "")
	require.NoError(t, err)
	require.Nil(t, ran.Question)

	plain := newAskedRig(t, sdkaction.EffectWrite, false)
	ran, err = plain.service.Run(plain.window, pipelineGuardPlugin, laneUnary, plain.encoded(t))
	require.NoError(t, err)
	require.Nil(t, ran.Question)
	require.Zero(t, rig.apart+plain.apart)
}

// A page fills an action's parameters itself: that is no form, hidden action or not, and its run from the page in front is asked in the window.
func TestAPagesOwnRunThatNeedsAYesIsAsked(t *testing.T) {
	rig := newAskedRig(t, sdkaction.EffectWrite, true)
	answer, err := rig.service.Run(rig.window, pipelineGuardPlugin, laneFront, rig.encoded(t))
	require.NoError(t, err)
	require.NotNil(t, answer.Question)
	require.Zero(t, int(rig.provider.dispatches.Load()))
}

// The rails of a page's change that needs no yes: from the page in front it just runs; from a page the person is not at, and past a burst, it is asked in a window apart.
func TestAPagesChangeRunsUnaskedOnlyInFrontAndNotInABurst(t *testing.T) {
	rig := newAskedRig(t, sdkaction.EffectWrite, false)
	_, err := rig.service.Run(rig.window, pipelineGuardPlugin, laneRun, rig.encoded(t))
	require.NoError(t, err)
	require.Equal(t, 1, rig.apart, "a page the person is not at is asked for")

	rig = newAskedRig(t, sdkaction.EffectWrite, false)
	for range pageBurstLimit {
		_, err = rig.service.Run(rig.window, pipelineGuardPlugin, laneFront, rig.encoded(t))
		require.NoError(t, err)
	}
	require.Zero(t, rig.apart)
	require.Equal(t, startedFromPage, rig.records.Snapshot().Records[0].Presentation.Message, "the record says that nobody was asked in a window")
	_, err = rig.service.Run(rig.window, pipelineGuardPlugin, laneFront, rig.encoded(t))
	require.NoError(t, err)
	require.Equal(t, 1, rig.apart, "the sixth change in two seconds is a script's")
}

// The small dialog says one line, what depends on it only where the host knows, and takes a typed word past twenty things.
func TestWindowQuestion(t *testing.T) {
	confirmation := access.Confirmation{Title: "Delete things?", Message: "This is final.\nMore.", Label: "Delete", Effect: string(sdkaction.EffectDestructive)}
	require.Empty(t, windowQuestion(&confirmation, manyTargets).TypedName)
	require.Equal(t, "delete", windowQuestion(&confirmation, manyTargets+1).TypedName)
	require.Equal(t, "This is final.", windowQuestion(&confirmation, 1).Message)
	require.Empty(t, windowQuestion(&confirmation, 1).Dependents)

	none := access.NotCounted()
	require.Empty(t, dependentsLine(&none), "not known is not said as none")
	require.Equal(t, "3 resources depend on it.", dependentsLine(&access.DependentCounts{Total: &access.DependentNumber{N: 3}}))
}
