package mcprelay

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/tools"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
)

// wirePlugins are the plugin ids of the estate the wire golden lists: the four first-party ids, a dotted and a hyphenated one, one that ends in a digit and one of the longest length the rule allows.
// Their tools carry underscores and digits, and the longest tool id; the tools whose ids the tool rule refuses are not offered.
func wirePlugins() map[string]tools.PluginTools {
	longest := strings.Repeat("p", 63)
	longTool := strings.Repeat("t", 64)
	ids := []string{"kubernetes", "aws", "containers", "vault", "acme-widgets.v2", "gadget-9", longest}
	out := make(map[string]tools.PluginTools, len(ids))
	for _, id := range ids {
		out[id] = tools.PluginTools{Meta: config.PluginMeta{ID: id, Name: id}, Tools: []sdkaction.Descriptor{
			pluginDescriptor("list_things", sdkaction.ScopeConnection),
			pluginDescriptor("ping", sdkaction.ScopePlugin),
			pluginDescriptor("sync_all_2", sdkaction.ScopePlugin),
			pluginDescriptor(longTool, sdkaction.ScopePlugin),
			pluginDescriptor("dotted.name", sdkaction.ScopePlugin),
			pluginDescriptor("slashed/name", sdkaction.ScopePlugin),
			pluginDescriptor(longTool+"x", sdkaction.ScopePlugin),
		}}
	}
	return out
}

// The names an MCP client reads for the tools, the prompts and the resources of one estate, through a running relay. The golden was taken on the code before plugin ids were held to ident.CheckPluginID
// and names were written by ident.MCPName; it is the same after, for every id that follows the rule.
func TestNamesOnTheWireOfTheFixtureEstateAreStable(t *testing.T) {
	plugins := wirePlugins()
	connections := map[string][]sdktypes.Connection{}
	for id := range plugins {
		connections[id] = []sdktypes.Connection{{ID: "prod", Name: "Production"}}
	}
	f := newProvidersFixture(t, func(o *Options) {
		o.Tools = &fakeTools{plugins: plugins}
		o.Connections = &fakeConnections{connections: connections}
	})
	require.NoError(t, f.service.ApplyPreset(f.settingsCtx, Scope{}, PresetAll))
	var resources []ResourceSpec
	prompts := []PromptSpec{hostPromptSpec("triage"), hostPromptSpec("summarize_all")}
	for id := range plugins {
		resources = append(resources,
			ResourceSpec{Area: AreaPlugins, Plugin: id, URI: "omniview://plugins/" + id + "/readme", Name: "readme"},
			ResourceSpec{Area: AreaSkills, Plugin: id, URITemplate: "omniview://skills/" + id + "/{name}", Name: "skill"})
		prompts = append(prompts, PromptSpec{Plugin: id, Name: "explain_it"}, PromptSpec{Plugin: id, Name: "a1"})
	}
	resources = append(resources, hostResourceSpec(AreaContext, "omniview://context/current", "current"))
	f.resources.set(resources...)
	f.prompts.set(prompts...)
	f.refreshed()
	session := f.connect(t, nil)

	longest := strings.Repeat("p", 63)
	longTool := strings.Repeat("t", 64)
	var wantTools []string
	for _, id := range []string{"acme-widgets.v2", "aws", "containers", "gadget-9", "kubernetes", longest, "vault"} {
		for _, tool := range []string{"list_connections", "list_things", longTool, "ping", "resource_action", "resource_discover", "resource_read", "resource_telemetry", "resource_write", "sync_all_2"} {
			wantTools = append(wantTools, id+"_"+tool)
		}
	}
	gotTools := toolNames(t, session)
	require.ElementsMatch(t, wantTools, gotTools)
	for _, name := range gotTools {
		require.LessOrEqual(t, len(name), 128, name)
	}

	listedPrompts, err := session.ListPrompts(t.Context(), nil)
	require.NoError(t, err)
	var wantPrompts []string
	for id := range plugins {
		wantPrompts = append(wantPrompts, id+"_explain_it", id+"_a1")
	}
	wantPrompts = append(wantPrompts, "omniview_triage", "omniview_summarize_all")
	require.ElementsMatch(t, wantPrompts, promptNames(listedPrompts.Prompts))

	listedResources, err := session.ListResources(t.Context(), nil)
	require.NoError(t, err)
	var wantResources []string
	for id := range plugins {
		wantResources = append(wantResources, "omniview://plugins/"+id+"/readme")
	}
	wantResources = append(wantResources, "omniview://context/current")
	require.ElementsMatch(t, wantResources, uris(listedResources.Resources))
	listedTemplates, err := session.ListResourceTemplates(t.Context(), nil)
	require.NoError(t, err)
	var wantTemplates []string
	for id := range plugins {
		wantTemplates = append(wantTemplates, "omniview://skills/"+id+"/{name}")
	}
	var gotTemplates []string
	for _, template := range listedTemplates.ResourceTemplates {
		gotTemplates = append(gotTemplates, template.URITemplate)
	}
	require.ElementsMatch(t, wantTemplates, gotTemplates)
}
