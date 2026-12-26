package mcprelay

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/toolcatalog"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	"github.com/omniviewdev/plugin-sdk/pkg/ident"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
)

// typedHub is the harness's hub with one resource type on kubernetes, which has an operation of every group and an action.
type typedHub struct{ *hubFake }

func (typedHub) Features(context.Context, string) (resourcev2.FeatureSet, error) {
	return resourcev2.FeatureSet{Traits: []resourcev2.Feature{resourcev2.FeatureHealth, resourcev2.FeaturePreparedActions}}, nil
}

func (typedHub) Catalog(_ context.Context, plugin string, _ resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
	var out resourcev2.Catalog
	out.Provider, out.Revision, out.Coverage.Kind = "fixture", "1", "complete"
	if plugin != "kubernetes" {
		return out, nil
	}
	var typ resourcev2.ResourceType
	typ.Type, typ.DisplayName = "widgets", "Widgets"
	for _, operation := range []resourcev2.Operation{
		resourcev2.OperationGet, resourcev2.OperationEnumerate, resourcev2.OperationCreate, resourcev2.OperationDelete,
		resourcev2.OperationAction,
	} {
		typ.Capabilities = append(typ.Capabilities, resourcev2.Capability{Operation: operation})
	}
	out.Types = []resourcev2.ResourceType{typ}
	return out, nil
}

func (typedHub) IndexActions(context.Context, string, resourcev2.AccessRoute, string, resourcev2.Catalog) ([]sdkaction.Descriptor, actions.Stamp, error) {
	var under actions.Stamp
	return []sdkaction.Descriptor{optedIn(actionDescriptor("check", sdkaction.ScopeInstance, sdkaction.EffectRead, nil, ""))}, under, nil
}

func (typedHub) ConfirmIndex(context.Context, string, resourcev2.AccessRoute, resourcev2.Catalog, actions.Stamp) error {
	return nil
}

// switchHarness is a relay with a tool of every lane: the resource types of kubernetes, its connection actions, the plugin
// action of alpha, two host tools, and flux, which borrows the connections of kubernetes.
func switchHarness(t *testing.T) *harness {
	t.Helper()
	h := newHarnessWith(t, func(o *Options) {
		hub, ok := o.Connections.(*hubFake)
		require.True(t, ok)
		hub.declared["flux"] = []sdkaction.Descriptor{pluginAction("status", sdkaction.ScopeConnection, "kubernetes")}
		hub.plugins = []string{"alpha", "flux", "kubernetes"}
		hub.connections["flux"] = []sdktypes.Connection{{ID: "own", Name: "Flux own"}}
		o.Connections = typedHub{hubFake: hub}
		o.BorrowedConnections = func(context.Context, string, string, bool) ([]sdktypes.Connection, error) {
			return []sdktypes.Connection{{ID: "prod", Name: "Production"}, {ID: "test", Name: "Test cluster"}}, nil
		}
		o.HostTools = []toolcatalog.HostTools{hostFamilyOf("omniview/dev.status.v1", "omniview/graph.status.v1")}
	})
	t.Cleanup(h.relay.Catalog().HoldResources())
	h.relay.Catalog().Wait()
	h.relay.mu.Lock()
	h.relay.listing.AddTool(searchCatalogTool(), h.relay.searchCatalog)
	h.relay.mu.Unlock()
	serveConnections(h.relay)
	return h
}

// everyRow is every row that search gives, and every reply that it and the overview are written as.
func everyRow(t *testing.T, session *mcp.ClientSession) (map[string]toolcatalog.Row, string) {
	t.Helper()
	_, overview, _ := search(t, session, nil)
	var said strings.Builder
	said.WriteString(overview)
	rows := map[string]toolcatalog.Row{}
	for _, plugin := range []string{"alpha", "flux", "kubernetes", ident.HostPlugin} {
		args := map[string]any{"plugin": plugin, "limit": 20}
		for {
			found, data, _ := search(t, session, args)
			said.WriteString(data)
			for _, row := range found.Rows {
				rows[row.ID] = row
			}
			if found.Cursor == "" {
				break
			}
			args["cursor"] = found.Cursor
		}
	}
	return rows, said.String()
}

const (
	switchGet       = "kubernetes/op/widgets/get"
	switchEnumerate = "kubernetes/op/widgets/enumerate"
	switchCreate    = "kubernetes/op/widgets/create"
	switchDelete    = "kubernetes/op/widgets/delete"
	switchEvents    = "kubernetes/op/widgets/events"
	switchHealth    = "kubernetes/op/widgets/health"
	switchCheck     = "kubernetes/action/widgets/check"
	switchRemove    = "kubernetes/connection-action/delete_resource"
	switchList      = "kubernetes/connection-action/list_namespaces"
	switchPing      = "alpha/plugin-action/ping"
	switchStatus    = "flux/connection-action/status"
	switchDev       = "omniview/dev.status.v1"
	switchGraph     = "omniview/graph.status.v1"
)

// switchRow is one switch of today, and what it takes from the catalog.
type switchRow struct {
	edit func(*Config)
	// gone are the entries that are in no reply.
	gone []string
	// unnamed are the connections that no row of the plugin named names.
	unnamed map[string][]string
}

func everyEntry() []string {
	return []string{
		switchGet, switchEnumerate, switchCreate, switchDelete, switchEvents, switchHealth, switchCheck, switchRemove, switchList,
		switchPing, switchStatus, switchDev, switchGraph,
	}
}

func switchesOfToday(t *testing.T) map[string]switchRow {
	t.Helper()
	resources := []string{switchGet, switchEnumerate, switchCreate, switchDelete, switchEvents, switchHealth, switchCheck}
	kubernetes := append(append([]string{}, resources...), switchRemove, switchList)
	off := func(names ...string) func(*Config) {
		return func(c *Config) {
			for _, name := range names {
				c.Global.ToolOverrides[name] = ToolOverride{Enabled: new(false)}
			}
		}
	}
	on := func(connection string, policy Policy) func(*Config) {
		return func(c *Config) {
			c.Connections["kubernetes"] = map[string]ConnectionPolicy{connection: {Access: actions.AccessInherit, Policy: policy}}
		}
	}
	access := func(scope Scope, access string) func(*Config) {
		return func(c *Config) { require.NoError(t, c.SetConnectionAccess(scope, access)) }
	}
	choose := func(scope Scope, reach Reach) func(*Config) {
		return func(c *Config) { require.NoError(t, c.setReach(scope, reach)) }
	}
	group := func(name string) string { return ident.MCPName("kubernetes", "resource_"+name) }
	test := Scope{PluginID: "kubernetes", ConnectionID: "test"}
	lent := Scope{PluginID: "flux", OwnerID: "kubernetes", ConnectionID: "test"}

	return map[string]switchRow{
		"nothing off": {edit: func(*Config) {}},
		// The owner's switch does not end a loan today: the borrower's tool and its list_connections keep it.
		"the plugin switch":     {edit: func(c *Config) { c.PluginEnabled["kubernetes"] = false }, gone: kubernetes},
		"the borrower's switch": {edit: func(c *Config) { c.PluginEnabled["flux"] = false }, gone: []string{switchStatus}},
		"preset none":           {edit: func(c *Config) { c.Global.Preset = actions.PresetNone }, gone: everyEntry()},
		"preset read-only":      {edit: func(c *Config) { c.Global.Preset = actions.PresetReadOnly }, gone: []string{switchCreate, switchDelete, switchCheck, switchRemove, switchList, switchPing, switchStatus}},
		"a user preset": {edit: func(c *Config) {
			c.UserPresets["few"] = UserPreset{Tools: []string{group("read"), group("discover")}}
			c.Global.Preset = "few"
		}, gone: []string{switchCreate, switchDelete, switchEvents, switchHealth, switchCheck, switchRemove, switchList, switchPing, switchStatus, switchDev, switchGraph}, unnamed: map[string][]string{"kubernetes": {"prod", "test"}}},
		"graph reads off":       {edit: func(c *Config) { c.GraphReads = false }, gone: []string{switchGraph}},
		"the read tool":         {edit: off(group("read")), gone: []string{switchGet, switchEnumerate}},
		"the write tool":        {edit: off(group("write")), gone: []string{switchCreate, switchDelete}},
		"the action tool":       {edit: off(group("action")), gone: []string{switchCheck}},
		"the telemetry tool":    {edit: off(group("telemetry")), gone: []string{switchEvents, switchHealth}},
		"the discover tool":     {edit: off(group("discover")), gone: resources},
		"list_connections":      {edit: off("kubernetes_list_connections"), unnamed: map[string][]string{"kubernetes": {"prod", "test"}}},
		"a borrower's list":     {edit: off("flux_list_connections"), unnamed: map[string][]string{"flux": {"prod", "test"}}},
		"a connection action":   {edit: off("kubernetes_delete_resource"), gone: []string{switchRemove}},
		"a plugin action":       {edit: off("alpha_ping"), gone: []string{switchPing}},
		"a borrowing action":    {edit: off("flux_status"), gone: []string{switchStatus}},
		"a host tool":           {edit: off("omniview_dev_status"), gone: []string{switchDev}},
		"a blocked connection":  {edit: access(test, actions.AccessBlocked), unnamed: map[string][]string{"kubernetes": {"test"}, "flux": {"test"}}},
		"a connection not lent": {edit: access(lent, actions.AccessBlocked), unnamed: map[string][]string{"flux": {"test"}}},
		"blocked by default":    {edit: func(c *Config) { c.BlockConnectionsByDefault = true }, gone: append(kubernetes, switchStatus, switchPing)},
		"preset none on one":    {edit: on("test", Policy{Preset: actions.PresetNone}), unnamed: map[string][]string{"kubernetes": {"test"}}},
		"discover off on one":   {edit: on("test", Policy{ToolOverrides: map[string]ToolOverride{group("discover"): {Enabled: new(false)}}})},
		"read-only on one":      {edit: on("test", Policy{Preset: actions.PresetReadOnly})},
		// The one choice of a person, for a connection and for the tools of a plugin that run on none.
		"never on one":           {edit: choose(test, ReachNever), unnamed: map[string][]string{"kubernetes": {"test"}, "flux": {"test"}}},
		"read on one":            {edit: choose(test, ReachRead)},
		"read by default":        {edit: choose(Scope{}, ReachRead), gone: []string{switchCreate, switchDelete, switchCheck, switchRemove, switchList, switchPing, switchStatus}},
		"plugin tools at never":  {edit: choose(Scope{PluginID: "alpha"}, ReachNever), gone: []string{switchPing}},
		"plugin tools at read":   {edit: choose(Scope{PluginID: "alpha"}, ReachRead), gone: []string{switchPing}},
		"agent content switched": {edit: func(c *Config) { c.AgentContent["kubernetes"] = false }},
	}
}

// proves says that no more of the catalog is left than one leaves.
func (one switchRow) proves(t *testing.T, rows map[string]toolcatalog.Row, said string) {
	t.Helper()
	for _, id := range everyEntry() {
		_, shown := rows[id]
		assert.Equal(t, !slices.Contains(one.gone, id), shown, id)
	}
	for _, id := range one.gone {
		assert.NotContains(t, said, `"`+id+`"`)
	}
	for id, row := range rows {
		for _, connection := range one.unnamed[row.Plugin] {
			assert.NotContains(t, row.Connections, connection, id)
		}
	}
}

// saysNoMoreThanTheLists holds the list of connections to the connections that each plugin's list_connections says with a
// tool on them that does more than discover, and to nothing where that tool is not there.
func saysNoMoreThanTheLists(t *testing.T, session *mcp.ClientSession) {
	t.Helper()
	tools := toolNames(t, session)
	answer, _ := connectionsOf(t, session, nil)
	for _, plugin := range []string{"alpha", "flux", "kubernetes"} {
		var want []string
		if slices.Contains(tools, ident.MCPName(plugin, listConnectionsTool)) {
			want = usableOfPlugin(t, session, plugin)
		}
		assert.ElementsMatch(t, want, rowsOfPlugin(answer, plugin), plugin)
	}
}

// Each switch that a person has today takes from the catalog at least what it takes from the agent's own tools: what is
// hidden here is in no row, no overview and no reply, and the rest stays.
func TestTheCatalogShowsNoMoreThanTheSwitchesOfTodayAllow(t *testing.T) {
	for name, one := range switchesOfToday(t) {
		t.Run(name, func(t *testing.T) {
			h := switchHarness(t)
			publishPolicy(h.relay, func(c *Config) {
				c.Global.Preset, c.Global.ToolOverrides, c.GraphReads = actions.PresetAll, map[string]ToolOverride{}, true
				lent := Scope{PluginID: "flux", OwnerID: "kubernetes", ConnectionID: "test"}
				require.NoError(t, c.SetConnectionAccess(Scope{PluginID: "flux", OwnerID: "kubernetes", ConnectionID: "prod"}, actions.AccessAllowed))
				require.NoError(t, c.SetConnectionAccess(lent, actions.AccessAllowed))
				one.edit(c)
			})
			session := h.connect(t, nil)
			rows, said := everyRow(t, session)
			one.proves(t, rows, said)
			saysNoMoreThanTheLists(t, session)
			// A connection on which the entry's tool, or its discover tool, is off is not one of the entry's.
			switch name {
			case "discover off on one":
				assert.Equal(t, []string{"prod"}, rows[switchGet].Connections)
				assert.Equal(t, []string{"prod"}, rows[switchCheck].Connections)
				assert.ElementsMatch(t, []string{"prod", "test"}, rows[switchRemove].Connections)
			case "read-only on one", "read on one":
				assert.Equal(t, []string{"prod"}, rows[switchCreate].Connections)
				assert.ElementsMatch(t, []string{"prod", "test"}, rows[switchGet].Connections)
			}
		})
	}
}
