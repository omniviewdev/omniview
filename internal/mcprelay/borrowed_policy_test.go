package mcprelay

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/actions"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
)

// mainEraDocument is a settings document as the relay saved it before borrowed connections were decided for their owner: the
// person's decision for a connection that gadgets borrows was kept under gadgets and the connection id alone.
func mainEraDocument(t *testing.T, legacy ConnectionPolicy) []byte {
	t.Helper()
	cfg := DefaultConfig("main-era-token")
	cfg.Global.Preset = actions.PresetAll
	if legacy.ToolOverrides == nil {
		legacy.ToolOverrides = map[string]ToolOverride{}
	}
	cfg.Connections["gadgets"] = map[string]ConnectionPolicy{"c1": legacy}
	encoded, err := json.Marshal(cfg)
	require.NoError(t, err)
	var document map[string]any
	require.NoError(t, json.Unmarshal(encoded, &document))
	delete(document, "borrowedConnections")
	encoded, err = json.Marshal(document)
	require.NoError(t, err)
	return encoded
}

func borrowedRow(t *testing.T, h *harness, consumer, owner, connection string) (ConnectionPolicyView, bool) {
	t.Helper()
	rows, err := h.service.ListConnectionPolicies(t.Context())
	require.NoError(t, err)
	for _, row := range rows {
		if row.PluginID == consumer && row.OwnerID == owner && row.ConnectionID == connection {
			return row, true
		}
	}
	return ConnectionPolicyView{}, false
}

// A decision the person saved for a connection that a plugin borrows, before decisions were kept for the owner, never becomes an
// allowance. A borrowed connection with no decision of its own under its owner is reached by no agent; the restrictions of the old
// row are the owner-scoped row's first, and an old allowance is not carried.
func TestAMainEraDecisionForABorrowedConnectionNeverWidens(t *testing.T) {
	lent := map[string][]sdktypes.Connection{"gadgets/widgets": {{ID: "c1", Name: "Widgets one"}}}
	for _, tc := range []struct {
		name   string
		legacy ConnectionPolicy
		check  func(t *testing.T, row ConnectionPolicyView, cfg Config)
	}{
		{"a block", ConnectionPolicy{Access: actions.AccessBlocked}, func(t *testing.T, row ConnectionPolicyView, _ Config) {
			require.Equal(t, actions.AccessBlocked, row.Access)
		}},
		{"a restrictive preset", ConnectionPolicy{Policy: Policy{Preset: actions.PresetNone}}, func(t *testing.T, row ConnectionPolicyView, _ Config) {
			require.Equal(t, actions.PresetNone, row.Preset)
		}},
		{"a disabled override", ConnectionPolicy{Policy: Policy{ToolOverrides: map[string]ToolOverride{"gadgets_borrow": {Enabled: new(false), Confirm: new(true)}}}},
			func(t *testing.T, _ ConnectionPolicyView, cfg Config) {
				override := cfg.scopedPolicy(Scope{PluginID: "gadgets", OwnerID: "widgets", ConnectionID: "c1"}).ToolOverrides["gadgets_borrow"]
				require.Equal(t, new(false), override.Enabled)
				require.Equal(t, new(true), override.Confirm)
			}},
		{"an allowance", ConnectionPolicy{Access: actions.AccessAllowed}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			document := mainEraDocument(t, tc.legacy)
			h, hub := newHubHarnessWith(t, hubDeclared(), lent, func(o *Options) {
				o.Store = &memoryStore{data: document}
			})
			enableTools(t, h, "gadgets_borrow")
			session := h.connect(t, nil)
			require.NotContains(t, toolNames(t, session), "gadgets_borrow", "no agent reaches the borrowed connection")
			_, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "gadgets_borrow", Arguments: map[string]any{"connection_id": "c1", "name": "a"}})
			require.ErrorContains(t, err, `unknown tool "gadgets_borrow"`, "the tool is not offered at all")
			require.Empty(t, hub.received())

			row, listed := borrowedRow(t, h, "gadgets", "widgets", "c1")
			require.True(t, listed)
			require.False(t, row.EffectiveAccess)
			cfg := relaySettingsConfig(h.relay)
			if tc.check == nil {
				require.NotEqual(t, actions.AccessAllowed, cfg.scopedPolicy(Scope{PluginID: "gadgets", OwnerID: "widgets", ConnectionID: "c1"}).Access,
					"an old allowance is not carried")
				return
			}
			tc.check(t, row, cfg)
		})
	}
}

// A preset is carried only when it is a restriction whatever the global policy is or becomes: "none" and "read-only" always, never
// "all", and never a preset of the person's, whose tools may be writes that the global policy does not enable. The global policy in
// force, its preset and its overrides of other tools, change nothing.
func TestOnlyARestrictivePresetIsCarriedWhateverTheGlobalPolicy(t *testing.T) {
	borrowed := Scope{PluginID: "gadgets", OwnerID: "widgets", ConnectionID: "c1"}
	for _, tc := range []struct {
		name    string
		preset  string
		carried bool
	}{
		{"none", actions.PresetNone, true},
		{"read-only", actions.PresetReadOnly, true},
		{"all", actions.PresetAll, false},
		{"a preset of the person's", "mine", false},
	} {
		for _, global := range []string{actions.PresetAll, actions.PresetReadOnly, actions.PresetNone} {
			for _, other := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s under %s, another tool disabled: %t", tc.name, global, other), func(t *testing.T) {
					cfg := DefaultConfig("token")
					cfg.Global.Preset = global
					if other {
						cfg.Global.ToolOverrides["sprockets_spin"] = ToolOverride{Enabled: new(false)} // a tool that the loan has nothing to do with
					}
					cfg.UserPresets["mine"] = UserPreset{Tools: []string{"gadgets_borrow"}}
					cfg.LegacyConnections = map[string]map[string]ConnectionPolicy{"gadgets": {"c1": {Policy: Policy{Preset: tc.preset, ToolOverrides: map[string]ToolOverride{}}}}}
					carried, ok := cfg.carriedPolicy(borrowed)
					if !tc.carried {
						require.False(t, ok, "nothing restrictive to carry: %+v", carried)
						return
					}
					require.True(t, ok)
					require.Equal(t, tc.preset, carried.Preset)
				})
			}
		}
	}
}

// Only a document saved before borrowed connections were decided for their owner is carried. A decision the person makes now for a
// plugin's own connection is that connection's alone: a discovery never copies it to a connection that an owner lends under the
// same id.
func TestADecisionForThePluginsOwnConnectionIsNeverCarriedToALoan(t *testing.T) {
	h, _ := newHubHarnessWith(t, hubDeclared(), map[string][]sdktypes.Connection{"gadgets/widgets": {{ID: "c1", Name: "Widgets one"}}}, nil)
	require.NoError(t, h.service.SetConnectionAccess(h.settingsCtx, "gadgets", "", "c1", actions.AccessBlocked))
	rediscover(h.relay)
	cfg := relaySettingsConfig(h.relay)
	borrowed := Scope{PluginID: "gadgets", OwnerID: "widgets", ConnectionID: "c1"}
	require.False(t, cfg.hasRow(borrowed), "the own connection's block is not a row of the loan")
	require.Equal(t, actions.AccessInherit, cfg.scopedPolicy(borrowed).Access)
}

// A discovery that changes nothing of what applies does not withdraw the question that the person is answering: a settings change
// that waits on them is saved when they approve it. The loan is first seen by the discovery that publishes while the person decides.
func TestADiscoveryWhileThePersonDecidesKeepsTheQuestion(t *testing.T) {
	var h *harness
	var during, lending, discovered atomic.Bool
	approver := settingsApproverFunc(func(context.Context, access.Confirmation) (bool, error) {
		if during.Load() {
			lending.Store(true)
			rediscover(h.relay)
			discovered.Store(true)
		}
		return true, nil
	})
	h, _ = newHubHarnessWith(t, hubDeclared(), nil, func(o *Options) {
		o.Broker = actions.NewBroker(approver)
		o.BorrowedConnections = func(_ context.Context, consumer, owner string, _ bool) ([]sdktypes.Connection, error) {
			if lending.Load() && consumer == "gadgets" && owner == "widgets" {
				return []sdktypes.Connection{{ID: "c1", Name: "Widgets one"}}, nil
			}
			return nil, resourcev2.NewError("GRANT_DENIED", "Cross-plugin connection access is not permitted.")
		}
	})
	require.NoError(t, h.service.SetBlockConnectionsByDefault(h.settingsCtx, true))
	require.NoError(t, h.service.SetConnectionAccess(h.settingsCtx, "gadgets", "", "c1", actions.AccessAllowed))
	rediscover(h.relay)
	during.Store(true)
	require.NoError(t, h.service.SetConnectionAccess(h.settingsCtx, "widgets", "", "c1", actions.AccessAllowed))
	require.True(t, discovered.Load(), "the discovery published while the person decided")
}

// The restrictions carried from the old row stand once the person allows the borrowed connection under its owner.
func TestACarriedRestrictionStandsAfterTheOwnerScopedAllowance(t *testing.T) {
	lent := map[string][]sdktypes.Connection{"gadgets/widgets": {{ID: "c1", Name: "Widgets one"}}}
	document := mainEraDocument(t, ConnectionPolicy{Policy: Policy{ToolOverrides: map[string]ToolOverride{"gadgets_borrow": {Enabled: new(false)}}}})
	h, hub := newHubHarnessWith(t, hubDeclared(), lent, func(o *Options) { o.Store = &memoryStore{data: document} })
	enableTools(t, h, "gadgets_borrow")
	require.NoError(t, h.service.SetConnectionAccess(h.settingsCtx, "gadgets", "widgets", "c1", actions.AccessAllowed))
	rediscover(h.relay)
	session := h.connect(t, nil)
	require.NotContains(t, toolNames(t, session), "gadgets_borrow", "the tool the old row disabled stays disabled")
	require.Empty(t, hub.received())
}

// The agent's list of connections names a borrowed connection only for an owner that a tool of the plugin borrows from: what else
// the manifests lend the plugin is for the person's settings.
func TestListConnectionsShowsOnlyOwnersThatAToolBorrowsFrom(t *testing.T) {
	lent := map[string][]sdktypes.Connection{
		"gadgets/widgets":   {{ID: "c1", Name: "Widgets one"}},
		"gadgets/sprockets": {{ID: "s1", Name: "Sprockets one"}},
	}
	declared := hubDeclared()
	declared["sprockets"] = nil
	h, _ := newHubHarnessLending(t, declared, lent)
	enableTools(t, h, "gadgets_borrow")
	session := h.connect(t, nil)
	require.Equal(t, []listedConnection{{ID: "c1", Owner: "widgets", EnabledTools: []string{"gadgets_borrow"}}}, listedConnections(t, session, "gadgets"))
	_, listed := borrowedRow(t, h, "gadgets", "sprockets", "s1")
	require.True(t, listed, "the settings list the loan")
}

// Every edit of a connection's access or preset comes from the person's own window, a restrictive one too, and names a connection
// that exists: the plugin's own, or one that its owner lends it.
func TestAConnectionEditIsTheWindowsAndNamesALentConnection(t *testing.T) {
	h, _ := newHubHarnessWith(t, hubDeclared(), map[string][]sdktypes.Connection{"gadgets/widgets": {{ID: "c1", Name: "Widgets one"}}}, nil)
	require.ErrorIs(t, h.service.SetConnectionAccess(context.Background(), "gadgets", "widgets", "c1", actions.AccessBlocked), errSettingsWindow)
	require.ErrorIs(t, h.service.ApplyPreset(context.Background(), Scope{PluginID: "gadgets", OwnerID: "widgets", ConnectionID: "c1"}, actions.PresetNone), errSettingsWindow)
	require.ErrorIs(t, h.service.SetToolOverride(context.Background(), Scope{PluginID: "gadgets", OwnerID: "widgets", ConnectionID: "c1"}, "gadgets_borrow",
		ToolOverride{Enabled: new(false)}), errSettingsWindow, "a restrictive override comes from the window too")
	for _, scope := range []Scope{
		{PluginID: "gadgets", OwnerID: "sprockets", ConnectionID: "c1"},
		{PluginID: "gadgets", OwnerID: "widgets", ConnectionID: "c9"},
		{PluginID: "nobody", OwnerID: "widgets", ConnectionID: "c1"},
	} {
		require.Error(t, h.service.SetConnectionAccess(h.settingsCtx, scope.PluginID, scope.OwnerID, scope.ConnectionID, actions.AccessBlocked), scope.String())
		require.Error(t, h.service.ApplyPreset(h.settingsCtx, scope, actions.PresetNone), scope.String())
	}
	cfg := relaySettingsConfig(h.relay)
	require.Empty(t, cfg.BorrowedConnections, "nothing is kept for a connection that is not lent")
}

// The person's question for a borrowed connection is bound to its owner and says it: two owners' connections of one id are two
// questions.
func TestTheQuestionForABorrowedConnectionNamesItsOwner(t *testing.T) {
	var mu sync.Mutex
	var asked []access.Confirmation
	approver := settingsApproverFunc(func(_ context.Context, req access.Confirmation) (bool, error) {
		mu.Lock()
		asked = append(asked, req)
		mu.Unlock()
		return true, nil
	})
	h, _ := newHubHarnessWith(t, hubDeclared(), map[string][]sdktypes.Connection{"gadgets/widgets": {{ID: "c1", Name: "Widgets one"}}},
		func(o *Options) { o.Broker = actions.NewBroker(approver) })
	mu.Lock()
	asked = nil
	mu.Unlock()
	require.NoError(t, h.service.SetConnectionAccess(h.settingsCtx, "gadgets", "widgets", "c1", actions.AccessAllowed))
	mu.Lock()
	defer mu.Unlock()
	require.Len(t, asked, 1)
	require.Equal(t, "widgets", asked[0].Target.Scope["owner"], "the approval is bound to the owner")
	require.Equal(t, "gadgets · Widgets one (lent by widgets)", asked[0].Target.Scope[settingsScopeKey])
}

// A loan that ends while the person decides is not decided: the approved change is checked against the inventory again before it is
// saved.
func TestALoanWithdrawnWhileThePersonDecidesIsNotSaved(t *testing.T) {
	var withdrawn atomic.Bool
	approver := settingsApproverFunc(func(context.Context, access.Confirmation) (bool, error) {
		withdrawn.Store(true)
		return true, nil
	})
	h, _ := newHubHarnessWith(t, hubDeclared(), nil, func(o *Options) {
		o.Broker = actions.NewBroker(approver)
		o.BorrowedConnections = func(_ context.Context, consumer, owner string, _ bool) ([]sdktypes.Connection, error) {
			if consumer == "gadgets" && owner == "widgets" && !withdrawn.Load() {
				return []sdktypes.Connection{{ID: "c1", Name: "Widgets one"}}, nil
			}
			return nil, resourcev2.NewError("GRANT_DENIED", "Cross-plugin connection access is not permitted.")
		}
	})
	withdrawn.Store(false)
	require.ErrorIs(t, h.service.SetConnectionAccess(h.settingsCtx, "gadgets", "widgets", "c1", actions.AccessAllowed), errNotLent)
	cfg := relaySettingsConfig(h.relay)
	require.NotEqual(t, actions.AccessAllowed, cfg.scopedPolicy(Scope{PluginID: "gadgets", OwnerID: "widgets", ConnectionID: "c1"}).Access)
}

// A borrowed connection that the person has not allowed says so in the settings, apart from one that is blocked.
func TestABorrowedConnectionNotAllowedYetSaysSo(t *testing.T) {
	h, hub := newHubHarnessWith(t, hubDeclared(), map[string][]sdktypes.Connection{"gadgets/widgets": {{ID: "c1", Name: "Widgets one"}}}, nil)
	// A connection of its own lets the plugin's actions be read while the loan is not allowed.
	hub.connections["gadgets"] = []sdktypes.Connection{{ID: "g1", Name: "Gadgets one"}}
	enableTools(t, h, "gadgets_borrow")
	scope := Scope{PluginID: "gadgets", OwnerID: "widgets", ConnectionID: "c1"}
	source := func() string {
		views, err := h.service.ListTools(scope)
		require.NoError(t, err)
		require.Len(t, views, 1)
		return views[0].EnabledSource
	}
	require.Equal(t, "connection-not-allowed", source())
	require.NoError(t, h.service.SetConnectionAccess(h.settingsCtx, "gadgets", "widgets", "c1", actions.AccessBlocked))
	require.Equal(t, "connection-blocked", source())
}

// An owner may be called anything a plugin id allows, "configured" too: the connections a plugin borrows from it are never taken
// for the plugin's own configured connections.
func TestAnOwnerNamedConfiguredIsNotThePluginsOwnConfiguredConnections(t *testing.T) {
	declared := hubDeclared()
	declared["gadgets"] = []sdkaction.Descriptor{actionDescriptor("borrow", sdkaction.ScopeConnection, sdkaction.EffectWrite, new(true), "configured")}
	declared["configured"] = nil
	lent := map[string][]sdktypes.Connection{"gadgets/configured": {{ID: "x1", Name: "Lent one"}}}
	h, hub := newHubHarnessWith(t, declared, lent, nil)
	hub.connections["gadgets"] = []sdktypes.Connection{{ID: "g1", Name: "Gadgets one"}}
	allowLoans(t, h, lent)
	enableTools(t, h, "gadgets_borrow")
	session := h.connect(t, nil)
	names := toolNames(t, session)
	require.Contains(t, names, "gadgets_resource_read", "the plugin's own configured connection has its grouped tools")
	require.Contains(t, names, "gadgets_borrow", "the loan of the owner named configured is decided for that owner")

	// The person blocks the plugin's own connection: its grouped tools go, and the loan's tool stays.
	require.NoError(t, h.service.SetConnectionAccess(h.settingsCtx, "gadgets", "", "g1", actions.AccessBlocked))
	rediscover(h.relay)
	names = toolNames(t, session)
	require.NotContains(t, names, "gadgets_resource_read", "the loan of the owner named configured never stands for the plugin's own connection")
	require.Contains(t, names, "gadgets_borrow")
}

// Saving a preset that a borrowed connection uses is a widening of that connection when it enables more there, and the person is
// asked.
func TestSavingAPresetABorrowedConnectionUsesIsAskedWhenItWidens(t *testing.T) {
	h, _ := newHubHarnessLending(t, hubDeclared(), map[string][]sdktypes.Connection{"gadgets/widgets": {{ID: "c1", Name: "Widgets one"}}})
	s, ctx := h.service, h.settingsCtx
	const name = "Shared preset"
	scope := Scope{PluginID: "gadgets", OwnerID: "widgets", ConnectionID: "c1"}
	require.NoError(t, s.ApplyPreset(ctx, Scope{}, actions.PresetNone))
	require.NoError(t, s.SaveUserPreset(ctx, name))
	require.NoError(t, s.ApplyPreset(ctx, scope, name))
	require.NoError(t, s.ApplyPreset(ctx, Scope{}, actions.PresetAll))
	h.relay.broker = nil
	require.ErrorContains(t, s.SaveUserPreset(ctx, name), "approval unavailable")
	cfg := relaySettingsConfig(h.relay)
	require.Empty(t, cfg.UserPresets[name].Tools)
}
