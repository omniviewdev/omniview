package actions

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	sdkactivity "github.com/omniviewdev/plugin-sdk/pkg/activity"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// titledRun runs the fixture's action, whose question has the title, and answers the title of its record.
func titledRun(t *testing.T, title, name string, history RunHistory, approve pipelineConsentApprover) string {
	t.Helper()
	fixture := newRegistryFixture(t, 1, 1)
	requireActionConsent(fixture, false, sdkaction.EffectWrite)
	fixture.list[0].Confirmation.Title = title
	hub, _, ctx := newPipelineGuardHub(t, fixture, nil)
	service := usePipelineGuardRecorder(t, hub)
	if history != nil {
		hub.SetRecorder(NewRecorder(service, nil, history))
	}
	hub.SetBroker(NewBroker(approve))
	request := pipelineGuardRequest(fixture)
	request.Input.Map["name"] = resourcev2.Value{Kind: "string", String: name}
	_, _ = hub.Action(ctx, pipelineGuardPlugin, request)
	records := service.Snapshot().Records
	require.Len(t, records, 1)
	require.Equal(t, "Inspect", records[0].Action.Label, "what a run is known by stays")
	return records[0].Presentation.Title
}

func TestARecordIsNamedByTheQuestionThatNamedItsParameters(t *testing.T) {
	yes := pipelineConsentApprover(func(context.Context, access.Confirmation) (bool, error) { return true, nil })
	no := pipelineConsentApprover(func(context.Context, access.Confirmation) (bool, error) { return false, nil })
	const title = "Remove source {params.name}?"
	require.Equal(t, "Remove source web", titledRun(t, title, "web", nil, yes))
	require.Equal(t, "Remove source web", titledRun(t, title, "web", nil, no), "declined")
	require.Equal(t, "Remove source is it?", titledRun(t, "Remove source {params.name}", "is it?", nil, yes), "a value keeps its own mark")
	require.Equal(t, "Inspect", titledRun(t, "Remove a source?", "web", nil, yes), "a title that names no parameter is not one of the run")

	// A value is as the question has it, without what a record cannot show, and never a credential.
	require.Equal(t, "Remove source a b", titledRun(t, title, "a\u202e\n b", nil, yes))
	long := titledRun(t, title, "oci://"+strings.Repeat("r", 200)+"/web", nil, yes)
	require.True(t, strings.HasSuffix(long, "/web"), long)
	require.Contains(t, long, "…")
	require.Equal(t, "Inspect", titledRun(t, title, strings.Repeat("漢", 2000), nil, yes), "a value that cannot be said is not left out")
	for _, secret := range []string{"https://me:hunter2hunter2@example.test/x", "https://me:hunter2\u200bhunter2@example.test/x"} {
		require.NotContains(t, titledRun(t, title, secret, nil, yes), "hunter2")
	}
}

func TestARecordOfAnUnansweredQuestionIsNamedByIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		require.Equal(t, "Remove source web", titledRun(t, "Remove source {params.name}?", "web", nil, func(ctx context.Context, _ access.Confirmation) (bool, error) {
			<-ctx.Done()
			return false, ctx.Err()
		}))
	})
}

// The window's own buttons, menus and palette send a presentation with the label of the action.
func TestARecordIsNamedByTheQuestionWhoeverStartsTheRun(t *testing.T) {
	fixture := newRegistryFixture(t, 1, 1)
	requireActionConsent(fixture, false, sdkaction.EffectWrite)
	fixture.list[0].Confirmation.Title = "Remove source {params.name}?"
	for _, streaming := range []bool{false, true} {
		fixture.list[0].Streaming = streaming
		hub, _, ctx := newPipelineGuardHub(t, fixture, nil)
		service := usePipelineGuardRecorder(t, hub)
		hub.SetBroker(NewBroker(pipelineConsentApprover(func(context.Context, access.Confirmation) (bool, error) { return false, nil })))
		sent := resourcev2.ActivityPresentation{Title: "Inspect", Message: "Kept"}
		request := pipelineGuardRequest(fixture)
		request.ExpectedDescriptor = &fixture.list[0]
		_, _ = hub.StartResourceAction(ctx, sdkactivity.StartResourceActionRequest{PluginID: pipelineGuardPlugin, Request: request, Presentation: sent})
		require.Eventually(t, func() bool {
			held := service.Snapshot().Records
			return len(held) == 1 && held[0].FinishedAt != ""
		}, 5*time.Second, time.Millisecond, "streaming %v", streaming)
		records := service.Snapshot().Records
		require.Equal(t, "Remove source example", records[0].Presentation.Title)
		require.Equal(t, "Kept", records[0].Presentation.Message)
		require.Equal(t, "denied", records[0].Task.State)
		require.True(t, records[0].Declined, "the person's own no, streaming %v", streaming)
	}
}

// The person's own no is told from every other way in which a run was not allowed.
func TestOnlyThePersonsOwnNoIsDeclined(t *testing.T) {
	service := newRecorderTestService(t)
	ctx := invocation.NewScope(invocation.KindWindow).Context(t.Context())
	ctx, err := invocation.NewBoundary(nil).Admit(ctx, "resource.Action", invocation.Target{Provider: "alpha"})
	require.NoError(t, err)
	for _, tc := range []struct {
		name     string
		cause    error
		declined bool
	}{
		{"no", consentRefusal(confirmationDenied), true},
		{"held back", consentRefusal(confirmationPaused), false},
		{"policy", resourcev2.NewError(actionForbiddenCode, "Not allowed."), false},
	} {
		recording, beginErr := NewRecorder(service, nil, nil).Begin(ctx, "alpha", resourcev2.ActionRequest{}, &resourcev2.ActivityPresentation{Title: tc.name}, "")
		require.NoError(t, beginErr)
		recordPredispatchFailure(ctx, recording, tc.cause)
	}
	_, agent, err := NewAgentRecorder(service, nil).Begin(t.Context(), access.Confirmation{PluginID: "alpha", SessionID: agentTestSession, MCPName: "agent"})
	require.NoError(t, err)
	recordPredispatchFailure(ctx, agent, consentRefusal(confirmationDenied))

	declined := map[string]bool{}
	for _, record := range service.Snapshot().Records {
		require.Equal(t, "denied", record.Task.State)
		declined[record.Presentation.Title] = record.Declined
	}
	require.Equal(t, map[string]bool{"no": true, "held back": false, "policy": false, "agent": false}, declined)
}

// The question of a page can be held back in the line, and the plugin can name its work otherwise later.
func TestTheTitleOfAQuestionHoldsUntilThePluginSaysAnother(t *testing.T) {
	service := newRecorderTestService(t)
	ctx := invocation.NewScope(invocation.KindWindow).Context(t.Context())
	ctx, err := invocation.NewBoundary(nil).Admit(ctx, "resource.Action", invocation.Target{Provider: "alpha"})
	require.NoError(t, err)
	begin := func() Recording {
		recording, beginErr := NewRecorder(service, nil, nil).Begin(ctx, "alpha", resourcev2.ActionRequest{}, &resourcev2.ActivityPresentation{Title: "Remove source web"}, "")
		require.NoError(t, beginErr)
		return recording
	}
	held := begin()
	recordPredispatchFailure(ctx, held, consentRefusal(confirmationPaused))
	require.Equal(t, "Remove source web", held.Current().Presentation.Title)
	require.Equal(t, questionHeldBack, held.Current().Presentation.Details)

	named := begin()
	named.Observe(ActionSnapshot{Sequence: 1, Event: ActionEventDTO{Type: sdkaction.EventProgress, Activity: &resourcev2.ActivityPresentation{Title: "Removing the index"}}})
	named.Observe(ActionSnapshot{Sequence: 2, Terminal: true, Event: ActionEventDTO{Type: sdkaction.EventComplete}})
	require.Equal(t, "Removing the index", named.Current().Presentation.Title)
}

// The window knows a run on a borrowed connection by its title, as its record pins no action.
func TestARecordOfABorrowedRunKeepsItsLabel(t *testing.T) {
	r := newWindowBorrowRig(t)
	service := newRecorderTestService(t)
	r.hub.SetRecorder(NewRecorder(service, nil, nil))
	list := r.fixture.p.list
	r.fixture.p.list = func(ctx context.Context, route resourcev2.AccessRoute, typ string) ([]sdkaction.Descriptor, error) {
		out, err := list(ctx, route, typ)
		for i := range out {
			out[i].Confirmation = &sdkaction.Confirmation{Title: "Remove source {params.name}?", Message: "", Label: "Remove"}
			out[i].ParamsSchema = &sdkaction.Schema{Required: []string{"name"}, Properties: map[string]sdkaction.SchemaProperty{"name": {Type: "string"}}}
		}
		return out, err
	}
	done := r.press(t, "borrow-write")
	require.Equal(t, "Remove source example?", r.question(t, done).Title)
	r.person.answer <- true
	require.NoError(t, <-done)
	require.Equal(t, "Label borrow-write via owner-plugin", service.Snapshot().Records[0].Presentation.Title)
}

func TestTheTitleOfAQuestionReachesNoAgentAndNoHistory(t *testing.T) {
	history := newTestRunHistory()
	yes := pipelineConsentApprover(func(context.Context, access.Confirmation) (bool, error) { return true, nil })
	require.Equal(t, "Remove source private-name", titledRun(t, "Remove source {params.name}?", "private-name", history, yes))
	start := <-history.starts
	require.NotContains(t, fmt.Sprintf("%+v", start), "private-name")

	// An agent's own run keeps the name of its tool.
	fixture := newRegistryFixture(t, 1, 1)
	requireActionConsent(fixture, false, sdkaction.EffectWrite)
	fixture.list[0].Confirmation.Title = "Remove source {params.name}?"
	hub, _, _ := newPipelineGuardHub(t, fixture, allowEverything())
	service := usePipelineGuardRecorder(t, hub)
	hub.SetBroker(NewBroker(yes))
	ctx, run, err := NewAgentRecorder(service, nil).Begin(agentCaller(t),
		access.Confirmation{PluginID: pipelineGuardPlugin, SessionID: agentTestSession, MCPName: "alpha_resource_action", Effect: string(sdkaction.EffectWrite)})
	require.NoError(t, err)
	request := pipelineGuardRequest(fixture)
	request.ExpectedDescriptor = &fixture.list[0]
	_, err = hub.Action(ctx, pipelineGuardPlugin, request)
	require.NoError(t, err)
	require.Equal(t, "alpha_resource_action", run.Current().Presentation.Title)
}
