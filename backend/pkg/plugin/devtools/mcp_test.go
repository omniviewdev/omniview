package devtools

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/actions/actionstest"
	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/devserver"
	"github.com/omniviewdev/omniview/backend/pkg/toolcatalog"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	"github.com/omniviewdev/plugin-sdk/pkg/ident"
)

func toolsByName(tools *Tools) map[string]toolcatalog.HostTool {
	out := map[string]toolcatalog.HostTool{}
	for _, tool := range tools.Tools() {
		out[tool.ID] = tool
	}
	return out
}

// call runs a tool the way the MCP relay does: the host's context, and the
// arguments as the agent sent them.
func call(t *testing.T, tools *Tools, name, arguments string) toolcatalog.HostResult {
	t.Helper()
	tool, ok := toolsByName(tools)[name]
	require.True(t, ok, "no tool %s", name)
	// The person's size at the most: what these tests read is the answers whole. The tests of the size are in fit_test.go.
	result, err := tool.Handler(agentout.WithResponseBytes(context.Background(), agentout.MaxResponseBytes), json.RawMessage(arguments))
	require.NoError(t, err, "a tool answers its failures as a result")
	require.NotNil(t, result.Reply)
	return result
}

func text(result toolcatalog.HostResult) string {
	if len(result.Content) == 0 {
		return ""
	}
	return result.Content[0].Text
}

func valid(schema *sdkaction.Schema, arguments string) bool {
	return sdkaction.ValidateJSONValue(*schema, []byte(arguments)) == nil
}

func TestTheToolsAreOfferedOnlyWhileAPluginIsLinkedForDevelopment(t *testing.T) {
	host := newFakeHost()
	service, _ := newService(t, host)
	tools := service.MCPTools()
	heard := 0
	stop := tools.Subscribe(func() { heard++ })
	defer stop()

	assert.Empty(t, tools.Tools(), "a person who develops no plugin is offered no development tool")

	host.set(func(h *fakeHost) { h.plugins["p"] = devPlugin("p", "Plugin", "resource") })
	service.List() // the host's events make the service read the host again (Changed); a read of the list does it at once, and the tools are answered from what it holds
	byName := toolsByName(tools)
	assert.Equal(t, 1, heard, "the relay is told to ask again")
	require.Len(t, byName, 7)
	for _, name := range []string{toolPlugins, toolLogs, toolProblems} {
		assert.Equal(t, sdkaction.EffectRead, byName[name].Effect, name)
	}
	for _, name := range []string{toolLoad, toolReload, toolRebuild} {
		assert.Equal(t, sdkaction.EffectWrite, byName[name].Effect, name)
	}
	assert.Equal(t, sdkaction.EffectDestructive, byName[toolUnload].Effect)
	for id, tool := range byName {
		assert.Equal(t, sdkaction.ScopePlugin, tool.Scope, id)
		assert.NotEmpty(t, tool.Description, id)
		_, err := ident.ParseHostActionID(id)
		require.NoError(t, err, id)
		// What an agent reads of a tool is held to the limits that a descriptor's search text keeps (a label, and a description whose first sentence is short): the host catalog drops a tool that breaks them.
		require.NoError(t, actionstest.SearchLimits(tool.Descriptor), id)
		assert.False(t, tool.Streaming, id)
		// A dry-run declaration would silently remove a tool from agents: the relay offers only tools with no preview.
		assert.Empty(t, tool.Preview, id)
		assert.NotNil(t, tool.ParamsSchema, id)
		assert.NotEmpty(t, tool.Keywords, id)
		assert.NoError(t, sdkaction.ValidateKeywords(tool.Keywords), id)
		assert.NoError(t, sdkaction.Validate(tool.Descriptor), id)
	}
	assert.Equal(t, ident.HostPlugin, tools.ID())
	assert.Equal(t, "Omniview", tools.Name())
}

// The catalog may be read first, while a plugin is linked: the family's first read makes the service's first snapshot, which tells the subscribers, and the
// catalog is one of them. That call comes back into the catalog during the read it is in, and must neither wait for it nor be lost.
func TestTheHostCatalogReadFirstWhileAPluginIsLinkedDoesNotWaitOnItself(t *testing.T) {
	host := newFakeHost(devPlugin("p", "Plugin", "resource"))
	service, _ := newService(t, host)
	catalog := actions.NewHostCatalog(service.MCPTools())
	t.Cleanup(catalog.Close)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	listed := make(chan int, 1)
	go func() {
		entries, _ := catalog.List()
		listed <- len(entries)
	}()
	select {
	case count := <-listed:
		assert.Equal(t, 7, count)
	case <-ctx.Done():
		t.Fatal("the first read of the catalog waits for itself")
	}
}

// The host catalog is built before the host loads its plugins. It reads nothing then: a read at that moment would make the service's first snapshot an empty one,
// and the relay's first discovery would be told of the plugins as a change, after it listed the tools.
func TestBuildingTheHostCatalogBeforeThePluginsLoadCostsTheRelayNoNotification(t *testing.T) {
	// first discovery is what the relay sees when it first asks, after the bootstrap loaded a plugin linked for development: the tools it lists, and how often it
	// was told to ask again.
	firstDiscovery := func(t *testing.T, withCatalog bool) [2]int {
		t.Helper()
		heard := 0
		host := newFakeHost()
		service, _ := newService(t, host)
		tools := service.MCPTools()
		if withCatalog {
			catalog := actions.NewHostCatalog(tools)
			t.Cleanup(catalog.Close)
		}
		stop := tools.Subscribe(func() { heard++ })
		defer stop()
		host.set(func(h *fakeHost) { h.plugins["p"] = devPlugin("p", "Plugin", "resource") })
		return [2]int{len(tools.Tools()), heard}
	}
	base := firstDiscovery(t, false)
	require.Equal(t, 7, base[0])
	with := firstDiscovery(t, true)
	assert.Equal(t, base[0], with[0], "the relay's first discovery lists the tools of the linked plugin, as it does without the catalog")
	assert.Equal(t, base[1], with[1], "and is told of no change that it is not told of without the catalog")
}

// An agent calls a tool, and a person keeps a switch or an override for it, by its name in MCP. The id of a tool is the host's form, and the name is
// what the id makes: this table is the names the tools have always had.
func TestTheToolsKeepTheirNamesInMCP(t *testing.T) {
	service, _ := newService(t, newFakeHost(devPlugin("p", "Plugin", "resource")))
	want := map[string]string{
		"omniview/dev.plugins.v1":  "omniview_dev_plugins",
		"omniview/dev.load.v1":     "omniview_dev_load",
		"omniview/dev.unload.v1":   "omniview_dev_unload",
		"omniview/dev.reload.v1":   "omniview_dev_reload",
		"omniview/dev.rebuild.v1":  "omniview_dev_rebuild",
		"omniview/dev.logs.v1":     "omniview_dev_logs",
		"omniview/dev.problems.v1": "omniview_dev_problems",
	}
	got := map[string]string{}
	for id := range toolsByName(service.MCPTools()) {
		parsed, err := ident.ParseHostActionID(id)
		require.NoError(t, err, id)
		assert.Equal(t, id, parsed.String(), "an id has one text")
		got[id] = parsed.MCPName()
	}
	assert.Equal(t, want, got)
}

func TestTheSchemasRefuseWhatTheToolsCannotRun(t *testing.T) {
	service, _ := newService(t, newFakeHost(devPlugin("p", "Plugin", "resource")))
	byName := toolsByName(service.MCPTools())

	logs := byName[toolLogs].ParamsSchema
	require.NotNil(t, logs)
	assert.True(t, valid(logs, `{"plugin_id":"p"}`))
	assert.True(t, valid(logs, `{"plugin_id":"p","after":12,"limit":1000}`))
	assert.False(t, valid(logs, `{}`), "the plugin is required")
	assert.False(t, valid(logs, `{"plugin_id":""}`))
	assert.False(t, valid(logs, `{"plugin_id":"p","limit":1001}`), "one answer holds a build's output at most")
	assert.False(t, valid(logs, `{"plugin_id":"p","after":-1}`))
	assert.False(t, valid(logs, `{"plugin_id":"p","follow":true}`), "an argument no handler reads is refused")

	plugins := byName[toolPlugins].ParamsSchema
	require.NotNil(t, plugins)
	assert.True(t, valid(plugins, `{}`))
	assert.False(t, valid(plugins, `{"plugin_id":"p"}`))
}

func TestDevPluginsListsTheSnapshot(t *testing.T) {
	host := newFakeHost(devPlugin("p", "Plugin", "resource"))
	host.states["p"] = ready("p", "g1")
	service, _ := newService(t, host)

	result := call(t, service.MCPTools(), toolPlugins, `{}`)

	require.False(t, result.IsError, text(result))
	var snapshot Snapshot
	require.NoError(t, json.Unmarshal(result.StructuredContent, &snapshot))
	require.Len(t, snapshot.Plugins, 1)
	assert.Equal(t, PhaseReady, snapshot.Plugins[0].Phase)
	assert.Equal(t, ActionRestart, snapshot.Plugins[0].Actions[0].Action)
}

func TestDevLogsReadsTheLastLinesOrTheLinesAfterACursor(t *testing.T) {
	host := newFakeHost(devPlugin("p", "Plugin", "resource"))
	for seq := range uint64(300) {
		host.logs["p"] = append(host.logs["p"], devserver.LogEntry{Seq: seq + 1, Source: "go-build", Message: "line"})
	}
	service, _ := newService(t, host)
	tools := service.MCPTools()

	var page LogPage
	require.NoError(t, json.Unmarshal(call(t, tools, toolLogs, `{"plugin_id":"p"}`).StructuredContent, &page))
	require.Len(t, page.Entries, agentout.DevLogLinesDefault)
	assert.Equal(t, uint64(101), page.Entries[0].Seq, "the last lines")
	assert.Equal(t, uint64(300), page.Next)

	require.NoError(t, json.Unmarshal(call(t, tools, toolLogs, `{"plugin_id":"p","after":295,"limit":3}`).StructuredContent, &page))
	assert.Equal(t, []uint64{296, 297, 298}, seqs(page))
	assert.True(t, page.More)
	assert.Equal(t, uint64(298), page.Next, "the cursor of the next call")
}

func TestAnActionThatRanAndFailedIsAnAnswer(t *testing.T) {
	host := newFakeHost(devPlugin("p", "Plugin", "resource"))
	host.states["p"] = ready("p", "g1")
	host.problems["p"] = []devserver.Problem{{
		Source: "go-build", Severity: devserver.SeverityError, File: "/src/p/pkg/main.go",
		Location: "pkg/main.go:3:1", Line: 3, Column: 1, Message: "undefined: x",
	}}
	host.fail["rebuild"] = errors.New("# example.com/p/pkg\npkg/main.go:3:1: undefined: x")
	service, _ := newService(t, host)

	result := call(t, service.MCPTools(), toolRebuild, `{"plugin_id":"p"}`)

	require.False(t, result.IsError, "the build ran: its failure is what the agent asked to learn")
	require.Equal(t, sdkaction.OutcomeFailed, result.Outcome, "a normal MCP answer is not an operation success")
	var answer actionResult
	require.NoError(t, json.Unmarshal(result.StructuredContent, &answer))
	assert.False(t, answer.OK)
	assert.Equal(t, "pkg/main.go:3:1: undefined: x", answer.Error)
	assert.Equal(t, "p", answer.Plugin.ID)
	require.Len(t, answer.Plugin.Problems, 1)
	assert.Equal(t, "pkg/main.go:3:1", answer.Plugin.Problems[0].Location)

	host.set(func(h *fakeHost) { delete(h.fail, "rebuild") })
	result = call(t, service.MCPTools(), toolRebuild, `{"plugin_id":"p"}`)
	require.Equal(t, sdkaction.OutcomeSucceeded, result.Outcome)
	var built actionResult
	require.NoError(t, json.Unmarshal(result.StructuredContent, &built))
	assert.True(t, built.OK)
	assert.Empty(t, built.Error)
}

func TestAnActionThePluginDoesNotOfferIsAnErrorOfTheCall(t *testing.T) {
	host := newFakeHost(devPlugin("p", "Plugin", "resource"))
	host.states["p"] = ready("p", "g1")
	service, _ := newService(t, host)

	result := call(t, service.MCPTools(), toolLoad, `{"plugin_id":"p"}`)

	assert.True(t, result.IsError)
	assert.Equal(t, "Cannot start p: The plugin is running: stop it first.", text(result))
	assert.Empty(t, host.madeCalls())
}

func TestDevUnloadStopsThePlugin(t *testing.T) {
	host := newFakeHost(devPlugin("p", "Plugin", "resource"))
	host.states["p"] = ready("p", "g1")
	service, _ := newService(t, host)

	result := call(t, service.MCPTools(), toolUnload, `{"plugin_id":"p"}`)

	var answer actionResult
	require.NoError(t, json.Unmarshal(result.StructuredContent, &answer))
	assert.True(t, answer.OK)
	assert.Equal(t, PhaseStopped, answer.Plugin.Phase)
	assert.Equal(t, []string{"stop p"}, host.madeCalls())
}

func TestDevProblemsSaysWhyThePluginFailed(t *testing.T) {
	host := newFakeHost(devPlugin("p", "Plugin", "resource"))
	state := ready("p", "g1")
	state.BuildStatus = devserver.StageError
	state.LastError = "build failed: exit status 1"
	host.states["p"] = state
	host.problems["p"] = []devserver.Problem{{Source: "go-build", Severity: devserver.SeverityError, Message: "undefined: x"}}
	service, _ := newService(t, host)

	result := call(t, service.MCPTools(), toolProblems, `{"plugin_id":"p"}`)

	var answer problemsResult
	require.NoError(t, json.Unmarshal(result.StructuredContent, &answer))
	assert.Equal(t, PhaseFailed, answer.Phase)
	assert.Equal(t, "build failed: exit status 1", answer.Error)
	require.Len(t, answer.Problems, 1)
	assert.Equal(t, "undefined: x", answer.Problems[0].Message)
}

func TestAPluginTheToolsDoNotKnowIsSaidInWords(t *testing.T) {
	installed := devPlugin("installed", "Installed", "resource")
	installed.DevMode = false
	service, _ := newService(t, newFakeHost(devPlugin("p", "Plugin", "resource"), installed))
	tools := service.MCPTools()

	for name, want := range map[string]string{
		toolProblems: "Plugin not found: No plugin with id " + echoed("missing") + " was found.",
		toolLogs:     "Plugin not found: No plugin with id " + echoed("missing") + " was found.",
		toolReload:   "Plugin not found: No plugin with id " + echoed("missing") + " was found.",
	} {
		result := call(t, tools, name, `{"plugin_id":"missing"}`)
		assert.True(t, result.IsError, name)
		assert.Equal(t, want, text(result), name)
	}
	result := call(t, tools, toolRebuild, `{"plugin_id":"installed"}`)
	assert.True(t, result.IsError)
	assert.Equal(t, "Not linked for development: Plugin "+echoed("installed")+" is not linked for development.", text(result))
}

// The relay asks for the tools again whenever the plugins' tools change, and
// retires a running call whose tool is gone. A reload takes the plugin's record
// out of the manager's list for a moment: the tools must stay offered then, or
// the call that reloads the plugin retires itself.
func TestTheToolsStayOfferedWhileTheirCallReloadsThePlugin(t *testing.T) {
	host := newFakeHost(devPlugin("p", "Plugin", "resource"))
	host.states["p"] = ready("p", "g1")
	service, _ := newService(t, host)
	tools := service.MCPTools()
	var offered []int
	host.gap = func() { offered = append(offered, len(tools.Tools())) }

	result := call(t, tools, toolReload, `{"plugin_id":"p"}`)

	var answer actionResult
	require.NoError(t, json.Unmarshal(result.StructuredContent, &answer))
	assert.True(t, answer.OK, answer.Error)
	assert.Equal(t, []int{7}, offered)
}
