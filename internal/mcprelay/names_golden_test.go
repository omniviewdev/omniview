package mcprelay

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/tools"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	"github.com/omniviewdev/plugin-sdk/pkg/ident"
)

// The names an agent sees for one estate: plugins with connection-scoped and plugin-scoped tools, ids with a hyphen and a dot, the host's families and the grouped resource tools.
// The golden was taken before plugin ids were held to ident.CheckPluginID, and it holds after: no valid plugin's tool or prompt changes its name.
func TestToolNamesOfTheFixtureEstateAreStable(t *testing.T) {
	plugins := map[string]tools.PluginTools{
		"kubernetes": pluginToolsOf("kubernetes",
			pluginDescriptor("list_namespaces", sdkaction.ScopeConnection), pluginDescriptor("delete_resource", sdkaction.ScopeConnection)),
		"alpha":            pluginToolsOf("alpha", pluginDescriptor("ping", sdkaction.ScopePlugin)),
		"acme-widgets.v2":  pluginToolsOf("acme-widgets.v2", pluginDescriptor("sync_all", sdkaction.ScopePlugin), pluginDescriptor("scale", sdkaction.ScopeConnection)),
		"plugin0":          pluginToolsOf("plugin0", pluginDescriptor("run2", sdkaction.ScopePlugin)),
		"a":                pluginToolsOf("a", pluginDescriptor("b_c", sdkaction.ScopePlugin)),
		"gadgets":          pluginToolsOf("gadgets", pluginDescriptor("Upper", sdkaction.ScopePlugin)),
		"widgets-and-more": pluginToolsOf("widgets-and-more", pluginDescriptor("tool", sdkaction.ScopePlugin)),
	}
	families := []actions.HostFamily{hostFamilyOf("omniview/graph.find.v1", "omniview/dev.plugins.v1", "omniview/graph.action_runs.v1")}
	var groups []ToolInfo
	groups = append(groups, resourceGroupTools("kubernetes", "Kubernetes")...)
	groups = append(groups, resourceGroupTools("acme-widgets.v2", "Acme widgets")...)

	got, calls := goldenPipeline(plugins, families, groups)
	require.Equal(t, []string{
		"a_b_c a/plugin ok",
		"acme-widgets.v2_list_connections acme-widgets.v2/builtin ok",
		"acme-widgets.v2_resource_action acme-widgets.v2/group ok",
		"acme-widgets.v2_resource_discover acme-widgets.v2/group ok",
		"acme-widgets.v2_resource_read acme-widgets.v2/group ok",
		"acme-widgets.v2_resource_telemetry acme-widgets.v2/group ok",
		"acme-widgets.v2_resource_write acme-widgets.v2/group ok",
		"acme-widgets.v2_scale acme-widgets.v2/plugin ok",
		"acme-widgets.v2_sync_all acme-widgets.v2/plugin ok",
		"alpha_ping alpha/plugin ok",
		"gadgets_Upper gadgets/plugin invalid-name",
		"kubernetes_delete_resource kubernetes/plugin ok",
		"kubernetes_list_connections kubernetes/builtin ok",
		"kubernetes_list_namespaces kubernetes/plugin ok",
		"kubernetes_resource_action kubernetes/group ok",
		"kubernetes_resource_discover kubernetes/group ok",
		"kubernetes_resource_read kubernetes/group ok",
		"kubernetes_resource_telemetry kubernetes/group ok",
		"kubernetes_resource_write kubernetes/group ok",
		"omniview_dev_plugins omniview/host ok",
		"omniview_graph_action_runs omniview/host ok",
		"omniview_graph_find omniview/host ok",
		"plugin0_run2 plugin0/plugin ok",
		"widgets-and-more_tool widgets-and-more/plugin ok",
	}, got)
	require.Equal(t, []string{"omniview_dev_plugins", "omniview_graph_action_runs", "omniview_graph_find"}, calls)
}

// hostResourceSpec is a resource of the host's own.
func hostResourceSpec(area Area, uri, name string) ResourceSpec {
	return ResourceSpec{Area: area, Plugin: ident.HostPlugin, URI: uri, Name: name}
}

// hostPromptSpec is a prompt of the host's own, called omniview_<name> by a client.
func hostPromptSpec(name string) PromptSpec {
	return PromptSpec{Plugin: ident.HostPlugin, Name: name}
}

// The names a client sees for prompts, whoever serves them.
func TestPromptNamesOfTheFixtureEstateAreStable(t *testing.T) {
	f := newProvidersFixture(t)
	f.prompts.set(
		hostPromptSpec("triage"),
		PromptSpec{Plugin: "kubernetes", Name: "explain"},
		PromptSpec{Plugin: "acme-widgets.v2", Name: "sync_plan"},
		PromptSpec{Plugin: "a", Name: "b_x"},
	)
	f.refreshed()
	session := f.connect(t, nil)
	listed, err := session.ListPrompts(t.Context(), nil)
	require.NoError(t, err)
	require.Equal(t, []string{"a_b_x", "acme-widgets.v2_sync_plan", "kubernetes_explain", "omniview_triage"}, promptNames(listed.Prompts))
}
