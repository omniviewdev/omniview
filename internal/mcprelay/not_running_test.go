package mcprelay

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
)

// stopped is a harness in which the host holds the plugins of refused back.
func stopped(t *testing.T, refused map[string]plugintypes.Incompatibility) *harness {
	t.Helper()
	return newHarnessWith(t, func(o *Options) {
		o.NotRunning = func() map[string]plugintypes.Incompatibility { return refused }
	})
}

func contractRefusal(fit, waitsFor string) plugintypes.Incompatibility {
	return plugintypes.Incompatibility{Wire: true, Contract: true, Fit: fit, WaitsFor: waitsFor}
}

func protocolRefusal(spoken int) plugintypes.Incompatibility {
	return plugintypes.Incompatibility{PluginProtocol: spoken, Accepted: plugintypes.ProtocolRange{Oldest: 3, Newest: 4}}
}

func notRunningOf(t *testing.T, data string) []notRunningPlugin {
	t.Helper()
	var out struct {
		NotRunning []notRunningPlugin `json:"notRunning"`
	}
	require.NoError(t, json.Unmarshal([]byte(data), &out))
	return out.NotRunning
}

// A plugin that does not fit has no tools and no connection to list: without a word of it an agent reads that there is
// nothing there. The list says which it is and why, in words of the host.
func TestAPluginThatDoesNotRunIsSaidWithItsReason(t *testing.T) {
	h := stopped(t, map[string]plugintypes.Incompatibility{
		"newer":    contractRefusal("too-new", ""),
		"older":    contractRefusal("too-old", ""),
		"lacking":  contractRefusal("missing", ""),
		"declared": {MinOmniview: &plugintypes.HostVersion{Major: 9}},
		"ahead":    protocolRefusal(5),
		"behind":   protocolRefusal(2),
		"wired":    {Wire: true},
		"waiting":  contractRefusal("too-new", "newer"),
	})
	session := h.connect(t, nil)
	_, data := connectionsOf(t, session, nil)
	assert.Equal(t, []notRunningPlugin{
		{Plugin: "ahead", Why: "needs a newer Omniview"},
		{Plugin: "behind", Why: "needs an update"},
		{Plugin: "declared", Why: "needs a newer Omniview"},
		{Plugin: "lacking", Why: "uses something this Omniview does not have"},
		{Plugin: "newer", Why: "needs a newer Omniview"},
		{Plugin: "older", Why: "needs an update"},
		{Plugin: "waiting", Why: "waits for another plugin that does not fit this Omniview"},
		{Plugin: "wired", Why: "does not fit this Omniview"},
	}, notRunningOf(t, data))

	_, one := connectionsOf(t, session, map[string]any{"plugin": "older"})
	assert.Equal(t, []notRunningPlugin{{Plugin: "older", Why: "needs an update"}}, notRunningOf(t, one))
}

// What the agent may not use is answered as what is not there: no id, not by name, and not as the plugin that another
// waits for.
func TestAPluginTheAgentMayNotUseIsNotSaidToBeStopped(t *testing.T) {
	blocked := func(c *Config, connection, access string) {
		require.NoError(t, c.SetConnectionAccess(Scope{PluginID: "hidden", ConnectionID: connection}, access))
	}
	for name, keep := range map[string]func(c *Config){
		"switched off": func(c *Config) { c.PluginEnabled["hidden"] = false },
		"its list is off": func(c *Config) {
			c.Global.ToolOverrides = map[string]ToolOverride{"hidden_list_connections": {Enabled: new(false)}}
		},
		"its list asks first": func(c *Config) {
			c.Global.ToolOverrides = map[string]ToolOverride{"hidden_list_connections": {Confirm: new(true)}}
		},
		"nothing is allowed by default": func(c *Config) { c.BlockConnectionsByDefault = true },
		"every decided connection is blocked": func(c *Config) {
			blocked(c, "one", actions.AccessBlocked)
			blocked(c, "two", actions.AccessBlocked)
		},
		"what it borrows is closed on the plugin that lends it": func(c *Config) {
			c.BlockConnectionsByDefault = true
			require.NoError(t, c.SetConnectionAccess(Scope{PluginID: "hidden", OwnerID: "lender", ConnectionID: "one"}, actions.AccessAllowed))
			require.NoError(t, c.SetConnectionAccess(Scope{PluginID: "lender", OwnerID: "", ConnectionID: "one"}, actions.AccessBlocked))
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := stopped(t, map[string]plugintypes.Incompatibility{
				"hidden": contractRefusal("too-new", ""), "waiting": contractRefusal("too-new", "hidden"),
			})
			publishPolicy(h.relay, keep)
			session := h.connect(t, nil)
			_, data := connectionsOf(t, session, nil)
			assert.NotContains(t, data, "hidden")
			_, asked := connectionsOf(t, session, map[string]any{"plugin": "hidden"})
			_, unknown := connectionsOf(t, session, map[string]any{"plugin": "no-such-plugin"})
			assert.Equal(t, unknown, asked)
		})
	}

	for name, keep := range map[string]func(c *Config){
		"one decided connection of two is allowed": func(c *Config) {
			blocked(c, "one", actions.AccessBlocked)
			blocked(c, "two", actions.AccessAllowed)
		},
		"allowed against a default that blocks": func(c *Config) {
			c.BlockConnectionsByDefault = true
			blocked(c, "one", actions.AccessAllowed)
		},
		"only a connection that it borrows is allowed": func(c *Config) {
			c.BlockConnectionsByDefault = true
			require.NoError(t, c.SetConnectionAccess(Scope{PluginID: "lender", OwnerID: "", ConnectionID: "one"}, actions.AccessAllowed))
			require.NoError(t, c.SetConnectionAccess(Scope{PluginID: "hidden", OwnerID: "lender", ConnectionID: "one"}, actions.AccessAllowed))
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := stopped(t, map[string]plugintypes.Incompatibility{"hidden": contractRefusal("too-new", "")})
			publishPolicy(h.relay, keep)
			_, data := connectionsOf(t, h.connect(t, nil), nil)
			assert.Equal(t, []notRunningPlugin{{Plugin: "hidden", Why: "needs a newer Omniview"}}, notRunningOf(t, data))
		})
	}
}

// The list says twenty at most, and nothing of an id that cannot be shown as it is.
func TestTheListOfStoppedPluginsIsBounded(t *testing.T) {
	refused := map[string]plugintypes.Incompatibility{"Not An Id": contractRefusal("too-new", "")}
	for i := range 30 {
		refused[fmt.Sprintf("plugin-%02d", i)] = contractRefusal("too-new", "")
	}
	h := stopped(t, refused)
	_, data := connectionsOf(t, h.connect(t, nil), nil)
	said := notRunningOf(t, data)
	require.Len(t, said, maxNotRunning)
	assert.Equal(t, "plugin-00", said[0].Plugin)
	assert.Equal(t, "plugin-19", said[19].Plugin)
}
