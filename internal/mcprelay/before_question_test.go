package mcprelay

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	"github.com/omniviewdev/omniview/backend/pkg/toolcatalog"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
)

// groupedCall is the arguments of a call of the action group, with the members of the call and what it sends to the action.
func groupedCall(members, arguments string) string {
	return fmt.Sprintf(`{"connection_id":"route-a",%s"arguments":%s}`, members, arguments)
}

const (
	cleanMembers = `"operation":"action","resource_type":"opaque/items","action":"clean",`
	cleanRight   = `{"input":{"kind":"map","value":{"label":{"kind":"string","value":"one"}}}}`
	cleanWrong   = `{"input":{"kind":"map","value":{"label":"SENT-VALUE"}}}`
)

// refusedUnasked is a call that is answered with words and without a question, a run or a row.
func refusedUnasked(t *testing.T, h *harness, tool, arguments, words string) {
	t.Helper()
	_, reply := h.rawConnect(t).call(t, 7, tool, arguments)
	select {
	case said := <-reply:
		require.Contains(t, said, `"isError":true`)
		require.Contains(t, said, words)
		require.NotContains(t, said, sentMark)
	case question := <-h.presenter.shown:
		question.decide <- false
		t.Fatalf("the person was asked: %s", question.request.Stage)
	}
	require.Empty(t, h.activity.Snapshot().Records)
}

// A call whose arguments are wrong is refused before anybody is asked, for each kind of tool.
func TestACallThatCannotRunAsksNobody(t *testing.T) {
	var runs atomic.Int32
	h := newGroupHarness(t, func(context.Context, resourcev2.ActionRequest) error { runs.Add(1); return nil })
	startRoute(t, h)
	for name, tc := range map[string]struct{ arguments, words string }{
		"no action":         {groupedCall(`"operation":"action","resource_type":"opaque/items",`, cleanRight), "action is required"},
		"unknown operation": {groupedCall(`"operation":"get","resource_type":"opaque/items",`, cleanRight), "operation must be one of: action"},
		"unknown action":    {groupedCall(`"operation":"action","resource_type":"opaque/items","action":"none",`, cleanRight), "not advertised"},
		"a wrong shape":     {groupedCall(cleanMembers, cleanWrong), "arguments.input.value.label: expected object"},
	} {
		t.Run(name, func(t *testing.T) { refusedUnasked(t, h, groupActionName, tc.arguments, tc.words) })
	}
	require.Zero(t, runs.Load())
}

func TestAPluginsToolAndAHostToolThatCannotRunAskNobody(t *testing.T) {
	h := newChangeHarness(t)
	refusedUnasked(t, h, changeToolName, `{"connection_id":"prod","name":7,"SENT-VALUE":1}`, "arguments do not match the tool's schema: ")

	host := hostToolOf("omniview/fixture.change.v1", sdkaction.EffectWrite)
	h = newHarnessWith(t, func(o *Options) {
		o.HostTools = []toolcatalog.HostTools{idFamily{declared: []toolcatalog.HostTool{host}}}
	})
	require.NoError(t, h.service.SetToolOverride(h.settingsCtx, Scope{}, "omniview_fixture_change", ToolOverride{Enabled: new(true), Confirm: new(true)}))
	refusedUnasked(t, h, "omniview_fixture_change", `{"SENT-VALUE":1}`, "arguments do not match the tool's schema")
}

// A connection that is not started is not started to look at the arguments: that is what the first question is about. What can be seen without it is refused at once.
func TestAConnectionIsNotStartedBeforeTheQuestion(t *testing.T) {
	h, provider, _ := newNativeRelayHarness(t, &generatedNativeSource{actions: true, actionDescriptors: []sdkaction.Descriptor{groupChangeDescriptor()}}, nil)
	require.NoError(t, h.service.SetToolOverride(h.settingsCtx, Scope{}, groupActionName, ToolOverride{Enabled: new(true)}))
	refusedUnasked(t, h, groupActionName, groupedCall(`"operation":"action","resource_type":"opaque/items",`, cleanRight), "action is required")
	require.False(t, provider.started.Load())

	_, reply := h.rawConnect(t).call(t, 8, groupActionName, groupedCall(cleanMembers, cleanWrong))
	question := h.presenter.next(t)
	require.False(t, provider.started.Load())
	question.decide <- true
	require.Contains(t, receiveRelay(t, reply), "arguments.input.value.label: expected object")
}

// startRoute has the connection of the group's harness started, as a person does.
func startRoute(t *testing.T, h *harness) {
	t.Helper()
	_, err := h.relay.connections.StartConnection(invocation.HostContext(t.Context()), "alpha", "route-a")
	require.NoError(t, err)
}

// On a connection that is up the person is asked once, about the change. The one that is not is asked about first. Each runs once, and leaves one row.
func TestAConnectionThatIsUpIsNotAskedAbout(t *testing.T) {
	for name, tc := range map[string]struct {
		started bool
		stages  []string
	}{"started": {true, []string{stageExact}}, "not started": {false, []string{"group", stageExact}}} {
		t.Run(name, func(t *testing.T) {
			var runs atomic.Int32
			h, provider, _ := newNativeRelayHarness(t, &generatedNativeSource{actions: true, actionDescriptors: []sdkaction.Descriptor{groupChangeDescriptor()}}, nil)
			provider.actionHook = func(context.Context, resourcev2.ActionRequest) error { runs.Add(1); return nil }
			require.NoError(t, h.service.SetToolOverride(h.settingsCtx, Scope{}, groupActionName, ToolOverride{Enabled: new(true)}))
			if tc.started {
				startRoute(t, h)
			}
			_, reply := h.rawConnect(t).clean(t, 7, "one")
			for _, stage := range tc.stages {
				question := h.presenter.next(t)
				require.Equal(t, stage, question.request.Stage)
				require.Zero(t, runs.Load())
				if stage == stageExact {
					require.Len(t, h.activity.Snapshot().Records, 1, "the row is there while the change is asked about")
				}
				question.decide <- true
			}
			require.NotContains(t, receiveRelay(t, reply), `"isError":true`)
			require.Empty(t, h.presenter.shown)
			require.EqualValues(t, 1, runs.Load())
			require.EqualValues(t, 1, provider.starts.Load(), "a connection that is up is not started again")
			h.endedRecords(t, 1)
		})
	}
}

// A no to the one question runs nothing.
func TestANoToTheOneQuestionRunsNothing(t *testing.T) {
	h := newGroupHarness(t, func(context.Context, resourcev2.ActionRequest) error { t.Error("it ran"); return nil })
	startRoute(t, h)
	_, reply := h.rawConnect(t).clean(t, 7, "one")
	h.presenter.next(t).decide <- false
	require.Contains(t, receiveRelay(t, reply), "denied")
}

// A person who asks to be asked about a group of reads is asked about each read once, and about the list of what there is, which has no other question.
func TestAGroupThatThePersonIsAskedAboutStillAsks(t *testing.T) {
	h, _, _ := newNativeRelayHarness(t, &generatedNativeSource{actions: true}, nil)
	for _, name := range []string{"alpha_resource_read", "alpha_resource_discover"} {
		require.NoError(t, h.service.SetToolOverride(h.settingsCtx, Scope{}, name, ToolOverride{Confirm: new(true)}))
	}
	startRoute(t, h)
	c := h.rawConnect(t)
	for tool, tc := range map[string]struct{ arguments, stage string }{
		"alpha_resource_read":     {`{"connection_id":"route-a","operation":"enumerate","resource_type":"opaque/items","arguments":{"limit":1}}`, stageExact},
		"alpha_resource_discover": {`{"connection_id":"route-a","operation":"catalog","arguments":{}}`, "group"},
	} {
		_, reply := c.call(t, 7, tool, tc.arguments)
		question := h.presenter.next(t)
		require.Equal(t, tc.stage, question.request.Stage, tool)
		question.decide <- true
		require.NotContains(t, receiveRelay(t, reply), `"isError":true`)
	}
	require.Empty(t, h.presenter.shown)
}

// The check of a plugin's tool is the hub's own, for the numbers that it does not take too.
func TestAPluginsToolIsCheckedAsTheHubDoes(t *testing.T) {
	pin := sdkaction.Descriptor{ParamsSchema: closedFixtureSchema(map[string]sdkaction.SchemaProperty{"count": {Type: sdkaction.SchemaNumber}}, "count")}
	tool := ToolInfo{PluginID: "alpha", actionPin: &pin}
	require.NoError(t, pluginToolCannotRun(tool, []byte(`{"count":7}`)))
	for _, number := range []string{"18446744073709551616", "1e400"} {
		require.EqualError(t, pluginToolCannotRun(tool, []byte(`{"count":`+number+`}`)), toolShapeRefused)
	}
}

// A yes to a call can do nothing where its connection needs a person first: nobody is asked, and the agent hears why.
func TestNobodyIsAskedAboutACallWhoseConnectionNeedsAPerson(t *testing.T) {
	login := func(code string) func(*testing.T, *harness, *oneObject) {
		return func(t *testing.T, h *harness, o *oneObject) {
			t.Helper()
			controller, ok := h.relay.connections.(resource.Controller)
			require.True(t, ok)
			host := invocation.HostContext(t.Context())
			_, err := controller.StopConnection(host, "alpha", "route-a")
			require.NoError(t, err)
			o.login.Store(code)
			_, err = controller.StartConnection(host, "alpha", "route-a")
			require.Error(t, err)
		}
	}
	for name, tc := range map[string]struct {
		before func(*testing.T, *harness, *oneObject)
		words  string
	}{
		"its login is refused":      {login("UNAUTHORIZED"), loginEnded},
		"its login is not finished": {login("CONFLICT"), loginEnded},
		"a person disconnected it": {func(t *testing.T, h *harness, _ *oneObject) {
			t.Helper()
			controller, ok := h.relay.connections.(resource.Controller)
			require.True(t, ok)
			_, err := (&resource.ServiceWrapper{Ctrl: controller}).DisconnectConnection(invocation.HostContext(t.Context()), "alpha", "route-a", false)
			require.NoError(t, err)
		}, resource.ConnectionDisconnectedSentence},
	} {
		t.Run(name, func(t *testing.T) {
			h, object, write := newPinnedHarness(t)
			tc.before(t, h, object)
			asked := object.asked.Load()
			done := write("delete", map[string]any{})
			select {
			case reply := <-done:
				require.Contains(t, refused(t, object, reply), tc.words)
			case shown := <-h.presenter.shown:
				shown.decide <- false
				t.Fatalf("the person was asked: %s", shown.request.Stage)
			}
			require.Equal(t, asked, object.asked.Load(), "nothing is started")
		})
	}
}

func TestAnAgentHearsThatAPluginKeepsStopping(t *testing.T) {
	result, err := toolResponse(t.Context(), ToolInfo{}, nil, nil, apperror.ForResource(resource.ErrPluginKeepsStopping, ""))
	require.NoError(t, err)
	said, failed := toolText(t, result, nil)
	require.True(t, failed)
	require.Contains(t, said, "keeps stopping")
	require.Contains(t, said, "press Connect")
	require.Equal(t, resource.PluginKeepsStoppingSentence, notUp(sdktypes.ConnectionStatus{}, resource.ErrPluginKeepsStopping))
	require.Equal(t, resource.ConnectionDisconnectedSentence, notUp(sdktypes.ConnectionStatus{}, resource.ErrConnectionDisconnected))
}
