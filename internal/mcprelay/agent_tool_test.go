package mcprelay

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const hostFixtureID = "omniview/fixture.echo.v1"

func agentToolFixture(id string, change func(*sdkaction.Descriptor)) sdkaction.Descriptor {
	d := sdkaction.Descriptor{ID: id, Scope: sdkaction.ScopePlugin, Effect: sdkaction.EffectRead, ParamsSchema: closedFixtureSchema(nil)}
	if change != nil {
		change(&d)
	}
	return d
}

// A tool an agent is offered is a unary action with a schema for its parameters, of plugin or connection scope, and one document that fits the bound. These are the rules that
// the tools lane of the SDK held every tool to; the relay holds them itself. Each descriptor here is a valid action, so the rule that refuses it is the lane's.
func TestAnAgentToolIsAUnaryActionWithASchemaOfPluginOrConnectionScope(t *testing.T) {
	for name, change := range map[string]func(*sdkaction.Descriptor){
		"streams":                func(d *sdkaction.Descriptor) { d.Streaming = true },
		"opens a window":         func(d *sdkaction.Descriptor) { d.Effect = sdkaction.EffectOpenUI },
		"has a preview":          func(d *sdkaction.Descriptor) { d.Effect, d.Preview = sdkaction.EffectWrite, sdkaction.PreviewDryRun },
		"follows records":        func(d *sdkaction.Descriptor) { d.Scope, d.Follows = sdkaction.ScopeConnection, followsPods() },
		"has no parameter shape": func(d *sdkaction.Descriptor) { d.ParamsSchema = nil },
		"is of instance scope":   func(d *sdkaction.Descriptor) { d.Scope = sdkaction.ScopeInstance },
		"is of type scope":       func(d *sdkaction.Descriptor) { d.Scope = sdkaction.ScopeType },
		"has a document over the bound": func(d *sdkaction.Descriptor) {
			d.Description = strings.Repeat("x", resourcev2.MaxDocumentBytes)
		},
	} {
		for kind, id := range map[toolKind]string{pluginTool: "ping", hostTool: hostFixtureID} {
			d := agentToolFixture(id, change)
			if !strings.Contains(name, "bound") { // a document over the bound is not a valid action either
				require.NoError(t, sdkaction.Validate(d), "a tool that %s is a valid action", name)
			}
			require.Error(t, validAgentTool(d, kind), "a tool that %s is refused", name)
		}
	}
}

func TestAnAgentToolOfPluginOrConnectionScopeIsAdmitted(t *testing.T) {
	require.NoError(t, validAgentTool(agentToolFixture("ping", nil), pluginTool))
	require.NoError(t, validAgentTool(agentToolFixture("scale", func(d *sdkaction.Descriptor) { d.Scope = sdkaction.ScopeConnection }), pluginTool))
	require.NoError(t, validAgentTool(agentToolFixture(hostFixtureID, nil), hostTool), "a host id is admitted under its MCP name")
}

// An id is held to the rule of its own kind and never to the other: a plugin's follows the tool id rule, a host's the host id form, and the one is not the other.
func TestAnAgentToolIDIsHeldToTheRuleOfItsOwnKind(t *testing.T) {
	for _, id := range []string{"", "Find", "find-it", "find.it", "find it", strings.Repeat("a", 65), hostFixtureID} {
		require.Error(t, validAgentTool(agentToolFixture(id, nil), pluginTool), "%q is not a plugin's tool id", id)
	}
	require.NoError(t, validAgentTool(agentToolFixture(strings.Repeat("a", 64), nil), pluginTool))
	for _, id := range []string{"echo", "omniview_fixture_echo", "omniview/echo.v1", "omniview/fixture.echo", "omniview/Fixture.echo.v1"} {
		require.Error(t, validAgentTool(agentToolFixture(id, nil), hostTool), "%q is not a host id", id)
	}
}

// The rules of an author are not the rules of an installed plugin. A tool whose words are long is admitted: the relay does not hold a plugin's text to the limits that the SDK
// keeps on what an author declares (a label, a description, the first sentence of it), so a plugin that is already installed is never refused for them.
func TestAnAgentToolWithLongWordsIsAdmitted(t *testing.T) {
	long := agentToolFixture("ping", func(d *sdkaction.Descriptor) {
		d.Label = strings.Repeat("l", 500)
		d.Description = strings.Repeat("d", 5000) + ". Second sentence."
	})
	require.NoError(t, validAgentTool(long, pluginTool))
	require.Equal(t, StatusOK, toolInfo("plugin", "Plugin", long, pluginTool).Status)
}

func followsPods() *sdkaction.Follows {
	return &sdkaction.Follows{Self: false, Types: []string{"pods"}, Where: sdkaction.FollowEverywhere, Dimension: ""}
}
