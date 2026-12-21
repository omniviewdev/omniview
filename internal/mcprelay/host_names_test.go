package mcprelay

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/tools"
	logging "github.com/omniviewdev/plugin-sdk/log"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	"github.com/omniviewdev/plugin-sdk/pkg/ident"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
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
	catalog, calls := hostCatalog([]actions.HostFamily{hostFamilyOf(slices.Sorted(maps.Keys(names))...)})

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
		"echo", "dev_plugins", "omniview_dev_plugins", "host/delete",
		"omniview/dev_plugins", "omniview/dev.plugins", "omniview/dev.plugins.v0", "omniview/dev.plugins.v01", "omniview/dev.plugins.v1.extra",
		"omniview/Dev.plugins.v1", "omniview/dev.actionRuns.v1", "acme/dev.plugins.v1",
		"omniview/" + strings.Repeat("a", 60) + ".b.v1", // The name in MCP would pass 64 bytes.
	}
	catalog, calls := hostCatalog([]actions.HostFamily{hostFamilyOf(refused...)})

	require.Len(t, catalog, len(refused))
	for _, info := range catalog {
		require.Equal(t, StatusInvalidName, info.Status, info.Name)
	}
	require.Empty(t, calls, "a refused id runs nothing")
}

func TestToolAdmissionRejectsTheWholeInvalidPluginCatalog(t *testing.T) {
	for _, id := range []string{"omniview/dev.plugins.v1", actions.DeleteActionID, "omniview/dev.plugins.v0", "omniview/anything", "Find", "find-it", "graph.find"} {
		t.Run(id, func(t *testing.T) {
			ctrl := tools.NewController(logging.NewNop(), nil)
			good := hostToolOf("find", sdkaction.EffectRead).Descriptor
			_, err := startNativeTools(t, ctrl, "acme", good)
			require.NoError(t, err)
			require.Contains(t, ctrl.ListAll(), "acme")

			bad := good
			bad.ID = id
			_, err = startNativeTools(t, ctrl, "acme", good, bad)
			require.Error(t, err)
			require.Empty(t, ctrl.ListAll(), "neither the old nor the partially valid catalog survives")
		})
	}
}

// Exercise the relay's own name check with descriptors that would not get past controller admission.
func TestAPluginDescriptorWithAHostIDIsNotOffered(t *testing.T) {
	ids := []string{"find", "omniview/graph.find.v1", "omniview/dev.plugins.v1", "omniview/dev.plugins.v0", "omniview/anything", "host/delete", "Find", "find-it", "graph.find"}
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
		"omniview/dev.plugins.v0": StatusInvalidName,
		"omniview/anything":       StatusInvalidName,
		"host/delete":             StatusInvalidName,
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

func TestHostToolDocumentLimitUsesTheDeclaredID(t *testing.T) {
	tool := hostToolOf("omniview/x.y.v1", sdkaction.EffectRead)
	size, err := sdkaction.DescriptorJSONSize(tool.Descriptor)
	require.NoError(t, err)
	// Dropping ".v1" for MCP would make this oversized descriptor fit exactly.
	tool.Description = strings.Repeat("x", resourcev2.MaxDocumentBytes-size+len(".v1"))
	short := tool.Descriptor
	short.ID = "omniview_x_y"
	require.NoError(t, sdktools.ValidateDescriptor(short))

	catalog, calls := hostCatalog([]actions.HostFamily{idFamily{declared: []actions.MCPHostTool{tool}}})
	require.Len(t, catalog, 1)
	require.Equal(t, StatusInvalidSchema, catalog[0].Status)
	require.Empty(t, calls)
}

// A name does not say which id it came from. A family that writes one name twice is not offered either tool, so that a call by name never reaches the handler of the other.
func TestTwoHostIDsThatWriteOneNameAreNeitherOffered(t *testing.T) {
	catalog, calls := hostCatalog([]actions.HostFamily{hostFamilyOf(
		"omniview/fixture.echo.v1", "omniview/fixture.echo.v2", // Two majors of one id.
		"omniview/fixture_a.b.v1", "omniview/fixture.a_b.v1", // An underscore in two places.
		"omniview/fixture.alone.v1",
	)})
	finalizeCatalog(catalog)
	refuseHostCalls(catalog, calls)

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
	hosted, _ := hostCatalog([]actions.HostFamily{hostFamilyOf("omniview/dev.plugins.v1")})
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

// The host catalog and the relay read one family. A tool that has no handler, and the delete a family may not declare, are not in the catalog's list; the relay still lists the tool with its
// status and refuses the delete's name, and both offer the good tool.
func TestTheHostCatalogAndTheRelayReadAFamilyAlike(t *testing.T) {
	family := idFamily{declared: []actions.MCPHostTool{
		hostToolOf(actions.DeleteActionID, sdkaction.EffectDestructive), hostToolOf("omniview/fixture.echo.v1", sdkaction.EffectRead), brokenHostTool("omniview/fixture.bad.v1"),
	}}

	catalog := actions.NewHostCatalog(family)
	t.Cleanup(catalog.Close)
	entries, _ := catalog.List()
	listed := make([]string, len(entries))
	for i := range entries {
		listed[i] = entries[i].Descriptor.ID
	}
	require.Equal(t, []string{"omniview/fixture.echo.v1"}, listed)

	relayCatalog, calls := hostCatalog([]actions.HostFamily{family})
	status := map[string]string{}
	for _, info := range relayCatalog {
		status[info.Name] = info.Status
	}
	require.Equal(t, map[string]string{
		actions.DeleteActionID: StatusInvalidName, "omniview/fixture.echo.v1": StatusOK, "omniview/fixture.bad.v1": StatusInvalidSchema,
	}, status)
	require.Equal(t, []string{"omniview_fixture_echo"}, slices.Sorted(maps.Keys(calls)))
}

// Start below the installer guard to exercise the relay with a real controller and a previously installed plugin.
func nativeNameHarness(t *testing.T, family actions.HostFamily, plugin string, connections []sdktypes.Connection, descriptor sdkaction.Descriptor) (*harness, *nativeChangeProvider) {
	t.Helper()
	authority := NewAuthority()
	ctrl := tools.NewController(logging.NewNop(), invocation.NewBoundary(authority))
	provider, err := startNativeTools(t, ctrl, plugin, descriptor)
	require.NoError(t, err)
	h := newHarnessWith(t, func(o *Options) {
		o.Tools, o.Authority = ctrl, authority
		o.HostTools = []actions.HostFamily{family}
		o.Connections = &fakeConnections{connections: map[string][]sdktypes.Connection{plugin: connections}}
	})
	t.Cleanup(func() { require.NoError(t, h.relay.ServiceShutdown()) })
	h.relay.resync()
	return h, provider
}

func TestHostToolNamespaceSurvivesWithdrawal(t *testing.T) {
	for _, tc := range []struct{ plugin, local string }{
		{ident.HostPlugin, "fixture_wipe"},
		{"omniview_fixture", "wipe"},
	} {
		t.Run(tc.plugin, func(t *testing.T) {
			family := &fakeFamily{offered: true}
			h, provider := nativeNameHarness(t, family, tc.plugin, nil, hostToolOf(tc.local, sdkaction.EffectWrite).Descriptor)
			session := h.connect(t, nil)
			override := ToolOverride{Enabled: new(true), Confirm: new(false)}
			require.NoError(t, h.service.SetToolOverride(h.settingsCtx, Scope{}, fakeWipeName, override))
			require.NoError(t, h.service.SaveUserPreset(h.settingsCtx, "My tools"))
			require.NoError(t, h.service.SetToolOverride(h.settingsCtx, Scope{}, fakeWipeName, override))
			require.Contains(t, toolNames(t, session), fakeWipeName)

			checkRefused := func() {
				t.Helper()
				views, err := h.service.ListTools(Scope{})
				require.NoError(t, err)
				i := slices.IndexFunc(views, func(v ToolView) bool { return v.PluginID == tc.plugin && v.Name == tc.local })
				require.GreaterOrEqual(t, i, 0)
				view := views[i]
				require.Equal(t, StatusConflict, view.Status)
				require.False(t, view.Listed)
				require.False(t, view.Enabled)
				require.Nil(t, view.OverrideEnabled)
				require.Nil(t, view.OverrideConfirm)
			}
			checkRefused()
			family.offer(false)
			checkRefused()
			require.NotContains(t, toolNames(t, session), fakeWipeName)
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: fakeWipeName})
			text, failed := toolText(t, result, err)
			require.True(t, failed)
			require.Equal(t, "tool omniview_fixture_wipe is disabled in Omniview AI Tools settings", text)
			require.Zero(t, provider.calls.Load())

			require.NoError(t, h.service.ApplyPreset(h.settingsCtx, Scope{}, "My tools"))
			checkRefused()
			require.NotContains(t, toolNames(t, session), fakeWipeName)
			family.offer(true)
			require.Contains(t, toolNames(t, session), fakeWipeName, "the saved preset still enables the host tool")
		})
	}
}

func TestHostToolsWinOverGeneratedNames(t *testing.T) {
	const plugin = "omniview_dev"
	family := hostFamilyOf("omniview/dev.list_connections.v1", "omniview/dev.resource_read.v1")
	descriptor := hostToolOf("inspect", sdkaction.EffectRead).Descriptor
	descriptor.Scope = sdkaction.ScopeConnection
	h, provider := nativeNameHarness(t, family, plugin, []sdktypes.Connection{{ID: "cluster"}}, descriptor)
	require.NoError(t, h.service.ApplyPreset(h.settingsCtx, Scope{}, PresetAll))
	session := h.connect(t, nil)
	names := []string{"omniview_dev_list_connections", "omniview_dev_resource_read"}
	require.ElementsMatch(t, names, toolNames(t, session))
	for i, name := range names {
		text, failed := callText(t, session, name, nil)
		require.False(t, failed, text)
		require.Equal(t, family.declared[i].ID, dataIn(t, text))
	}
	require.Zero(t, provider.calls.Load())
	views, err := h.service.ListTools(Scope{})
	require.NoError(t, err)
	var refused []string
	for _, view := range views {
		if view.PluginID == plugin {
			require.Equal(t, StatusConflict, view.Status, view.MCPName)
			require.False(t, view.Listed)
			refused = append(refused, view.MCPName)
		}
	}
	require.Subset(t, refused, names)
}

func TestPluginToolActivityUsesItsFullMCPName(t *testing.T) {
	const name = "acme_omniview_dev_unload"
	h, provider := nativeNameHarness(t, hostFamilyOf("omniview/dev.unload.v1"), "acme", nil, hostToolOf("omniview_dev_unload", sdkaction.EffectWrite).Descriptor)
	require.NoError(t, h.service.SetToolOverride(h.settingsCtx, Scope{}, name, ToolOverride{Enabled: new(true)}))
	text, failed := callTextWithConsent(t, h.presenter, h.connect(t, nil), name, map[string]any{}, true)
	require.False(t, failed, text)
	require.EqualValues(t, 1, provider.calls.Load())
	require.Equal(t, name, requireAgentActivity(t, h, sdkaction.OutcomeSucceeded).Presentation.Title)
}

// The host's delete belongs to the host, and no lane of the relay offers it as a tool. A tool of a plugin and a tool of a family are refused by their name rules, since it passes
// neither: a family is held to the host id rule and, beside it, to never declaring the native delete. A resource action has no name rule of its own: the registry refuses a provider
// that advertises an id of the host's namespace before the relay sees it.
func TestTheHostsDeleteIsOfferedByNoLane(t *testing.T) {
	t.Run("a host family", func(t *testing.T) {
		catalog, calls := hostCatalog([]actions.HostFamily{idFamily{declared: []actions.MCPHostTool{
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

		for _, id := range []string{actions.DeleteActionID, "omniview/dev.plugins.v1"} {
			listed, err = offered(id)
			require.Empty(t, listed, id)
			require.Equal(t, "PROVIDER_ERROR", resourcev2.ErrorCode(err), id)
		}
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
