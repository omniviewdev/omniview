package mcprelay

import (
	"context"
	"maps"
	"slices"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	logging "github.com/omniviewdev/plugin-sdk/log"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
)

func kubeProd() Scope { return Scope{PluginID: "kubernetes", ConnectionID: "prod"} }
func kubeTest() Scope { return Scope{PluginID: "kubernetes", ConnectionID: "test"} }
func alphaOwn() Scope { return Scope{PluginID: "alpha"} }

// installable is the default harness with plugins that can be taken away and put back: kubernetes with a connection action
// that changes, and alpha with a tool that runs on no connection and changes.
type installable struct {
	*harness

	mu      sync.Mutex
	removed map[string]bool
	kept    map[string][]sdktypes.Connection
	tools   map[string][]sdkaction.Descriptor
}

func newInstallable(t *testing.T) *installable {
	t.Helper()
	h := &installable{removed: map[string]bool{}, kept: map[string][]sdktypes.Connection{}, tools: map[string][]sdkaction.Descriptor{}}
	h.harness = newHarnessWith(t, func(o *Options) {
		hub, ok := o.Connections.(*hubFake)
		require.True(t, ok)
		tidy := pluginAction("tidy", sdkaction.ScopePlugin, "")
		tidy.Effect = sdkaction.EffectWrite
		hub.declared["alpha"] = append(hub.declared["alpha"], tidy)
		o.Installed = func(plugin string) bool {
			h.mu.Lock()
			defer h.mu.Unlock()
			return !h.removed[plugin]
		}
	})
	h.relay.resync()
	return h
}

func (h *installable) uninstall(t *testing.T, plugin string) {
	t.Helper()
	settle(h.relay)
	h.mu.Lock()
	h.removed[plugin], h.kept[plugin], h.tools[plugin] = true, h.hub.connections[plugin], h.hub.declared[plugin]
	h.mu.Unlock()
	delete(h.hub.connections, plugin)
	h.hub.mu.Lock()
	delete(h.hub.declared, plugin)
	h.hub.mu.Unlock()
	h.relay.resync()
	require.NoError(t, h.relay.OnPluginUninstalled(t.Context(), plugin))
}

func (h *installable) install(plugin string) {
	settle(h.relay)
	h.mu.Lock()
	delete(h.removed, plugin)
	if connections := h.kept[plugin]; connections != nil {
		h.hub.connections[plugin] = connections
	}
	h.hub.mu.Lock()
	h.hub.declared[plugin] = h.tools[plugin]
	h.hub.mu.Unlock()
	h.mu.Unlock()
	h.relay.resync()
}

func (h *installable) policies(t *testing.T) map[Scope]ConnectionPolicyView {
	t.Helper()
	views, err := h.service.ListConnectionPolicies(h.settingsCtx)
	require.NoError(t, err)
	out := map[Scope]ConnectionPolicyView{}
	for _, view := range views {
		out[Scope{PluginID: view.PluginID, OwnerID: view.OwnerID, ConnectionID: view.ConnectionID}] = view
	}
	return out
}

func toolReach(view ConnectionPolicyView, name string) Reach {
	for _, tool := range view.Tools {
		if tool.Name == name {
			return tool.Reach
		}
	}
	return ""
}

// An uninstall takes what the rules give agents of the plugin, and keeps what they refuse: a plugin installed under the id
// again starts at the default.
func TestAnUninstallEndsWhatAPluginsRulesGive(t *testing.T) {
	h := newInstallable(t)
	giveTools := []string{"kubernetes_delete_resource", "alpha_tidy"}
	require.NoError(t, h.service.SetAgentReach(h.settingsCtx, kubeProd(), ReachChange))
	require.NoError(t, h.service.SetAgentReach(h.settingsCtx, alphaOwn(), ReachChange))
	require.NoError(t, h.service.SetAgentReach(h.settingsCtx, kubeTest(), ReachNever))
	for _, name := range giveTools {
		require.NoError(t, h.service.SetToolOverride(h.settingsCtx, Scope{}, name, ToolOverride{Enabled: new(true), Confirm: new(false)}))
	}
	require.NoError(t, h.service.SaveUserPreset(h.settingsCtx, "mine"))
	require.Subset(t, relaySettingsConfig(h.relay).UserPresets["mine"].Tools, giveTools)
	// The preset is kept for later and is not the default: the choices for single tools are made again on read-only.
	require.NoError(t, h.service.ApplyPreset(h.settingsCtx, Scope{}, actions.PresetReadOnly))
	for _, name := range giveTools {
		require.NoError(t, h.service.SetToolOverride(h.settingsCtx, Scope{}, name, ToolOverride{Enabled: new(true), Confirm: new(false)}))
	}
	require.Equal(t, ReachChange, h.policies(t)[kubeProd()].Reach)

	h.uninstall(t, "kubernetes")
	h.uninstall(t, "alpha")

	cfg := relaySettingsConfig(h.relay)
	require.NotContains(t, cfg.PluginReach, "alpha")
	require.NotEqual(t, actions.AccessAllowed, cfg.Connections["kubernetes"]["prod"].Access)
	for name, override := range cfg.Global.ToolOverrides {
		if slices.Contains(giveTools, name) {
			require.Equal(t, ToolOverride{Owner: override.Owner}, override, name)
		}
	}
	for _, name := range giveTools {
		require.NotContains(t, cfg.UserPresets["mine"].Tools, name)
	}
	require.Empty(t, cfg.UserPresets["mine"].Owners)

	gone := h.policies(t)
	require.True(t, gone[kubeTest()].Gone, "the block is shown while the plugin is gone")
	require.Equal(t, ReachNever, gone[kubeTest()].Reach)
	require.NotContains(t, gone, kubeProd(), "nothing is left to show of it")

	h.install("kubernetes")
	h.install("alpha")

	views := h.policies(t)
	require.False(t, views[kubeTest()].Gone)
	require.Equal(t, ReachNever, views[kubeTest()].Reach, "a block stays")
	require.Equal(t, ReachRead, views[kubeProd()].Reach)
	require.Zero(t, views[kubeProd()].ChangingTools)
	require.Equal(t, ReachNever, toolReach(views[kubeProd()], "kubernetes_delete_resource"))
	require.Equal(t, ReachRead, views[alphaOwn()].Reach)
	require.NotContains(t, toolNames(t, h.connect(t, nil)), "alpha_tidy")
}

// The page shows the No connection rule of a plugin that is gone, and removes it after a yes.
func TestTheRulesOfAPluginThatIsGoneAreShownAndRemoved(t *testing.T) {
	h := newInstallable(t)
	require.NoError(t, h.service.SetAgentReach(h.settingsCtx, alphaOwn(), ReachNever))
	require.NoError(t, h.service.SetPluginEnabled(h.settingsCtx, "alpha", false))
	h.uninstall(t, "alpha")

	view, shown := h.policies(t)[alphaOwn()]
	require.True(t, shown)
	require.True(t, view.Gone)
	require.Equal(t, ReachNever, view.Reach)

	require.NoError(t, h.service.RemoveConnectionRule(h.settingsCtx, alphaOwn()))
	require.NotContains(t, h.policies(t), alphaOwn())
	require.Empty(t, relaySettingsConfig(h.relay).PluginReach)
	require.Empty(t, relaySettingsConfig(h.relay).PluginEnabled)
}

// A loan is a grant of both plugins: the uninstall of either ends it, and what a row refuses stays.
func TestForgettingAPluginEndsItsLoansBothWays(t *testing.T) {
	cfg := DefaultConfig("token")
	lent := ConnectionPolicy{Access: actions.AccessAllowed, Policy: Policy{Preset: actions.PresetAll}}
	blocked := ConnectionPolicy{Access: actions.AccessBlocked}
	cfg.BorrowedConnections = map[string]map[string]map[string]ConnectionPolicy{
		"flux":    {"kubernetes": {"prod": lent, "test": blocked}},
		"gadgets": {"flux": {"own": lent}},
		"other":   {"kubernetes": {"prod": lent}},
	}
	require.True(t, cfg.forgetPlugin("flux", nil))
	require.Equal(t, actions.AccessInherit, cfg.BorrowedConnections["flux"]["kubernetes"]["prod"].Access, "what it borrows")
	require.Empty(t, cfg.BorrowedConnections["flux"]["kubernetes"]["prod"].Preset)
	require.Equal(t, actions.AccessBlocked, cfg.BorrowedConnections["flux"]["kubernetes"]["test"].Access)
	require.Equal(t, actions.AccessInherit, cfg.BorrowedConnections["gadgets"]["flux"]["own"].Access, "what it lends")
	require.Equal(t, lent, cfg.BorrowedConnections["other"]["kubernetes"]["prod"], "not of this plugin")
	require.False(t, cfg.forgetPlugin("flux", nil))
}

// A pending uninstall is finished while the host starts, before the relay has read its rules.
func TestAnUninstallBeforeTheRulesAreReadStillEndsTheGrants(t *testing.T) {
	store := &memoryStore{}
	saved := DefaultConfig("token")
	saved.PluginReach = map[string]Reach{"alpha": ReachChange, "kept": ReachChange}
	require.NoError(t, store.SaveMCPRelayConfig(saved, saved))
	relay := New(Options{Log: logging.NewNop(), Store: store, Connections: &fakeConnections{}})

	require.NoError(t, relay.OnPluginUninstalled(context.Background(), "alpha"))

	var document Config
	_, err := store.LoadMCPRelayConfig(&document)
	require.NoError(t, err)
	require.Equal(t, []string{"kept"}, slices.Collect(maps.Keys(document.PluginReach)))
}

// A block that the disk refused is saved as soon as it can be: at the next read of the connections, or when the host stops.
func TestABlockThatCouldNotBeSavedIsSavedLater(t *testing.T) {
	for name, later := range map[string]func(*testing.T, *Relay){
		"at the next discovery": func(_ *testing.T, r *Relay) { r.resync() },
		"at shutdown":           func(t *testing.T, r *Relay) { require.NoError(t, r.ServiceShutdown()) },
	} {
		t.Run(name, func(t *testing.T) {
			r, store, _ := newReach(t)
			store.failing.Store(true)
			require.ErrorIs(t, r.service.SetAgentReach(r.settingsCtx, reachAlpha(), ReachNever), errNotSaved)
			store.failing.Store(false)

			later(t, r.relay)

			var document Config
			_, err := store.LoadMCPRelayConfig(&document)
			require.NoError(t, err)
			require.Equal(t, actions.AccessBlocked, document.Connections["widgets"]["alpha"].Access)
		})
	}
}

// The host names what an uninstall could not erase, and calls it again.
func TestAnUninstallThatCannotBeSavedSaysWhatIsLeft(t *testing.T) {
	r, store, _ := newReach(t)
	r.reach(t, reachAlpha(), ReachChange)
	store.failing.Store(true)

	err := r.relay.OnPluginUninstalled(t.Context(), "widgets")

	var named interface{ UninstallSubject() string }
	require.ErrorAs(t, err, &named)
	require.Equal(t, "what agents were allowed to do with it", named.UninstallSubject())
	store.failing.Store(false)
	require.NoError(t, r.relay.OnPluginUninstalled(t.Context(), "widgets"))
	require.NotEqual(t, actions.AccessAllowed, store.saved(t)["alpha"].Access)
}

// While the host starts, an uninstall reads the rules and saves them, and leaves the inventory to Start.
func TestAnUninstallBeforeStartReadsNoInventory(t *testing.T) {
	store := &memoryStore{}
	saved := DefaultConfig("token")
	saved.PluginReach = map[string]Reach{"alpha": ReachChange}
	require.NoError(t, store.SaveMCPRelayConfig(saved, saved))
	connections := &fakeConnections{connections: map[string][]sdktypes.Connection{}}
	connections.listHook = func() { t.Error("a plugin was asked for its connections") }
	connections.stateHook = func() { t.Error("the inventory was read") }
	relay := New(Options{Log: logging.NewNop(), Store: store, Connections: connections})

	require.NoError(t, relay.OnPluginUninstalled(t.Context(), "alpha"))

	require.False(t, relay.inventoryReady)
}

// Nothing that a preset gives is left over an uninstall unless it is less than the default in force: a plugin installed
// again never gets more than the default has then, also where the default was narrowed in between.
func TestAnUninstallKeepsNoPresetThatCouldOutgrowTheDefault(t *testing.T) {
	read, all, none, mine := actions.PresetReadOnly, actions.PresetAll, actions.PresetNone, "mine"
	for _, tc := range []struct{ def, row, want string }{
		{def: all, row: all, want: ""},
		{def: read, row: all, want: ""},
		{def: none, row: all, want: ""},
		{def: mine, row: all, want: ""},
		{def: read, row: read, want: ""},
		{def: none, row: read, want: ""},
		{def: mine, row: read, want: ""},
		{def: mine, row: mine, want: ""},
		{def: read, row: mine, want: ""},
		{def: all, row: read, want: read},
		{def: all, row: mine, want: mine},
		{def: all, row: none, want: none},
		{def: none, row: none, want: none},
	} {
		t.Run(tc.row+" under "+tc.def, func(t *testing.T) {
			cfg := DefaultConfig("token")
			cfg.UserPresets = map[string]UserPreset{mine: {Tools: []string{"widgets_read"}, Owners: map[string]string{"widgets_read": "widgets"}}}
			cfg.Global.Preset = tc.def
			row := ConnectionPolicy{Policy: Policy{Preset: tc.row}, NoneAnswered: []string{"earlier"}}
			cfg.Connections = map[string]map[string]ConnectionPolicy{"widgets": {"alpha": row}}
			cfg.LegacyConnections = map[string]map[string]ConnectionPolicy{"widgets": {"old": row}}

			cfg.forgetPlugin("widgets", nil)

			require.Equal(t, tc.want, cfg.Connections["widgets"]["alpha"].Preset)
			require.Equal(t, tc.want, cfg.LegacyConnections["widgets"]["old"].Preset)
			require.Empty(t, cfg.Connections["widgets"]["alpha"].NoneAnswered)
		})
	}
}

// A Read kept under a default of all does not give reads once the default is none when the plugin is installed again.
func TestAReadKeptOverAnUninstallEndsWhenTheDefaultIsNoneAtTheReinstall(t *testing.T) {
	r, _, _ := newReach(t)
	publishPolicy(r.relay, func(c *Config) {
		c.Global.Preset = actions.PresetAll
		c.Connections = map[string]map[string]ConnectionPolicy{"widgets": {"alpha": {Policy: Policy{Preset: actions.PresetReadOnly}}}}
		c.PluginReach = map[string]Reach{"widgets": ReachRead}
	})
	require.NoError(t, r.relay.OnPluginUninstalled(t.Context(), "widgets"))
	kept := relaySettingsConfig(r.relay)
	require.Equal(t, actions.PresetReadOnly, kept.Connections["widgets"]["alpha"].Preset)
	require.Equal(t, ReachRead, kept.PluginReach["widgets"])

	publishPolicy(r.relay, func(c *Config) { c.Global.Preset = actions.PresetNone })
	require.NoError(t, r.relay.OnPluginFirstInstall(t.Context(), "widgets"))

	cfg := relaySettingsConfig(r.relay)
	require.Empty(t, cfg.Connections["widgets"]["alpha"].Preset)
	require.NotContains(t, cfg.PluginReach, "widgets")
}

// The choices of a plugin whose name begins another's are not the other's: kube is not kubernetes.
func TestForgettingAPluginLeavesThePluginsItsNameBegins(t *testing.T) {
	cfg := DefaultConfig("token")
	on := ToolOverride{Enabled: new(true)}
	cfg.Global.ToolOverrides = map[string]ToolOverride{"kubernetes_delete": on, "kube_delete": on}

	require.True(t, cfg.forgetPlugin("kube", nil))

	require.Equal(t, map[string]ToolOverride{"kubernetes_delete": on}, cfg.Global.ToolOverrides)
}

// The host's own tools are not a plugin that was removed.
func TestTheHostsOwnToolsAreNoRemovedPlugin(t *testing.T) {
	cfg := DefaultConfig("token")
	cfg.PluginEnabled = map[string]bool{"omniview": false}
	cfg.PluginReach = map[string]Reach{"omniview": ReachNever}

	require.Empty(t, cfg.goneRules(func(string) bool { return false }))
}

// A change that is still owed to the disk fails the uninstall it came from, again and again, and no other.
func TestAnOwedChangeFailsOnlyTheUninstallItCameFrom(t *testing.T) {
	r, store, _ := newReach(t)
	r.reach(t, reachAlpha(), ReachChange)
	store.failing.Store(true)
	require.ErrorIs(t, r.relay.OnPluginUninstalled(t.Context(), "widgets"), errNotSaved)

	require.NoError(t, r.relay.OnPluginUninstalled(t.Context(), "sprockets"))
	require.ErrorIs(t, r.relay.OnPluginUninstalled(t.Context(), "widgets"), errNotSaved)

	store.failing.Store(false)
	require.NoError(t, r.relay.OnPluginUninstalled(t.Context(), "widgets"))
	require.NotEqual(t, actions.AccessAllowed, store.saved(t)["alpha"].Access)
}

// A kept block of a loan is shown while either plugin is gone, and is removed after a yes.
func TestABlockedLoanOfAGonePluginIsShownAndRemoved(t *testing.T) {
	h := newInstallable(t)
	lent := Scope{PluginID: "gadgets", OwnerID: "alpha", ConnectionID: "main"}
	publishPolicy(h.relay, func(c *Config) {
		require.NoError(t, c.SetConnectionAccess(lent, actions.AccessBlocked))
	})
	require.NoError(t, h.service.SetPluginEnabled(h.settingsCtx, "alpha", false))
	h.uninstall(t, "alpha")

	view, shown := h.policies(t)[lent]
	require.True(t, shown)
	require.True(t, view.Gone)
	require.Equal(t, ReachNever, view.Reach)

	require.NoError(t, h.service.RemoveConnectionRule(h.settingsCtx, lent))

	require.NotContains(t, h.policies(t), lent)
	cfg := relaySettingsConfig(h.relay)
	require.False(t, cfg.BorrowAllowed("gadgets", "alpha", "main"))
}

// A loan that was saved before an uninstall ended loans must not open at a reinstall because the person removed the rule
// that kept the plugin off.
func TestRemovingTheRuleOfAGonePluginEndsItsLoans(t *testing.T) {
	h := newInstallable(t)
	require.NoError(t, h.service.SetPluginEnabled(h.settingsCtx, "alpha", false))
	h.uninstall(t, "alpha")
	lent := Scope{PluginID: "gadgets", OwnerID: "alpha", ConnectionID: "main"}
	publishPolicy(h.relay, func(c *Config) {
		require.NoError(t, c.SetConnectionAccess(lent, actions.AccessAllowed)) // as a document from before holds it
	})

	require.NoError(t, h.service.RemoveConnectionRule(h.settingsCtx, alphaOwn()))

	cfg := relaySettingsConfig(h.relay)
	require.True(t, cfg.PluginOn("alpha"))
	require.False(t, cfg.BorrowAllowed("gadgets", "alpha", "main"))
}
