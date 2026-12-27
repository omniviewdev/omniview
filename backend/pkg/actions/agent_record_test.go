package actions

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"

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
		{"cancelled", resourcev2.WriteRefused(resourcev2.NewError("CANCELLED", "")), sdkaction.OutcomeCancelled, sdkaction.OutcomeUnknown, ""},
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

// An agent's run that ends between its plan and its dispatch reaches no plugin and leaves one finished row.
func TestAgentActivityRecordsOneRowWhenTheRunEndsAtTheDispatch(t *testing.T) {
	for name, tc := range map[string]struct {
		cancelled bool
		reply     error
		outcome   sdkaction.Outcome
		sent      bool
	}{
		"cancelled after the plan": {cancelled: true, reply: nil, outcome: sdkaction.OutcomeCancelled, sent: false},
		"the pin is refused":       {cancelled: false, reply: resourcev2.NewError("RESET_REQUIRED", "The action catalog changed."), outcome: sdkaction.OutcomeFailed, sent: true},
	} {
		t.Run(name, func(t *testing.T) {
			fixture := newRegistryFixture(t, 1, 1)
			fixture.list[0].Effect = sdkaction.EffectWrite
			hub, provider, ctx := newPipelineGuardHub(t, fixture, invocation.AuthorizeFunc(func(invocation.Principal, string, invocation.Target) error { return nil }))
			provider.replyErr = tc.reply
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
			admitted, err := hub.admitActionPolicy(ctx, "resource.Action", invocation.Target{Provider: pipelineGuardPlugin, Connection: input.Route.Connection})
			require.NoError(t, err)
			streaming := false
			action, cleanup, err := hub.resolve(admitted, pipelineGuardPlugin, input, &streaming)
			require.NoError(t, err)
			defer cleanup()
			recording, err := hub.admitExecution(action.source.Lifetime, pipelineGuardPlugin, &action, nil, "", nil)
			require.NoError(t, err)
			executing, cancel := context.WithCancel(action.Context)
			defer cancel()
			if tc.cancelled {
				cancel()
			}

			_, sent, err := hub.executePreparedAction(executing, pipelineGuardPlugin, action, recording, nil, nil)

			require.Error(t, err)
			require.Equal(t, tc.sent, sent)
			require.EqualValues(t, map[bool]int{false: 0, true: 1}[tc.sent], provider.dispatches.Load())
			require.NoError(t, run.Finish(sdkaction.OutcomeFailed))
			records := service.Snapshot().Records
			require.Len(t, records, 1)
			require.Equal(t, string(tc.outcome), records[0].Task.State)
		})
	}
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
		Activity: &resourcev2.ActivityPresentation{Title: "private-provider-title", Message: "forged actor"},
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
	require.Equal(t, "Internal error", records[0].Presentation.Details, "the host's name for the class, and no word of the provider")
	require.Equal(t, &hostactivity.Actor{Kind: "agent", SessionLabel: ""}, records[0].Actor, "a snapshot that no window of the host asked for shows the kind and no session label")
	require.Equal(t, sdkactivity.Source{PluginID: "alpha", ConnectionID: "cluster", Resource: nil}, records[0].Source)
	persisted, err := root.ReadFile("activity-history.json")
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
	require.NoError(t, root.Remove("activity-history.json"))
	require.NoError(t, root.MkdirAll("activity-history.json", 0700))
	blocked := true
	t.Cleanup(func() {
		if blocked {
			require.NoError(t, root.Remove("activity-history.json"))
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
	require.NoError(t, root.Remove("activity-history.json"))
	blocked = false
	// Once the real outcome is known, a different relay classification cannot
	// replace it even if the durable store becomes available again.
	require.ErrorIs(t, run.Finish(sdkaction.OutcomeUnknown), commitErr)
	require.Equal(t, lastDurable, run.Current())
	require.Empty(t, history.ends)
}

// Nobody's answer is no failure of the work: a person's record keeps why it ended, and an agent's, which holds no detail, ends as a refusal.
func TestAnExpiredQuestionIsNotRecordedAsAFailureOfTheWork(t *testing.T) {
	service := newRecorderTestService(t)
	_, agent, err := NewAgentRecorder(service, nil).Begin(t.Context(), access.Confirmation{PluginID: "alpha", SessionID: agentTestSession, MCPName: "alpha_resource_action"})
	require.NoError(t, err)
	ctx := invocation.NewScope(invocation.KindWindow).Context(t.Context())
	ctx, err = invocation.NewBoundary(nil).Admit(ctx, "resource.Action", invocation.Target{Provider: "alpha"})
	require.NoError(t, err)
	presentation := recorderTestPresentation("alpha")
	person, err := NewRecorder(service, nil, nil).Begin(ctx, "alpha", resourcev2.ActionRequest{}, &presentation, "")
	require.NoError(t, err)

	recordPredispatchFailure(ctx, agent, consentRefusal(confirmationTimedOut))
	recordPredispatchFailure(ctx, person, consentRefusal(confirmationTimedOut))
	records := map[string]hostactivity.Record{}
	for _, record := range service.Snapshot().Records {
		records[record.ID] = record
	}
	require.Equal(t, "denied", records[agent.ID()].Task.State)
	require.True(t, records[person.ID()].Unanswered)
}

// A window is told that a run waits for its answer while the question is open.
func TestAnOpenQuestionIsSaidByTheRecordOfItsRun(t *testing.T) {
	service := newRecorderTestService(t)
	ctx := invocation.NewScope(invocation.KindWindow).Context(t.Context())
	ctx, err := invocation.NewBoundary(nil).Admit(ctx, "resource.Action", invocation.Target{Provider: "alpha"})
	require.NoError(t, err)
	presentation := recorderTestPresentation("alpha")
	person, err := NewRecorder(service, nil, nil).Begin(ctx, "alpha", resourcev2.ActionRequest{}, &presentation, "")
	require.NoError(t, err)
	agentCtx, agent, err := NewAgentRecorder(service, nil).Begin(t.Context(), access.Confirmation{PluginID: "alpha", SessionID: agentTestSession, MCPName: "alpha_resource_action"})
	require.NoError(t, err)

	asking := func(id string) bool {
		for _, record := range service.Snapshot().Records {
			if record.ID == id {
				return record.Asking
			}
		}
		return false
	}
	for id, question := range map[string]context.Context{person.ID(): askingAbout(ctx, person), agent.ID(): agentCtx} {
		approver := heldApprover{asked: make(chan struct{})}
		waiting, stop := context.WithCancel(question)
		answered := make(chan struct{})
		require.False(t, asking(id))
		go func() {
			defer close(answered)
			NewBroker(approver).Ask(waiting, access.Confirmation{Kind: string(invocation.KindWindow)})
		}()
		<-approver.asked
		require.True(t, asking(id))
		stop()
		<-answered
		require.False(t, asking(id), "after the answer")
	}
}

// askedRecording counts how often its run was said to ask.
type askedRecording struct {
	Recording
	asked int
}

func (r *askedRecording) setAsking(string, uint64) { r.asked++ }

// A run asks from its place in the line on, and one whose question was held back never does.
func TestOnlyTheQuestionThatIsPutToThePersonIsSaidByItsRun(t *testing.T) {
	service := newRecorderTestService(t)
	ctx := invocation.NewScope(invocation.KindWindow).Context(t.Context())
	ctx, err := invocation.NewBoundary(nil).Admit(ctx, "resource.Action", invocation.Target{Provider: "alpha"})
	require.NoError(t, err)
	presentation := recorderTestPresentation("alpha")
	begin := func() Recording {
		run, beginErr := NewRecorder(service, nil, nil).Begin(ctx, "alpha", resourcev2.ActionRequest{}, &presentation, "")
		require.NoError(t, beginErr)
		return run
	}
	first, second := begin(), begin()
	asking := func() []string {
		var ids []string
		for _, record := range service.Snapshot().Records {
			if record.Asking {
				ids = append(ids, record.ID)
			}
		}
		return ids
	}
	put, answer := make(chan struct{}), make(chan bool)
	broker := NewBroker(pipelineConsentApprover(func(context.Context, access.Confirmation) (bool, error) {
		put <- struct{}{}
		return <-answer, nil
	}))
	reasons := make(chan string, 1)
	ask := func(question context.Context) {
		_, reason := broker.Ask(question, access.Confirmation{Kind: string(invocation.KindWindow)})
		reasons <- reason
	}

	go ask(askingAbout(ctx, first))
	<-put
	require.Equal(t, []string{first.ID()}, asking())
	go ask(askingAbout(ctx, second))
	// It has its place a moment before its run says so.
	require.Eventually(t, func() bool { return len(asking()) == 2 }, time.Minute, time.Millisecond, "the second asks from its place in the line")
	answer <- true
	require.Equal(t, confirmationApproved, <-reasons)
	<-put
	require.Equal(t, []string{second.ID()}, asking(), "its turn came")
	answer <- true
	require.Equal(t, confirmationApproved, <-reasons)
	require.Empty(t, asking())

	hub := new(Hub)
	hub.registry = new(Registry)
	hub.registry.now = time.Now
	held := &pageAsk{hub: hub}
	hub.pageDeclines.remember(held.same, time.Now(), nil)
	third := new(askedRecording)
	ask(context.WithValue(askingAbout(ctx, third), pageAskKey{}, held))
	require.Equal(t, confirmationPaused, <-reasons)
	require.Zero(t, third.asked, "nobody was asked about it")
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

// A run that ends without having been done says why in its activity.
func TestAgentActivitySaysWhyARunEndedUndone(t *testing.T) {
	fixture := newRegistryFixture(t, 1, 1)
	hub, _, ctx := newPipelineGuardHub(t, fixture, invocation.AuthorizeFunc(func(invocation.Principal, string, invocation.Target) error { return nil }))
	service := usePipelineGuardRecorder(t, hub)
	_, run, err := NewAgentRecorder(service, newTestRunHistory()).Begin(invocation.NewScope(invocation.KindAgent).Context(ctx), access.Confirmation{
		PluginID: pipelineGuardPlugin, ConnectionID: "north",
		SessionID: agentTestSession, Effect: string(sdkaction.EffectWrite), Target: invocation.Target{Action: "custom"},
	})
	require.NoError(t, err)

	run.Explain("North now points at another cluster.")
	require.NoError(t, run.Finish(sdkaction.OutcomeCancelled))

	records := service.Snapshot().Records
	require.Len(t, records, 1)
	require.Equal(t, "North now points at another cluster.", records[0].Presentation.Details)
}

// The window that a person starts a run in is kept for its notice: another window waits for it.
func TestARunOfAPersonKeepsTheWindowItWasStartedIn(t *testing.T) {
	service := newRecorderTestService(t)
	started := invocation.NewScope(invocation.KindWindow)
	ctx, err := invocation.NewBoundary(nil).Admit(started.Context(t.Context()), "resource.Action", invocation.Target{Provider: "alpha"})
	require.NoError(t, err)
	presentation := recorderTestPresentation("alpha")
	recorder := NewRecorder(service, nil, nil)
	for name, begun := range map[string]context.Context{"later": ctx, "mine": t.Context()} {
		recording, beginErr := recorder.Begin(begun, "alpha", resourcev2.ActionRequest{}, &presentation, "")
		require.NoError(t, beginErr)
		id := recording.Current().ID
		_, err = service.FinishOwnedTask(nativeActionOwnerPrefix+"alpha", sdkactivity.FinishTaskRequest{ID: id, State: "failed"})
		require.NoError(t, err)
		frontend := &hostactivity.FrontendService{Service: service, Realm: invocation.NewScope(invocation.KindWindow)}
		turns, turnErr := frontend.TakeNotices(context.WithValue(t.Context(), application.WindowKey, noticeWindow{}), []string{id}, false, true, true)
		require.NoError(t, turnErr)
		require.Equal(t, name == "mine", len(turns.Mine) == 1, name)
	}
}

type noticeWindow struct{ application.Window }
