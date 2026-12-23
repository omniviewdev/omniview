package actions

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	hostactivity "github.com/omniviewdev/omniview/backend/pkg/activity"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/internal/appstate"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	sdkactivity "github.com/omniviewdev/plugin-sdk/pkg/activity"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const agentTestSession = "11111111-1111-4111-8111-111111111111"

func TestAgentActivityKeepsPreciseHubOutcomeInOneRow(t *testing.T) {
	for _, tc := range []struct {
		name    string
		reply   error
		want    sdkaction.Outcome
		late    sdkaction.Outcome
		unknown string
	}{
		{"completed", nil, sdkaction.OutcomeSucceeded, sdkaction.OutcomeUnknown, ""},
		{"cancelled", resourcev2.NewError("CANCELLED", ""), sdkaction.OutcomeCancelled, sdkaction.OutcomeUnknown, ""},
		{"lost observation", errors.New("provider response lost"), sdkaction.OutcomeUnknown, sdkaction.OutcomeFailed, "observation-lost"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixture := newRegistryFixture(t, 1, 1)
			fixture.list[0].Effect = sdkaction.EffectWrite
			policy := invocation.AuthorizeFunc(func(invocation.Principal, string, invocation.Target) error { return nil })
			hub, provider, ctx := newPipelineGuardHub(t, fixture, policy)
			service := usePipelineGuardRecorder(t, hub)
			provider.replyErr = tc.reply
			input := pipelineGuardRequest(fixture)
			ctx = invocation.NewScope(invocation.KindAgent).Context(ctx)
			ctx, run, err := NewAgentRecorder(service, nil).Begin(ctx, access.Confirmation{
				PluginID: pipelineGuardPlugin, ConnectionID: input.Route.Connection,
				SessionID: agentTestSession, Effect: string(sdkaction.EffectWrite), Target: invocation.Target{Action: input.Action},
			})
			require.NoError(t, err)
			_, err = hub.Action(ctx, pipelineGuardPlugin, input)
			if tc.reply == nil {
				require.NoError(t, err)
			} else {
				require.Error(t, err)
			}
			require.EqualValues(t, 1, provider.dispatches.Load())
			require.NoError(t, run.Finish(tc.late))
			records := service.Snapshot().Records
			require.Len(t, records, 1)
			require.Equal(t, run.ID(), records[0].ID)
			require.Equal(t, string(tc.want), records[0].Task.State)
			require.Equal(t, tc.unknown, records[0].Task.UnknownReason)
			require.NotEmpty(t, records[0].FinishedAt)
		})
	}
}

func TestAgentActivityRetainsPredispatchDenial(t *testing.T) {
	fixture := newRegistryFixture(t, 1, 1)
	fixture.list[0].Effect = sdkaction.EffectWrite
	fixture.p.list = func(context.Context, resourcev2.AccessRoute, string) ([]sdkaction.Descriptor, error) {
		if fixture.p.calls.Load() > 1 {
			return nil, resourcev2.NewError("FORBIDDEN", "Provider refused the fresh descriptor lookup.")
		}
		return fixture.list, nil
	}
	policy := invocation.AuthorizeFunc(func(invocation.Principal, string, invocation.Target) error { return nil })
	hub, provider, ctx := newPipelineGuardHub(t, fixture, policy)
	provider.ordinary = true
	service := usePipelineGuardRecorder(t, hub)
	input := pipelineGuardRequest(fixture)
	ctx = invocation.NewScope(invocation.KindAgent).Context(ctx)
	history := newTestRunHistory()
	ctx, run, err := NewAgentRecorder(service, history).Begin(ctx, access.Confirmation{
		PluginID: pipelineGuardPlugin, ConnectionID: input.Route.Connection,
		SessionID: agentTestSession, Effect: string(sdkaction.EffectWrite), Target: invocation.Target{Action: input.Action},
	})
	require.NoError(t, err)
	exact := input
	exact.ExpectedDescriptor = &fixture.list[0]
	run.BindEvidence(ctx, pipelineGuardPlugin, exact)
	_, err = hub.Action(ctx, pipelineGuardPlugin, input)
	requirePipelineCode(t, err, "FORBIDDEN")
	require.Zero(t, provider.dispatches.Load())
	outcome, observed := run.Outcome()
	require.True(t, observed)
	require.Equal(t, sdkaction.OutcomeDenied, outcome)
	require.NoError(t, run.Finish(sdkaction.OutcomeFailed))
	records := service.Snapshot().Records
	require.Len(t, records, 1)
	require.Equal(t, run.ID(), records[0].ID)
	require.Equal(t, "denied", records[0].Task.State)
	require.Equal(t, run.ID(), receiveConsentTest(t, history.starts).RunID)
	history.requireEnd(t, run.ID(), sdkaction.OutcomeDenied)
	require.Empty(t, history.ends)
}

func TestAgentActivityRedactsConsentAndProviderPayload(t *testing.T) {
	root := appstate.NewTestService(t).RootDir()
	service, err := hostactivity.NewService(root, nil)
	require.NoError(t, err)
	ctx, run, err := NewAgentRecorder(service, nil).Begin(t.Context(), access.Confirmation{
		MCPName: "alpha_resource_action", PluginID: "alpha", ConnectionID: "cluster",
		SessionID: agentTestSession, CredentialID: "credential-proof", InvocationID: "private-invocation",
		ArgumentsJSON: `{"token":"arg-secret"}`, Title: "consent-title", Message: "consent-message", Label: "consent-label",
		Effect: string(sdkaction.EffectDestructive),
		Target: invocation.Target{Action: "restart", Object: "private-object", Scope: map[string]string{"scope": "private-scope"}},
	})
	require.NoError(t, err)
	_, exactRun, err := NewAgentRecorder(service, nil).Begin(ctx, access.Confirmation{
		PluginID: "alpha", ConnectionID: "cluster", SessionID: agentTestSession, Effect: string(sdkaction.EffectDestructive),
	})
	require.NoError(t, err)
	// Even a terminal provider presentation must not replace the actor or add
	// provider details, results, or actions the relay never meant to disclose.
	exactRun.Observe(ActionSnapshot{Sequence: 1, Terminal: true, Event: ActionEventDTO{
		Type:     sdkaction.EventError,
		Data:     &resourcev2.Value{Kind: "string", String: "private-result"},
		Error:    &apperror.AppError{Detail: "private-provider-error"},
		Activity: &sdkactivity.Presentation{Title: "private-provider-title", Message: "forged actor"},
	}})
	require.NoError(t, run.Finish(sdkaction.OutcomeUnknown))
	loaded, err := hostactivity.NewService(root, nil)
	require.NoError(t, err)
	require.Nil(t, loaded.LoadFailure())
	records := loaded.Snapshot().Records
	require.Len(t, records, 1)
	require.Equal(t, run.ID(), records[0].ID)
	require.Equal(t, "failed", records[0].Task.State)
	require.Equal(t, "alpha_resource_action", records[0].Presentation.Title)
	require.Empty(t, records[0].Presentation.Message)
	require.Equal(t, &hostactivity.Actor{Kind: "agent", SessionLabel: ""}, records[0].Actor, "a snapshot that no window of the host asked for shows the kind and no session label")
	require.Equal(t, sdkactivity.Source{PluginID: "alpha", ConnectionID: "cluster", Resource: nil}, records[0].Source)
	persisted, err := root.ReadFile("activities.json")
	require.NoError(t, err)
	disk := string(persisted)
	for _, private := range []string{
		"credential-proof", "private-invocation", "arg-secret", "consent-title", "consent-message", "consent-label",
		"private-object", "private-scope", "private-result", "private-provider-error", "private-provider-title", "forged actor",
	} {
		require.NotContains(t, disk, private)
	}
}

func TestAgentActivityRecordsUnresolvedGroupOutcomesButNotRead(t *testing.T) {
	service := newRecorderTestService(t)
	recorder := NewAgentRecorder(service, nil)
	_, run, err := recorder.Begin(t.Context(), access.Confirmation{Effect: string(sdkaction.EffectRead)})
	require.NoError(t, err)
	require.Nil(t, run)
	require.Zero(t, service.Snapshot().Revision)

	// Effect stays unknown if group consent ends before exact resolution.
	group := access.Confirmation{PluginID: "alpha", SessionID: agentTestSession, MCPName: "alpha_resource_action"}
	_, denied, err := recorder.Begin(t.Context(), group)
	require.NoError(t, err)
	require.NoError(t, denied.Finish(sdkaction.OutcomeDenied))

	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	_, stopped, err := recorder.Begin(cancelled, group)
	require.NoError(t, err)
	require.NoError(t, stopped.Finish(sdkaction.OutcomeCancelled))

	states := map[string]string{}
	for _, record := range service.Snapshot().Records {
		states[record.ID] = record.Task.State
		require.Empty(t, record.Task.UnknownReason)
	}
	require.Equal(t, map[string]string{denied.ID(): "denied", stopped.ID(): "cancelled"}, states)
}

func TestAgentFinishSurfacesCommitErrorFromHubObservation(t *testing.T) {
	root := appstate.NewTestService(t).RootDir()
	service, err := hostactivity.NewService(root, nil)
	require.NoError(t, err)
	history := newTestRunHistory()
	ctx, run, err := NewAgentRecorder(service, history).Begin(t.Context(), access.Confirmation{
		PluginID: pipelineGuardPlugin, SessionID: agentTestSession, Effect: string(sdkaction.EffectWrite),
	})
	require.NoError(t, err)
	fixture := newRegistryFixture(t, 1, 1)
	fixture.list[0].Effect = sdkaction.EffectWrite
	exact := pipelineGuardRequest(fixture)
	exact.ExpectedDescriptor = &fixture.list[0]
	run.BindEvidence(ctx, pipelineGuardPlugin, exact)
	require.Equal(t, run.ID(), receiveConsentTest(t, history.starts).RunID)
	lastDurable := run.Current()
	require.NoError(t, root.Remove("activities.json"))
	require.NoError(t, root.MkdirAll("activities.json", 0700))
	blocked := true
	t.Cleanup(func() {
		if blocked {
			require.NoError(t, root.Remove("activities.json"))
		}
		require.NoError(t, service.Shutdown())
	})

	run.Observe(ActionSnapshot{Sequence: 1, Terminal: true, Event: ActionEventDTO{Type: sdkaction.EventComplete}})
	commitErr := run.Finish(sdkaction.OutcomeFailed)
	require.Error(t, commitErr)
	history.requireEnd(t, run.ID(), sdkaction.OutcomeSucceeded)
	outcome, observed := run.Outcome()
	require.True(t, observed)
	require.Equal(t, sdkaction.OutcomeSucceeded, outcome)
	require.NoError(t, root.Remove("activities.json"))
	blocked = false
	// Once the real outcome is known, a different relay classification cannot
	// replace it even if the durable store becomes available again.
	require.ErrorIs(t, run.Finish(sdkaction.OutcomeUnknown), commitErr)
	require.Equal(t, lastDurable, run.Current())
	require.Empty(t, history.ends)
}

func TestDenyRecordingKeepsHumanOutcomeAndPresentation(t *testing.T) {
	service := newRecorderTestService(t)
	presentation := recorderTestPresentation("alpha")
	ctx := invocation.NewScope(invocation.KindWindow).Context(t.Context())
	ctx, err := invocation.NewBoundary(nil).Admit(ctx, "resource.Action", invocation.Target{Provider: "alpha"})
	require.NoError(t, err)
	run, err := NewRecorder(service, nil, nil).Begin(ctx, "alpha", resourcev2.ActionRequest{}, &presentation, "")
	require.NoError(t, err)
	denyRecording(run, nil)
	run.Observe(ActionSnapshot{Sequence: 1, Terminal: true, Event: ActionEventDTO{Type: sdkaction.EventComplete}})
	records := service.Snapshot().Records
	require.Len(t, records, 1)
	require.Equal(t, "denied", records[0].Task.State)
	require.Empty(t, records[0].Task.UnknownReason)
	require.NotEmpty(t, records[0].FinishedAt)
	require.Equal(t, presentation, records[0].Presentation)
	require.Equal(t, &hostactivity.Actor{Kind: "you", SessionLabel: ""}, records[0].Actor)
}
