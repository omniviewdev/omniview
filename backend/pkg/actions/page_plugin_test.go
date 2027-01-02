package actions

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	hostactivity "github.com/omniviewdev/omniview/backend/pkg/activity"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// pluginOnlyHost has the source of the plugin itself, where no connection is named.
type pluginOnlyHost struct{ diagnosticHost }

func (h pluginOnlyHost) Acquire(ctx context.Context, _ string, route resourcev2.AccessRoute) (Source, func(), error) {
	if route.Connection != "" {
		return Source{}, nil, resourcev2.NewError("NOT_FOUND", "No connection is there.")
	}
	source := h.source
	source.Context = ctx
	return source, func() {}, nil
}

// pagePluginFixture is pageLaneFixture for a plugin that has the action itself (`own`), or only on a type of a connection. The request names neither.
func pagePluginFixture(t *testing.T, effect sdkaction.Effect, own bool) (*Hub, *pipelineGuardProvider, context.Context, resourcev2.ActionRequest, chan access.Confirmation) {
	t.Helper()
	fixture := newRegistryFixture(t, 1, 1)
	fixture.list[0].Effect = effect
	if effect == sdkaction.EffectDestructive {
		fixture.list[0].Confirmation = pageLaneConfirmation()
	}
	if own {
		fixture.list[0].Scope = sdkaction.ScopePlugin
	}
	fixture.p.list = func(_ context.Context, route resourcev2.AccessRoute, typ string) ([]sdkaction.Descriptor, error) {
		if own == (route.Connection == "" && typ == "") {
			return fixture.list, nil
		}
		return []sdkaction.Descriptor{}, nil
	}
	hub, provider, ctx := newPipelineGuardHub(t, fixture, nil)
	host, ok := hub.host.(diagnosticHost)
	require.True(t, ok)
	hub.host = pluginOnlyHost{host}
	presented := make(chan access.Confirmation, 4)
	hub.SetBroker(NewBroker(pipelineConsentApprover(func(_ context.Context, req access.Confirmation) (bool, error) {
		presented <- req
		return true, nil
	})))
	hub.SetPluginNames(func(string) string { return "Acme Tools" })
	request := fixture.request()
	request.Route, request.TypeTarget = resourcev2.AccessRoute{}, nil
	return hub, provider, ctx, request, presented
}

// A page of a plugin runs an action of the plugin itself with no connection. The question says the plugin's name and no connection, and so does the record.
func TestAPageRunsAnActionOfItsPluginWithNoConnection(t *testing.T) {
	hub, provider, ctx, request, presented := pagePluginFixture(t, sdkaction.EffectDestructive, true)
	records := usePipelineGuardRecorder(t, hub)

	_, _, err := hub.RunPageAction(pageRunContext(ctx), pipelineGuardPlugin, request)

	require.NoError(t, err)
	require.EqualValues(t, 1, provider.dispatches.Load())
	question := <-presented
	require.Equal(t, &access.Subject{Name: "Acme Tools", Kind: "Plugin", Meta: ""}, question.Subject)
	require.Empty(t, question.ConnectionID)
	require.Equal(t, pipelineGuardPlugin, question.PageOf)
	requireOnePluginRecord(t, records)
}

func requireOnePluginRecord(t *testing.T, records *hostactivity.Service) {
	t.Helper()
	list := records.Snapshot().Records
	require.Len(t, list, 1)
	require.Equal(t, string(sdkaction.OutcomeSucceeded), list[0].Task.State)
	require.Equal(t, string(sdkaction.ScopePlugin), list[0].Action.Scope)
	require.Empty(t, list[0].Source.ConnectionID)
	require.Equal(t, pipelineGuardPlugin, list[0].Source.PluginID)
}

// The quiet lane is held to reads here too: a write is refused before anyone is asked.
func TestAPagesQuietReadOfItsPluginRunsOnlyAnActionThatReads(t *testing.T) {
	hub, provider, ctx, request, _ := pagePluginFixture(t, sdkaction.EffectRead, true)
	_, _, err := hub.RunPageAction(pageLaneContext(ctx, laneRead), pipelineGuardPlugin, request)
	require.NoError(t, err)
	require.EqualValues(t, 1, provider.dispatches.Load())

	hub, provider, ctx, request, presented := pagePluginFixture(t, sdkaction.EffectWrite, true)
	_, _, err = hub.RunPageAction(pageLaneContext(ctx, laneRead), pipelineGuardPlugin, request)
	requirePipelineCode(t, err, "FORBIDDEN")
	require.Zero(t, provider.dispatches.Load())
	require.Empty(t, presented)
}

// An action that the plugin has only on a connection does not run without one, whatever lane asks.
func TestAnActionOfAConnectionDoesNotRunAsOneOfThePlugin(t *testing.T) {
	for _, lane := range []string{laneRun, laneRead} {
		hub, provider, ctx, request, presented := pagePluginFixture(t, sdkaction.EffectRead, false)
		_, _, err := hub.RunPageAction(pageLaneContext(ctx, lane), pipelineGuardPlugin, request)
		requirePipelineCode(t, err, "UNSUPPORTED")
		require.Zero(t, provider.dispatches.Load())
		require.Empty(t, presented)
	}
}

// A plugin whose name the host does not know is called by its id.
func TestAQuestionAboutAPluginFallsBackToItsID(t *testing.T) {
	hub, _, ctx, request, presented := pagePluginFixture(t, sdkaction.EffectDestructive, true)
	usePipelineGuardRecorder(t, hub)
	hub.SetPluginNames(func(string) string { return "" })
	_, _, err := hub.RunPageAction(pageRunContext(ctx), pipelineGuardPlugin, request)
	require.NoError(t, err)
	require.Equal(t, pipelineGuardPlugin, (<-presented).Subject.Name)
}

// declineFixture is a page that asks about an action of its plugin, of a type or of an object while the person says no each time.
func declineFixture(t *testing.T) (func(input string) error, *atomic.Int32, *time.Time) {
	t.Helper()
	hub, provider, ctx, request, _ := pagePluginFixture(t, sdkaction.EffectDestructive, true)
	t.Cleanup(func() { require.Zero(t, provider.dispatches.Load()) })
	usePipelineGuardRecorder(t, hub)
	now := time.Unix(3_000_000, 0)
	var clock sync.Mutex
	hub.registry.now = func() time.Time { clock.Lock(); defer clock.Unlock(); return now }
	var asked atomic.Int32
	hub.SetBroker(NewBroker(pipelineConsentApprover(func(context.Context, access.Confirmation) (bool, error) {
		asked.Add(1)
		return false, nil
	})))
	page := pageRunContext(ctx)
	return func(input string) error {
		one := request
		one.Input = resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{"name": {Kind: "string", String: input}}}
		_, _, err := hub.RunPageAction(page, pipelineGuardPlugin, one)
		return err
	}, &asked, &now
}

func pausedFor(t *testing.T, err error) int {
	t.Helper()
	requirePipelineCode(t, err, "DECLINED")
	var refusal *apperror.AppError
	require.ErrorAs(t, err, &refusal)
	require.True(t, refusal.NotDispatched)
	return refusal.RetryAfterSeconds
}

// A no to one request is no answer to another one of the same action: the person is asked about it. The same request is held for the pause, and the page is told for how long.
func TestADeclineHoldsBackTheSameRequestAlone(t *testing.T) {
	ask, asked, now := declineFixture(t)
	require.Zero(t, pausedFor(t, ask("a")), "the person said no to this one")
	*now = now.Add(10 * time.Second)
	require.Equal(t, 20, pausedFor(t, ask("a")))
	require.EqualValues(t, 1, asked.Load())
	require.Zero(t, pausedFor(t, ask("b")))
	require.EqualValues(t, 2, asked.Load(), "another input is another question")
}

// A page that changes its input to ask again is held after three refused questions of the action, until the first of them is a pause old.
func TestAPageThatAsksOnWithOtherInputIsPaused(t *testing.T) {
	ask, asked, now := declineFixture(t)
	for _, input := range []string{"a", "b", "c"} {
		require.Zero(t, pausedFor(t, ask(input)))
		*now = now.Add(5 * time.Second)
	}
	require.Equal(t, 15, pausedFor(t, ask("d")))
	require.EqualValues(t, 3, asked.Load())
	*now = now.Add(15 * time.Second)
	require.Zero(t, pausedFor(t, ask("d")))
	require.EqualValues(t, 4, asked.Load())
	require.Positive(t, pausedFor(t, ask("e")), "the last three are refused again")
}

// Questions that were in the line when the third no came are not put to the person either.
func TestQuestionsInTheLineCountToo(t *testing.T) {
	ask, asked, _ := declineFixture(t)
	answers := make(chan error, confirmationPagePerWindow)
	for _, input := range []string{"a", "b", "c", "d"} {
		go func() { answers <- ask(input) }()
	}
	paused := 0
	for range cap(answers) {
		if pausedFor(t, <-answers) > 0 {
			paused++
		}
	}
	require.EqualValues(t, 3, asked.Load())
	require.Equal(t, 1, paused)
}

// The limit is of the action, whatever object or type the page names.
func TestTheLimitOfRefusalsIsOfTheActionOnEveryTarget(t *testing.T) {
	fixture := newRegistryFixture(t, 1, 1)
	request := pipelineGuardRequest(fixture)
	var declines pageDeclines
	at := time.Unix(1, 0)
	page := pageRunContext(t.Context())
	for i, namespace := range []string{"a", "b", "c"} {
		target := *request.TypeTarget
		target.Scope = resourcev2.QueryScope{{Dimension: "namespace", Match: resourcev2.ScopeOneOf, Values: new([]string{namespace})}}
		request.TypeTarget = &target
		ask, named := pageAskOf(page, pipelineGuardPlugin, request)
		require.True(t, named)
		require.Zero(t, declines.pause(ask, at), i)
		declines.answered(ask, at, confirmationDenied)
	}
	object := request
	object.TypeTarget, object.Reference = nil, resourcev2.ResourceReference{Address: resourcev2.ResourceAddress{Provider: "p", Authority: "a", Type: "t", ID: "one"}}
	ask, named := pageAskOf(page, pipelineGuardPlugin, object)
	require.True(t, named)
	require.Equal(t, pageDeclineMemory, declines.pause(ask, at))
	object.Action = "another"
	ask, _ = pageAskOf(page, pipelineGuardPlugin, object)
	require.Zero(t, declines.pause(ask, at))
}

// Only a question about the plugin itself says the plugin's name: an object that has the plugin's id for a name keeps it.
func TestAnObjectNeverGetsThePluginsName(t *testing.T) {
	hub := New(nil, nil)
	hub.SetPluginNames(func(string) string { return "Acme Tools" })
	for _, target := range []invocation.Target{{Provider: "acme", Object: "acme"}, {Provider: "acme", ResourceType: "acme"}, {Provider: "acme", Connection: "acme"}} {
		question := access.Confirmation{PluginID: "acme", ConnectionID: target.Connection, Target: target, Subject: &access.Subject{Name: "acme", Kind: "Plugin", Meta: ""}}
		if target.Connection != "" {
			hub.host = diagnosticHost{}
		}
		require.NoError(t, hub.cleanSubject(&question))
		require.Equal(t, "acme", question.Subject.Name)
	}
}

// A plugin with many actions gets no more questions for it: its pages are held after pagePluginDeclineLimit refused ones in a window, whatever the action.
func TestAPluginWithManyActionsIsPausedToo(t *testing.T) {
	request := resourcev2.ActionRequest{Input: resourcev2.Value{Kind: "null"}}
	var declines pageDeclines
	at := time.Unix(1, 0)
	page := pageRunContext(t.Context())
	askOf := func(ctx context.Context, plugin string, action int) *pageAsk {
		request.Action = fmt.Sprintf("action-%d", action)
		ask, named := pageAskOf(ctx, plugin, request)
		require.True(t, named)
		return ask
	}
	asked := 0
	for action := range 20 {
		if ask := askOf(page, "acme", action); declines.pause(ask, at) == 0 {
			asked++
			declines.answered(ask, at, confirmationDenied)
		}
	}
	require.Equal(t, pagePluginDeclineLimit, asked)
	require.Zero(t, declines.pause(askOf(page, "other", 1), at), "another plugin has its own")
	require.Zero(t, declines.pause(askOf(pageRunContext(t.Context()), "acme", 1), at), "and so has another window")
	require.Zero(t, declines.pause(askOf(page, "acme", 1), at.Add(pageDeclineMemory)))
}

// A page that takes its question back once the person has seen it counts as refused, so that it cannot show one after another. The same request is not held by that alone.
func TestAQuestionThatThePageTakesBackCounts(t *testing.T) {
	hub, provider, ctx, request, _ := pagePluginFixture(t, sdkaction.EffectDestructive, true)
	usePipelineGuardRecorder(t, hub)
	shown := make(chan struct{}, 1)
	var asked atomic.Int32
	hub.SetBroker(NewBroker(pipelineConsentApprover(func(ctx context.Context, _ access.Confirmation) (bool, error) {
		if asked.Add(1) > pageDeclineLimit {
			return false, nil
		}
		shown <- struct{}{}
		<-ctx.Done()
		return false, ctx.Err()
	})))
	page := pageRunContext(ctx)
	for range pageDeclineLimit {
		aborted, abort := context.WithCancel(page)
		go func() { <-shown; abort() }()
		_, _, err := hub.RunPageAction(aborted, pipelineGuardPlugin, request)
		requirePipelineCode(t, err, "CANCELLED")
	}
	_, _, err := hub.RunPageAction(page, pipelineGuardPlugin, request)
	require.Positive(t, pausedFor(t, err))
	require.EqualValues(t, pageDeclineLimit, asked.Load())
	require.Zero(t, provider.dispatches.Load())
}

// A run that was held back in the line is recorded as one that nobody was asked about, and one that the person refused is not.
func TestARunHeldBackInTheLineIsNotRecordedAsARefusal(t *testing.T) {
	hub, _, ctx, request, _ := pagePluginFixture(t, sdkaction.EffectDestructive, true)
	records := usePipelineGuardRecorder(t, hub)
	hub.SetBroker(NewBroker(pipelineConsentApprover(func(context.Context, access.Confirmation) (bool, error) { return false, nil })))
	page := pageRunContext(ctx)
	ask, named := pageAskOf(page, pipelineGuardPlugin, request)
	require.True(t, named)
	ask.hub = hub
	_, err := hub.Action(ctx, pipelineGuardPlugin, request)
	requirePipelineCode(t, err, "DECLINED")
	// The no came while this one waited: it was let in before, and its turn comes after.
	hub.pageDeclines.answered(ask, hub.registry.now(), confirmationDenied)
	_, _, err = hub.action(context.WithValue(page, pageAskKey{}, ask), pipelineGuardPlugin, request)
	requirePipelineCode(t, err, "DECLINED")
	details := []string{}
	for _, record := range records.Snapshot().Records {
		require.Equal(t, string(sdkaction.OutcomeDenied), record.Task.State)
		details = append(details, record.Presentation.Details)
	}
	require.ElementsMatch(t, []string{hostactivity.QuestionDeclined, questionHeldBack}, details)
}

// A page tells a person that nothing was changed only where the host says so: its class alone does not.
func TestAFailedRunOfAPageSaysWhetherItChangedAnything(t *testing.T) {
	for name, tc := range map[string]struct {
		reply     error
		unchanged bool
	}{
		"an answer to the request": {resourcev2.NewError("CONFLICT", "It changed."), true},
		"a limit of the server":    {resourcev2.NewError("RESOURCE_LIMIT", "Slow down."), false},
		"a class marked unknown":   {MarkOutcomeUnknown(resourcev2.NewError("CONFLICT", "It changed.")), false},
		"a partial result":         {resourcev2.NewError("PARTIAL_RESULT", "It may have been done."), false},
	} {
		t.Run(name, func(t *testing.T) {
			hub, provider, ctx, request, _ := pagePluginFixture(t, sdkaction.EffectWrite, true)
			usePipelineGuardRecorder(t, hub)
			provider.replyErr = tc.reply
			_, _, err := hub.RunPageAction(pageRunContext(ctx), pipelineGuardPlugin, request)
			var problem *apperror.AppError
			require.ErrorAs(t, err, &problem)
			require.EqualValues(t, 1, provider.dispatches.Load())
			require.False(t, problem.NotDispatched)
			require.Equal(t, tc.unchanged, problem.Unchanged)
		})
	}

	hub, _, ctx, request, _ := pagePluginFixture(t, sdkaction.EffectWrite, true)
	_, _, err := hub.RunPageAction(pageLaneContext(ctx, laneRead), pipelineGuardPlugin, request)
	var problem *apperror.AppError
	require.ErrorAs(t, err, &problem)
	require.True(t, problem.Unchanged, "nothing was sent")
}
