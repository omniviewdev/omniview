package mcprelay

import (
	"fmt"
	"maps"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/toolcatalog"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
)

// The statuses the relay gives a name that more than one declaration writes. The golden was taken on the three-pass code and holds for the one pass.

// pluginDescriptor is a read action that its plugin opted in to agents with.
func pluginDescriptor(id string, scope sdkaction.Scope) sdkaction.Descriptor {
	return sdkaction.Descriptor{ID: id, Description: "does " + id, Scope: scope, Effect: sdkaction.EffectRead, ParamsSchema: closedFixtureSchema(nil),
		Presentation: &sdkaction.Presentation{Agent: new(true)}}
}

// actionCatalog is the tools of the opted-in actions of the plugins, as discovery builds them: <plugin>_<id>, one list per plugin id.
func actionCatalog(plugins map[string][]sdkaction.Descriptor) []ToolInfo {
	var catalog []ToolInfo
	for _, id := range slices.Sorted(maps.Keys(plugins)) {
		catalog = append(catalog, agentActionTools(id, id, plugins[id])...)
	}
	return catalog
}

func groupToolInfo(plugin, name string) ToolInfo {
	return ToolInfo{PluginID: plugin, PluginName: plugin, Name: name, MCPName: plugin + "_" + name, Group: "read", Status: StatusOK, Scope: ScopeConnection}
}

// goldenPipeline assembles a catalog as the relay does and says what each entry came to, and which host handlers remain.
func goldenPipeline(plugins map[string][]sdkaction.Descriptor, families []toolcatalog.HostTools, groups []ToolInfo) ([]string, []string) {
	hosted, calls := catalogOf(families)
	catalog := actionCatalog(plugins)
	catalog = append(catalog, hosted...)
	catalog = append(catalog, groups...)
	catalog = withListConnections(catalog)
	finalizeCatalog(catalog)
	refuseHostCalls(catalog, calls)
	lines := make([]string, len(catalog))
	for i, info := range catalog {
		kind := "plugin"
		switch {
		case info.Host:
			kind = "host"
		case info.Group != "":
			kind = "group"
		case info.BuiltIn:
			kind = "builtin"
		}
		lines[i] = fmt.Sprintf("%s %s/%s %s", info.MCPName, info.PluginID, kind, info.Status)
	}
	slices.Sort(lines)
	return lines, slices.Sorted(maps.Keys(calls))
}

// brokenHostTool is a host tool whose handler is missing, so it is listed with an invalid schema status and runs nothing.
func brokenHostTool(id string) toolcatalog.HostTool {
	tool := hostToolOf(id, sdkaction.EffectRead)
	tool.Handler = nil
	return tool
}

func TestNameOutcomesOverCollisions(t *testing.T) {
	cases := []struct {
		name     string
		plugins  map[string][]sdkaction.Descriptor
		families []toolcatalog.HostTools
		groups   []ToolInfo
		want     []string
		calls    []string
	}{
		{
			name:     "a plugin cannot take a host tool's name",
			plugins:  map[string][]sdkaction.Descriptor{"omniview": {pluginDescriptor("graph_find", sdkaction.ScopePlugin)}},
			families: []toolcatalog.HostTools{hostFamilyOf("omniview/graph.find.v1")},
			want:     []string{"omniview_graph_find omniview/host ok", "omniview_graph_find omniview/plugin conflict"},
			calls:    []string{"omniview_graph_find"},
		},
		{
			name:    "the host prefix is reserved when no host family is idle",
			plugins: map[string][]sdkaction.Descriptor{"omniview": {pluginDescriptor("graph_find", sdkaction.ScopePlugin)}, "omniview_x": {pluginDescriptor("y", sdkaction.ScopePlugin)}},
			want:    []string{"omniview_graph_find omniview/plugin conflict", "omniview_x_y omniview_x/plugin conflict"},
		},
		{
			name:     "two host entries of one name are both refused",
			families: []toolcatalog.HostTools{hostFamilyOf("omniview/fixture.echo.v1", "omniview/fixture.echo.v2", "omniview/fixture_a.b.v1", "omniview/fixture.a_b.v1", "omniview/fixture.alone.v1")},
			want: []string{
				"omniview_fixture_a_b omniview/host conflict", "omniview_fixture_a_b omniview/host conflict",
				"omniview_fixture_alone omniview/host ok",
				"omniview_fixture_echo omniview/host conflict", "omniview_fixture_echo omniview/host conflict",
			},
			calls: []string{"omniview_fixture_alone"},
		},
		{
			name:    "a group tool beats a plugin tool",
			plugins: map[string][]sdkaction.Descriptor{"acme": {pluginDescriptor("resource_read", sdkaction.ScopePlugin)}},
			groups:  []ToolInfo{groupToolInfo("acme", "resource_read")},
			want: []string{
				"acme_list_connections acme/builtin ok", "acme_resource_read acme/group ok", "acme_resource_read acme/plugin conflict",
			},
		},
		{
			name: "a built-in beats a plugin tool",
			plugins: map[string][]sdkaction.Descriptor{
				"a":   {pluginDescriptor("b_list_connections", sdkaction.ScopePlugin)},
				"a_b": {pluginDescriptor("read", sdkaction.ScopeConnection)},
			},
			want: []string{"a_b_list_connections a/plugin conflict", "a_b_list_connections a_b/builtin ok", "a_b_read a_b/plugin ok"},
		},
		{
			name: "two plugin tools of one name are both refused",
			plugins: map[string][]sdkaction.Descriptor{
				"a":   {pluginDescriptor("b_c", sdkaction.ScopePlugin)},
				"a_b": {pluginDescriptor("c", sdkaction.ScopePlugin)},
			},
			want: []string{"a_b_c a/plugin conflict", "a_b_c a_b/plugin conflict"},
		},
		{
			name:     "a host tool beats a group tool and a built-in",
			plugins:  map[string][]sdkaction.Descriptor{"omniview": {pluginDescriptor("fixture_echo", sdkaction.ScopeConnection)}},
			families: []toolcatalog.HostTools{hostFamilyOf("omniview/fixture.echo.v1")},
			groups:   []ToolInfo{groupToolInfo("omniview", "fixture_echo")},
			want: []string{
				"omniview_fixture_echo omniview/group conflict", "omniview_fixture_echo omniview/host ok", "omniview_fixture_echo omniview/plugin conflict",
				"omniview_list_connections omniview/builtin conflict",
			},
			calls: []string{"omniview_fixture_echo"},
		},
		{
			name:     "a valid host id beside a same-name id with a broken schema stays listed and callable",
			families: []toolcatalog.HostTools{idFamily{declared: []toolcatalog.HostTool{hostToolOf("omniview/fixture.echo.v1", sdkaction.EffectRead), brokenHostTool("omniview/fixture.echo.v2")}}},
			want:     []string{"omniview_fixture_echo omniview/host invalid-schema", "omniview_fixture_echo omniview/host ok"},
			calls:    []string{"omniview_fixture_echo"},
		},
		{
			name:     "a valid host id beside an invalid-name entry of the same name stays callable",
			families: []toolcatalog.HostTools{hostFamilyOf("omniview/fixture.echo.v1")},
			groups:   []ToolInfo{{PluginID: "omniview", Name: "echo", MCPName: "omniview_fixture_echo", Host: true, Status: StatusInvalidName}},
			want:     []string{"omniview_fixture_echo omniview/host invalid-name", "omniview_fixture_echo omniview/host ok"},
			calls:    []string{"omniview_fixture_echo"},
		},
		{
			name:     "names that differ in case are different names",
			families: []toolcatalog.HostTools{hostFamilyOf("omniview/fixture.echo.v1", "omniview/Fixture.echo.v1")},
			want:     []string{"omniview_omniview/Fixture.echo.v1 omniview/host invalid-name", "omniview_fixture_echo omniview/host ok"},
			calls:    []string{"omniview_fixture_echo"},
		},
		{
			name:     "a conflicted group carried from an earlier pass leaves the host tool callable",
			families: []toolcatalog.HostTools{hostFamilyOf("omniview/fixture.echo.v1")},
			groups:   []ToolInfo{{PluginID: "omniview", Name: "fixture_echo", MCPName: "omniview_fixture_echo", Group: "read", Status: StatusConflict}},
			want:     []string{"omniview_fixture_echo omniview/group conflict", "omniview_fixture_echo omniview/host ok", "omniview_list_connections omniview/builtin conflict"},
			calls:    []string{"omniview_fixture_echo"},
		},
		{
			name:   "two groups of one name keep it",
			groups: []ToolInfo{groupToolInfo("acme", "resource_read"), groupToolInfo("acme", "resource_read")},
			want:   []string{"acme_list_connections acme/builtin ok", "acme_resource_read acme/group ok", "acme_resource_read acme/group ok"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, calls := goldenPipeline(tc.plugins, tc.families, tc.groups)
			want := slices.Clone(tc.want)
			slices.Sort(want)
			require.Equal(t, want, got)
			require.Equal(t, tc.calls, calls)
		})
	}
}

// A host tool the pass refuses cannot be called by its name: its handler is gone with its status.
func TestARefusedHostToolCannotBeCalledByName(t *testing.T) {
	family := hostFamilyOf("omniview/fixture.echo.v1", "omniview/fixture.echo.v2", "omniview/fixture.alone.v1")
	hosted, calls := catalogOf([]toolcatalog.HostTools{family})
	finalizeCatalog(hosted)
	refuseHostCalls(hosted, calls)
	relay := &Relay{hostCalls: calls, builder: indexOf(t, family)}
	stampOfferings(hosted, relay.builder.Snapshot())
	for _, info := range hosted {
		_, err := relay.callHost(t.Context(), info, []byte(`{}`))
		if info.Status == StatusOK {
			require.NoError(t, err, info.Name)
			continue
		}
		require.Equal(t, StatusConflict, info.Status)
		require.EqualError(t, err, "host tool is no longer offered", info.Name)
	}
}
