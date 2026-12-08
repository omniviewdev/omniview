package devtools

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/devserver"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
	sdktools "github.com/omniviewdev/plugin-sdk/pkg/v1/tools"
)

func toolsByName(tools *Tools) map[string]sdktools.Tool {
	out := map[string]sdktools.Tool{}
	for _, tool := range tools.Tools() {
		out[tool.Name] = tool
	}
	return out
}

// call runs a tool the way the MCP relay does: the host's context, and the
// arguments as the agent sent them.
func call(t *testing.T, tools *Tools, name, arguments string) *sdktools.Result {
	t.Helper()
	tool, ok := toolsByName(tools)[name]
	require.True(t, ok, "no tool %s", name)
	result, err := tool.Handler(&sdktypes.PluginContext{Context: context.Background()}, json.RawMessage(arguments))
	require.NoError(t, err, "a tool answers its failures as a result")
	require.NotNil(t, result)
	return result
}

func text(result *sdktools.Result) string {
	if len(result.Content) == 0 {
		return ""
	}
	return result.Content[0].Text
}

// schema resolves a tool's input schema as the MCP relay does before it
// offers the tool: a schema that does not resolve is never offered.
func schema(t *testing.T, tool sdktools.Tool) *jsonschema.Resolved {
	t.Helper()
	var decoded jsonschema.Schema
	require.NoError(t, json.Unmarshal(tool.InputSchema, &decoded))
	resolved, err := decoded.Resolve(nil)
	require.NoError(t, err)
	return resolved
}

func valid(resolved *jsonschema.Resolved, arguments string) bool {
	var instance any
	if json.Unmarshal([]byte(arguments), &instance) != nil {
		return false
	}
	return resolved.Validate(instance) == nil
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
	for _, name := range []string{"dev_plugins", "dev_logs", "dev_problems"} {
		annotations := byName[name].Annotations
		require.NotNil(t, annotations.ReadOnly, name)
		assert.True(t, *annotations.ReadOnly, name)
	}
	for _, name := range []string{"dev_load", "dev_unload", "dev_reload", "dev_rebuild"} {
		annotations := byName[name].Annotations
		require.NotNil(t, annotations.ReadOnly, name)
		assert.False(t, *annotations.ReadOnly, name)
		require.NotNil(t, annotations.Destructive, name)
		assert.Equal(t, name == "dev_unload", *annotations.Destructive, name)
	}
	for name, tool := range byName {
		assert.Equal(t, sdktools.ScopePlugin, tool.Scope, name)
		assert.NotEmpty(t, tool.Description, name)
		schema(t, tool)
	}
	assert.Equal(t, "omniview", tools.ID())
	assert.Equal(t, "Omniview", tools.Name())
}

func TestTheSchemasRefuseWhatTheToolsCannotRun(t *testing.T) {
	service, _ := newService(t, newFakeHost(devPlugin("p", "Plugin", "resource")))
	byName := toolsByName(service.MCPTools())

	logs := schema(t, byName["dev_logs"])
	assert.True(t, valid(logs, `{"plugin_id":"p"}`))
	assert.True(t, valid(logs, `{"plugin_id":"p","after":12,"limit":1000}`))
	assert.False(t, valid(logs, `{}`), "the plugin is required")
	assert.False(t, valid(logs, `{"plugin_id":""}`))
	assert.False(t, valid(logs, `{"plugin_id":"p","limit":1001}`), "one answer holds a build's output at most")
	assert.False(t, valid(logs, `{"plugin_id":"p","after":-1}`))
	assert.False(t, valid(logs, `{"plugin_id":"p","follow":true}`), "an argument no handler reads is refused")

	plugins := schema(t, byName["dev_plugins"])
	assert.True(t, valid(plugins, `{}`))
	assert.False(t, valid(plugins, `{"plugin_id":"p"}`))
}

func TestDevPluginsListsTheSnapshot(t *testing.T) {
	host := newFakeHost(devPlugin("p", "Plugin", "resource"))
	host.states["p"] = ready("p", "g1")
	service, _ := newService(t, host)

	result := call(t, service.MCPTools(), "dev_plugins", `{}`)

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
	require.NoError(t, json.Unmarshal(call(t, tools, "dev_logs", `{"plugin_id":"p"}`).StructuredContent, &page))
	require.Len(t, page.Entries, defaultLogLines)
	assert.Equal(t, uint64(101), page.Entries[0].Seq, "the last lines")
	assert.Equal(t, uint64(300), page.Next)

	require.NoError(t, json.Unmarshal(call(t, tools, "dev_logs", `{"plugin_id":"p","after":295,"limit":3}`).StructuredContent, &page))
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

	result := call(t, service.MCPTools(), "dev_rebuild", `{"plugin_id":"p"}`)

	require.False(t, result.IsError, "the build ran: its failure is what the agent asked to learn")
	var answer actionResult
	require.NoError(t, json.Unmarshal(result.StructuredContent, &answer))
	assert.False(t, answer.OK)
	assert.Equal(t, "pkg/main.go:3:1: undefined: x", answer.Error)
	assert.Equal(t, "p", answer.Plugin.ID)
	require.Len(t, answer.Plugin.Problems, 1)
	assert.Equal(t, "pkg/main.go:3:1", answer.Plugin.Problems[0].Location)

	host.set(func(h *fakeHost) { delete(h.fail, "rebuild") })
	result = call(t, service.MCPTools(), "dev_rebuild", `{"plugin_id":"p"}`)
	var built actionResult
	require.NoError(t, json.Unmarshal(result.StructuredContent, &built))
	assert.True(t, built.OK)
	assert.Empty(t, built.Error)
}

func TestAnActionThePluginDoesNotOfferIsAnErrorOfTheCall(t *testing.T) {
	host := newFakeHost(devPlugin("p", "Plugin", "resource"))
	host.states["p"] = ready("p", "g1")
	service, _ := newService(t, host)

	result := call(t, service.MCPTools(), "dev_load", `{"plugin_id":"p"}`)

	assert.True(t, result.IsError)
	assert.Equal(t, "Cannot start p: The plugin is running: stop it first.", text(result))
	assert.Empty(t, host.madeCalls())
}

func TestDevUnloadStopsThePlugin(t *testing.T) {
	host := newFakeHost(devPlugin("p", "Plugin", "resource"))
	host.states["p"] = ready("p", "g1")
	service, _ := newService(t, host)

	result := call(t, service.MCPTools(), "dev_unload", `{"plugin_id":"p"}`)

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

	result := call(t, service.MCPTools(), "dev_problems", `{"plugin_id":"p"}`)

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
		"dev_problems": "Plugin not found: No plugin with id 'missing' was found.",
		"dev_logs":     "Plugin not found: No plugin with id 'missing' was found.",
		"dev_reload":   "Plugin not found: No plugin with id 'missing' was found.",
	} {
		result := call(t, tools, name, `{"plugin_id":"missing"}`)
		assert.True(t, result.IsError, name)
		assert.Equal(t, want, text(result), name)
	}
	result := call(t, tools, "dev_rebuild", `{"plugin_id":"installed"}`)
	assert.True(t, result.IsError)
	assert.Equal(t, "Not linked for development: Plugin 'installed' is not linked for development.", text(result))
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

	result := call(t, tools, "dev_reload", `{"plugin_id":"p"}`)

	var answer actionResult
	require.NoError(t, json.Unmarshal(result.StructuredContent, &answer))
	assert.True(t, answer.OK, answer.Error)
	assert.Equal(t, []int{7}, offered)
}
