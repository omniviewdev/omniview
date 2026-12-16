package mcprelay

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/tools"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	"github.com/omniviewdev/plugin-sdk/pkg/ident"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	sdktools "github.com/omniviewdev/plugin-sdk/pkg/v1/tools"
)

// idFamily is a host family that declares the tools it is given.
type idFamily struct{ declared []actions.MCPHostTool }

func (idFamily) ID() string                     { return ident.HostPlugin }
func (idFamily) Name() string                   { return "Omniview" }
func (f idFamily) Tools() []actions.MCPHostTool { return f.declared }
func (idFamily) Subscribe(func()) func()        { return func() {} }

// hostToolOf declares a tool with the given id and effect. It takes no argument and answers with its own id.
func hostToolOf(id string, effect sdkaction.Effect) actions.MCPHostTool {
	return actions.MCPHostTool{
		Descriptor: sdkaction.Descriptor{ID: id, Scope: sdkaction.ScopePlugin, Effect: effect, ParamsSchema: closedFixtureSchema(nil)},
		Handler: func(context.Context, json.RawMessage) (actions.MCPHostResult, error) {
			return actions.MCPHostResult{Result: sdktools.TextResult(id), Outcome: sdkaction.OutcomeSucceeded}, nil
		},
	}
}

// hostFamilyOf is a host family of reads, one for each id.
func hostFamilyOf(ids ...string) idFamily {
	declared := make([]actions.MCPHostTool, len(ids))
	for i, id := range ids {
		declared[i] = hostToolOf(id, sdkaction.EffectRead)
	}
	return idFamily{declared: declared}
}

// An id is the host's form, and the name an MCP client and the policy know a tool by is what the id makes. The dev tools keep the names they had before their ids took
// this form, and the ids of a verb with an underscore in it keep it.
func TestAHostFamilysToolsAreNamedByTheirHostIDs(t *testing.T) {
	names := map[string]string{
		"omniview/dev.plugins.v1":       "omniview_dev_plugins",
		"omniview/dev.load.v1":          "omniview_dev_load",
		"omniview/dev.unload.v1":        "omniview_dev_unload",
		"omniview/dev.reload.v1":        "omniview_dev_reload",
		"omniview/dev.rebuild.v1":       "omniview_dev_rebuild",
		"omniview/dev.logs.v1":          "omniview_dev_logs",
		"omniview/dev.problems.v1":      "omniview_dev_problems",
		"omniview/graph.action_runs.v1": "omniview_graph_action_runs",
		"omniview/fixture.echo.v12":     "omniview_fixture_echo",
	}
	catalog, calls := hostCatalog([]HostTools{hostFamilyOf(slices.Sorted(maps.Keys(names))...)})

	require.Len(t, catalog, len(names))
	for _, info := range catalog {
		want, declared := names[info.Name]
		require.True(t, declared, "a tool of an id that no one declared: %q", info.Name)
		require.Equal(t, want, info.MCPName, info.Name)
		require.Equal(t, StatusOK, info.Status, info.Name)
		require.True(t, info.Host, info.Name)
		require.Equal(t, ident.HostPlugin, info.PluginID, info.Name)
		digest, err := sdkaction.DescriptorDigest(hostToolOf(info.Name, sdkaction.EffectRead).Descriptor)
		require.NoError(t, err)
		require.Equal(t, digest, info.descriptorDigest, "the digest is the one of the descriptor as the family declared it, with its host id")
		require.Equal(t, digest, calls[info.MCPName].digest, info.Name)
	}
	require.Len(t, calls, len(names), "each name runs one handler")
}

// A family's tool is held to the host rule and to no other: a descriptor whose id has another form is listed as refused and runs nothing.
func TestAHostDescriptorWithoutAHostIDIsNotOffered(t *testing.T) {
	refused := []string{
		"echo", "dev_plugins", "omniview_dev_plugins", "@host/delete",
		"omniview/dev_plugins", "omniview/dev.plugins", "omniview/dev.plugins.v0", "omniview/dev.plugins.v01", "omniview/dev.plugins.v1.extra",
		"omniview/Dev.plugins.v1", "omniview/dev.actionRuns.v1", "acme/dev.plugins.v1",
		"omniview/" + strings.Repeat("a", 60) + ".b.v1", // The name in MCP would pass 64 bytes.
	}
	catalog, calls := hostCatalog([]HostTools{hostFamilyOf(refused...)})

	require.Len(t, catalog, len(refused))
	for _, info := range catalog {
		require.Equal(t, StatusInvalidName, info.Status, info.Name)
	}
	require.Empty(t, calls, "a refused id runs nothing")
}

// A plugin's tool is held to the tool id rule and to no other: an id of the host's form, or one that is a name in MCP but not a tool id, is listed as refused.
func TestAPluginDescriptorWithAHostIDIsNotOffered(t *testing.T) {
	ids := []string{"find", "omniview/graph.find.v1", "omniview/dev.plugins.v1", "@host/delete", "Find", "find-it", "graph.find"}
	descriptors := make([]sdkaction.Descriptor, len(ids))
	for i, id := range ids {
		descriptors[i] = hostToolOf(id, sdkaction.EffectRead).Descriptor
	}
	catalog := BuildCatalog(map[string]tools.PluginTools{"acme": {Meta: config.PluginMeta{ID: "acme", Name: "Acme"}, Tools: descriptors}})

	status := map[string]string{}
	for _, info := range catalog {
		status[info.Name] = info.Status
	}
	require.Equal(t, map[string]string{
		"find":                    StatusOK,
		"omniview/graph.find.v1":  StatusInvalidName,
		"omniview/dev.plugins.v1": StatusInvalidName,
		"@host/delete":            StatusInvalidName,
		"Find":                    StatusInvalidName,
		"find-it":                 StatusInvalidName,
		"graph.find":              StatusInvalidName,
	}, status)
}

// The tool lane has more rules than the one for ids. A host descriptor is checked under its MCP name, so the rest of the lane holds for it as it does for a plugin's.
func TestEveryRuleOfTheToolLaneButTheIDHoldsForAHostDescriptor(t *testing.T) {
	declared := hostToolOf("omniview/fixture.echo.v1", sdkaction.EffectRead).Descriptor
	require.Equal(t, StatusOK, toolInfo(ident.HostPlugin, "Omniview", declared, hostTool).Status)

	instance, followed := declared, declared
	instance.Scope = sdkaction.ScopeInstance
	followed.MinIntervalMs = 250
	for name, descriptor := range map[string]sdkaction.Descriptor{"a scope that has no tools": instance, "a follow, which a tool does not have": followed} {
		require.Equal(t, StatusInvalidSchema, toolInfo(ident.HostPlugin, "Omniview", descriptor, hostTool).Status, name)
	}
}

// A name does not say which id it came from. A family that writes one name twice is not offered either tool, so that a call by name never reaches the handler of the other.
func TestTwoHostIDsThatWriteOneNameAreNeitherOffered(t *testing.T) {
	catalog, calls := hostCatalog([]HostTools{hostFamilyOf(
		"omniview/fixture.echo.v1", "omniview/fixture.echo.v2", // Two majors of one id.
		"omniview/fixture_a.b.v1", "omniview/fixture.a_b.v1", // An underscore in two places.
		"omniview/fixture.alone.v1",
	)})

	status := map[string]string{}
	for _, info := range catalog {
		status[info.Name] = info.Status
	}
	require.Equal(t, map[string]string{
		"omniview/fixture.echo.v1":  StatusConflict,
		"omniview/fixture.echo.v2":  StatusConflict,
		"omniview/fixture_a.b.v1":   StatusConflict,
		"omniview/fixture.a_b.v1":   StatusConflict,
		"omniview/fixture.alone.v1": StatusOK,
	}, status)
	require.Equal(t, []string{"omniview_fixture_alone"}, slices.Sorted(maps.Keys(calls)))
}

// A plugin's tool cannot take a name of a host tool, whichever way it writes it: the plugin that bears the family's id, or one whose id and tool id join to the same name.
func TestAPluginToolCannotTakeTheNameOfADevTool(t *testing.T) {
	hosted, _ := hostCatalog([]HostTools{hostFamilyOf("omniview/dev.plugins.v1")})
	catalog := BuildCatalog(map[string]tools.PluginTools{
		ident.HostPlugin: {Meta: config.PluginMeta{ID: ident.HostPlugin}, Tools: []sdkaction.Descriptor{hostToolOf("dev_plugins", sdkaction.EffectRead).Descriptor}},
		"omniview_dev":   {Meta: config.PluginMeta{ID: "omniview_dev"}, Tools: []sdkaction.Descriptor{hostToolOf("plugins", sdkaction.EffectRead).Descriptor}},
	})
	catalog = append(catalog, hosted...)
	finalizeCatalog(catalog)

	require.Len(t, catalog, 3)
	for _, info := range catalog {
		require.Equal(t, "omniview_dev_plugins", info.MCPName)
		if info.Host {
			require.Equal(t, StatusOK, info.Status, "the host's tool keeps its name")
		} else {
			require.Equal(t, StatusConflict, info.Status, "the plugin %q does not get it", info.PluginID)
		}
	}
}

// The host's delete belongs to the host, and no lane of the relay offers it as a tool. A tool of a plugin and a tool of a family are refused by their name rules, since it passes
// neither. A resource action has no name rule of its own: the registry refuses a provider that advertises an id the host reserves, before the relay sees it. Action P9 renames the
// delete and takes the prefix away; this test goes with it.
func TestTheHostsDeleteIsOfferedByNoLane(t *testing.T) {
	t.Run("a host family", func(t *testing.T) {
		catalog, calls := hostCatalog([]HostTools{idFamily{declared: []actions.MCPHostTool{
			hostToolOf(actions.DeleteActionID, sdkaction.EffectDestructive), hostToolOf("omniview/fixture.echo.v1", sdkaction.EffectRead),
		}}})
		status := map[string]string{}
		for _, info := range catalog {
			status[info.Name] = info.Status
		}
		require.Equal(t, map[string]string{actions.DeleteActionID: StatusInvalidName, "omniview/fixture.echo.v1": StatusOK}, status)
		require.Equal(t, []string{"omniview_fixture_echo"}, slices.Sorted(maps.Keys(calls)))
	})

	t.Run("a plugin's tools", func(t *testing.T) {
		catalog := BuildCatalog(map[string]tools.PluginTools{"acme": {Meta: config.PluginMeta{ID: "acme"}, Tools: []sdkaction.Descriptor{
			hostToolOf(actions.DeleteActionID, sdkaction.EffectDestructive).Descriptor, hostToolOf("check", sdkaction.EffectRead).Descriptor,
		}}})
		status := map[string]string{}
		for _, info := range catalog {
			status[info.Name] = info.Status
		}
		require.Equal(t, map[string]string{actions.DeleteActionID: StatusInvalidName, "check": StatusOK}, status)
	})

	t.Run("a provider's resource actions", func(t *testing.T) {
		offered := func(id string) ([]ToolInfo, error) {
			source := newActionBaselineSource(t)
			first := source.catalog.Types[0].Type
			source.catalog.Types = source.catalog.Types[:1]
			source.actions = map[string][]sdkaction.Descriptor{first: {{
				ID: id, Label: "Remove", Scope: sdkaction.ScopeInstance, Effect: sdkaction.EffectWrite, ParamsSchema: closedFixtureSchema(nil),
			}}}
			catalog, err := BuildResourceCatalog(invocation.HostContext(t.Context()), actionBaselineController(t, source), []ResourceRoute{actionBaselineRoute()})
			var listed []ToolInfo
			for _, tool := range catalog {
				if tool.Resource != nil && tool.Resource.Operation == opResourceAction {
					listed = append(listed, tool)
				}
			}
			return listed, err
		}

		// The control: the same descriptor under an id of the provider's own is offered, so that what keeps the delete out is its id.
		listed, err := offered("remove")
		require.NoError(t, err)
		require.Len(t, listed, 1)

		listed, err = offered(actions.DeleteActionID)
		require.Empty(t, listed)
		require.Equal(t, "PROVIDER_ERROR", resourcev2.ErrorCode(err))
	})

	t.Run("an agent's tool list", func(t *testing.T) {
		plugins := map[string]tools.PluginTools{"acme": {Meta: config.PluginMeta{ID: "acme", Name: "Acme"}, Tools: []sdkaction.Descriptor{
			hostToolOf(actions.DeleteActionID, sdkaction.EffectDestructive).Descriptor, hostToolOf("check", sdkaction.EffectRead).Descriptor,
		}}}
		family := idFamily{declared: []actions.MCPHostTool{
			hostToolOf(actions.DeleteActionID, sdkaction.EffectDestructive), hostToolOf("omniview/fixture.echo.v1", sdkaction.EffectRead),
		}}
		h := hostHarness(t, family, plugins)
		require.NoError(t, h.service.ApplyPreset(h.settingsCtx, Scope{}, PresetAll))
		h.relay.resync()

		names := toolNames(t, h.connect(t, nil))
		require.Contains(t, names, "acme_check")
		require.Contains(t, names, "omniview_fixture_echo")
		for _, name := range names {
			require.NotContains(t, strings.ToLower(name), "delete", "an agent is offered the host's delete by no name")
		}
	})
}
