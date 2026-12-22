package toolcatalog_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/toolcatalog"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const hostToolID = "omniview/fixture.echo.v1"

func agentTool(id string, change func(*sdkaction.Descriptor)) sdkaction.Descriptor {
	d := sdkaction.Descriptor{
		ID: id, Scope: sdkaction.ScopePlugin, Effect: sdkaction.EffectRead,
		ParamsSchema: &sdkaction.Schema{AdditionalProperties: new(false)},
	}
	if change != nil {
		change(&d)
	}
	return d
}

func admit(d sdkaction.Descriptor, kind toolcatalog.ToolKind) error {
	_, err := toolcatalog.Admit("fixture-plugin", d, kind)
	return err
}

// A tool an agent is offered is a unary action with a schema for its parameters, of plugin or connection scope, and one document that fits the bound. These are the rules that
// the tools lane of the SDK held every tool to; the host holds them itself. Each descriptor here is a valid action, so the rule that refuses it is the lane's.
func TestAnAgentToolIsAUnaryActionWithASchemaOfPluginOrConnectionScope(t *testing.T) {
	follows := &sdkaction.Follows{Self: false, Types: []string{"widgets"}, Where: sdkaction.FollowEverywhere, Dimension: ""}
	for name, change := range map[string]func(*sdkaction.Descriptor){
		"streams":                func(d *sdkaction.Descriptor) { d.Streaming = true },
		"opens a window":         func(d *sdkaction.Descriptor) { d.Effect = sdkaction.EffectOpenUI },
		"has a preview":          func(d *sdkaction.Descriptor) { d.Effect, d.Preview = sdkaction.EffectWrite, sdkaction.PreviewDryRun },
		"follows records":        func(d *sdkaction.Descriptor) { d.Scope, d.Follows = sdkaction.ScopeConnection, follows },
		"has no parameter shape": func(d *sdkaction.Descriptor) { d.ParamsSchema = nil },
		"is of instance scope":   func(d *sdkaction.Descriptor) { d.Scope = sdkaction.ScopeInstance },
		"is of type scope":       func(d *sdkaction.Descriptor) { d.Scope = sdkaction.ScopeType },
		"has a document over the bound": func(d *sdkaction.Descriptor) {
			d.Description = strings.Repeat("x", resourcev2.MaxDocumentBytes)
		},
	} {
		for kind, id := range map[toolcatalog.ToolKind]string{toolcatalog.PluginKind: "ping", toolcatalog.HostKind: hostToolID} {
			d := agentTool(id, change)
			if !strings.Contains(name, "bound") { // a document over the bound is not a valid action either
				require.NoError(t, sdkaction.Validate(d), "a tool that %s is a valid action", name)
			}
			err := admit(d, kind)
			require.Error(t, err, "a tool that %s is refused", name)
			require.NotErrorIs(t, err, toolcatalog.ErrToolName, name)
		}
	}
}

func TestAnAdmittedToolSaysItsNameAndSchemas(t *testing.T) {
	plugin, err := toolcatalog.Admit("fixture-plugin", agentTool("ping", nil), toolcatalog.PluginKind)
	require.NoError(t, err)
	assert.Equal(t, "fixture-plugin_ping", plugin.MCPName)
	assert.NotNil(t, plugin.InputSchema)
	assert.Nil(t, plugin.OutputSchema)
	digest, err := sdkaction.DescriptorDigest(agentTool("ping", nil))
	require.NoError(t, err)
	assert.Equal(t, digest, plugin.Digest)

	host, err := toolcatalog.Admit("omniview", agentTool(hostToolID, func(d *sdkaction.Descriptor) {
		d.OutputSchema = &sdkaction.Schema{AdditionalProperties: new(false)}
	}), toolcatalog.HostKind)
	require.NoError(t, err)
	assert.Equal(t, "omniview_fixture_echo", host.MCPName)
	assert.NotNil(t, host.OutputSchema)
	assert.NotNil(t, host.Output)

	require.NoError(t, admit(agentTool("scale", func(d *sdkaction.Descriptor) { d.Scope = sdkaction.ScopeConnection }), toolcatalog.PluginKind))
}

// An id is held to the rule of its own kind and never to the other: a plugin's follows the tool id rule, a host's the host id form, and the one is not the other.
func TestAnAgentToolIDIsHeldToTheRuleOfItsOwnKind(t *testing.T) {
	for _, id := range []string{"", "Find", "find-it", "find.it", "find it", strings.Repeat("a", 65), hostToolID} {
		require.ErrorIs(t, admit(agentTool(id, nil), toolcatalog.PluginKind), toolcatalog.ErrToolName, "%q is not a plugin's tool id", id)
	}
	require.NoError(t, admit(agentTool(strings.Repeat("a", 64), nil), toolcatalog.PluginKind))
	for _, id := range []string{"echo", "omniview_fixture_echo", "omniview/echo.v1", "omniview/fixture.echo", "omniview/Fixture.echo.v1", toolcatalog.HostDeleteID} {
		require.ErrorIs(t, admit(agentTool(id, nil), toolcatalog.HostKind), toolcatalog.ErrToolName, "%q is not a host tool id", id)
	}
	refused, err := toolcatalog.Admit("fixture-plugin", agentTool("Find", nil), toolcatalog.PluginKind)
	require.Error(t, err)
	require.Equal(t, "fixture-plugin_Find", refused.MCPName, "a refused tool is still named")
}

// The relay adds connection_id to the schema of a connection tool, so a descriptor that has one already, or a shape the
// relay cannot add to, is refused.
func TestAConnectionToolLeavesTheConnectionIDToTheHost(t *testing.T) {
	for name, schema := range map[string]*sdkaction.Schema{
		"declares it": {Properties: map[string]sdkaction.SchemaProperty{"connection_id": {Type: sdkaction.SchemaString}}},
		"requires it": {Required: []string{"connection_id"}, Properties: map[string]sdkaction.SchemaProperty{"other": {Type: sdkaction.SchemaString}}},
	} {
		d := agentTool("ping", func(d *sdkaction.Descriptor) { d.ParamsSchema = schema })
		require.NoError(t, sdkaction.Validate(d), name)
		require.NoError(t, admit(d, toolcatalog.PluginKind), "a plugin tool takes no connection_id: %s", name)
		d.Scope = sdkaction.ScopeConnection
		require.Error(t, admit(d, toolcatalog.PluginKind), name)
	}
}

// A refused tool keeps what was projected before the rule that refused it: the output is read before the connection id is.
func TestARefusalKeepsWhatWasProjectedBeforeIt(t *testing.T) {
	refused, err := toolcatalog.Admit("fixture-plugin", agentTool("ping", func(d *sdkaction.Descriptor) {
		d.Scope = sdkaction.ScopeConnection
		d.ParamsSchema = &sdkaction.Schema{Properties: map[string]sdkaction.SchemaProperty{"connection_id": {Type: sdkaction.SchemaString}}}
		d.OutputSchema = &sdkaction.Schema{AdditionalProperties: new(false)}
	}), toolcatalog.PluginKind)
	require.Error(t, err)
	require.NotNil(t, refused.OutputSchema)
	require.NotNil(t, refused.Output)
	require.Nil(t, refused.InputSchema)
	require.Empty(t, refused.Digest)
}

// The rules of an author are not the rules of an installed plugin. A tool whose words are long is admitted: the host does not hold a plugin's text to the limits that the SDK
// keeps on what an author declares, so a plugin that is already installed is never refused for them.
func TestAnAgentToolWithLongWordsIsAdmitted(t *testing.T) {
	require.NoError(t, admit(agentTool("ping", func(d *sdkaction.Descriptor) {
		d.Label = strings.Repeat("l", 500)
		d.Description = strings.Repeat("d", 5000) + ". Second sentence."
	}), toolcatalog.PluginKind))
}

// What only a window uses is not part of the tool: an action that declares it is offered all the same.
func TestTheAgentViewOfAnActionDropsWhatOnlyAWindowUses(t *testing.T) {
	declared := agentTool("ping", func(d *sdkaction.Descriptor) {
		d.Scope, d.Effect, d.Preview = sdkaction.ScopeConnection, sdkaction.EffectWrite, sdkaction.PreviewDryRun
		d.OutputSchema = &sdkaction.Schema{}
		d.MinIntervalMs = 250
		d.Follows = &sdkaction.Follows{Types: []string{"widgets"}, Where: sdkaction.FollowEverywhere}
	})
	view := toolcatalog.AgentView(declared)
	require.NoError(t, admit(view, toolcatalog.PluginKind))
	require.Nil(t, view.OutputSchema)
	require.Nil(t, view.Follows)
	require.Empty(t, view.Preview)
	require.Zero(t, view.MinIntervalMs)
	require.NotNil(t, declared.Follows, "the declaration is not changed")
}
