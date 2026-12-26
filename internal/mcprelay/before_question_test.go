package mcprelay

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/toolcatalog"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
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
	_, err := h.relay.connections.StartConnection(invocation.HostContext(t.Context()), "alpha", "route-a")
	require.NoError(t, err)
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

// A call that can run asks what it asked before, on a connection that is started and on one that is not, and runs once.
func TestACallThatCanRunAsksAsBefore(t *testing.T) {
	for name, started := range map[string]bool{"started": true, "not started": false} {
		t.Run(name, func(t *testing.T) {
			var runs atomic.Int32
			h := newGroupHarness(t, func(context.Context, resourcev2.ActionRequest) error { runs.Add(1); return nil })
			if started {
				_, err := h.relay.connections.StartConnection(invocation.HostContext(t.Context()), "alpha", "route-a")
				require.NoError(t, err)
			}
			_, reply := h.rawConnect(t).clean(t, 7, "one")
			first := h.presenter.next(t)
			require.NotEqual(t, "exact", first.request.Stage)
			first.decide <- true
			second := h.presenter.next(t)
			require.Equal(t, "exact", second.request.Stage)
			second.decide <- true
			require.NotContains(t, receiveRelay(t, reply), `"isError":true`)
			require.Empty(t, h.presenter.shown)
			require.EqualValues(t, 1, runs.Load())
			h.endedRecords(t, 1)
		})
	}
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
