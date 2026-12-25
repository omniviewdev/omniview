package actions

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	hostactivity "github.com/omniviewdev/omniview/backend/pkg/activity"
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
