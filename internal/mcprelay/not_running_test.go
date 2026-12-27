package mcprelay

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
)

// stopped is a harness in which the host holds the plugins of refused back.
func stopped(t *testing.T, held map[string]plugintypes.Held) *harness {
	t.Helper()
	return newHarnessWith(t, func(o *Options) {
		o.NotRunning = func() map[string]plugintypes.Held { return held }
	})
}

// withConnections is a held plugin that declares the resource capability, and pageOnly one that does not.
func withConnections(why plugintypes.Incompatibility) plugintypes.Held {
	return plugintypes.Held{Why: why, Connections: true}
}

func pageOnly(why plugintypes.Incompatibility) plugintypes.Held {
	return plugintypes.Held{Why: why, Connections: false}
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
	h := stopped(t, map[string]plugintypes.Held{
		"newer":    withConnections(contractRefusal("too-new", "")),
		"older":    withConnections(contractRefusal("too-old", "")),
		"lacking":  withConnections(contractRefusal("missing", "")),
		"declared": withConnections(plugintypes.Incompatibility{MinOmniview: &plugintypes.HostVersion{Major: 9}}),
		"ahead":    withConnections(protocolRefusal(5)),
		"behind":   withConnections(protocolRefusal(2)),
		"wired":    withConnections(plugintypes.Incompatibility{Wire: true}),
		"waiting":  withConnections(contractRefusal("too-new", "newer")),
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
			h := stopped(t, map[string]plugintypes.Held{"hidden": withConnections(contractRefusal("too-new", ""))})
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
			h := stopped(t, map[string]plugintypes.Held{"hidden": withConnections(contractRefusal("too-new", ""))})
			publishPolicy(h.relay, keep)
			_, data := connectionsOf(t, h.connect(t, nil), nil)
			assert.Equal(t, []notRunningPlugin{{Plugin: "hidden", Why: "needs a newer Omniview"}}, notRunningOf(t, data))
		})
	}
}

// A plugin that never had anything for agents, a page or a theme pack, is not made known to them by ceasing to fit: it
// is said only where the person has decided on a connection or a loan of it.
func TestAPluginWithNoConnectionsIsNotSaidToBeStopped(t *testing.T) {
	h := stopped(t, map[string]plugintypes.Held{
		"page-only": pageOnly(contractRefusal("too-new", "")), "theme-pack": pageOnly(protocolRefusal(2)),
	})
	session := h.connect(t, nil)
	_, data := connectionsOf(t, session, nil)
	assert.NotContains(t, data, "notRunning")
	_, asked := connectionsOf(t, session, map[string]any{"plugin": "page-only"})
	_, unknown := connectionsOf(t, session, map[string]any{"plugin": "no-such-plugin"})
	assert.Equal(t, unknown, asked)

	publishPolicy(h.relay, func(c *Config) {
		require.NoError(t, c.SetConnectionAccess(Scope{PluginID: "lender", OwnerID: "", ConnectionID: "one"}, actions.AccessAllowed))
		require.NoError(t, c.SetConnectionAccess(Scope{PluginID: "page-only", OwnerID: "lender", ConnectionID: "one"}, actions.AccessAllowed))
	})
	_, data = connectionsOf(t, session, nil)
	assert.Equal(t, []notRunningPlugin{{Plugin: "page-only", Why: "needs a newer Omniview"}}, notRunningOf(t, data))
}

// A loan that is decided and not allowed is a decision too: the default for connections of its own does not then speak.
func TestAPluginWhoseOnlyDecisionIsAClosedLoanIsNotSaid(t *testing.T) {
	h := stopped(t, map[string]plugintypes.Held{"hidden": withConnections(contractRefusal("too-new", ""))})
	publishPolicy(h.relay, func(c *Config) {
		require.NoError(t, c.SetConnectionAccess(Scope{PluginID: "hidden", OwnerID: "lender", ConnectionID: "one"}, actions.AccessBlocked))
	})
	_, data := connectionsOf(t, h.connect(t, nil), nil)
	assert.NotContains(t, data, "hidden")
}

// That a plugin waits for another says that the other is there: it is said only where the other may be heard of.
func TestTheWaitedForPluginIsSpokenOfOnlyWhereItMayBeHeardOf(t *testing.T) {
	h := stopped(t, map[string]plugintypes.Held{
		"borrower": withConnections(contractRefusal("too-new", "lender")),
		"lender":   withConnections(contractRefusal("too-new", "")),
		"orphan":   withConnections(contractRefusal("too-new", "gone")),
	})
	session := h.connect(t, nil)
	_, data := connectionsOf(t, session, map[string]any{"plugin": "borrower"})
	assert.Equal(t, []notRunningPlugin{{Plugin: "borrower", Why: "waits for another plugin that does not fit this Omniview"}}, notRunningOf(t, data))

	publishPolicy(h.relay, func(c *Config) { c.PluginEnabled["lender"] = false })
	_, data = connectionsOf(t, session, nil)
	assert.Equal(t, []notRunningPlugin{
		{Plugin: "borrower", Why: "cannot start in this Omniview"},
		{Plugin: "orphan", Why: "cannot start in this Omniview"},
	}, notRunningOf(t, data))
	assert.NotContains(t, data, "another plugin")
}

// The list says twenty at most, how many it left out of those that the agent may hear of, and nothing of an id that
// cannot be shown as it is.
func TestTheListOfStoppedPluginsIsBounded(t *testing.T) {
	held := map[string]plugintypes.Held{
		"Not An Id": withConnections(contractRefusal("too-new", "")), "page-only": pageOnly(contractRefusal("too-new", "")),
	}
	for i := range 30 {
		held[fmt.Sprintf("plugin-%02d", i)] = withConnections(contractRefusal("too-new", ""))
	}
	h := stopped(t, held)
	_, data := connectionsOf(t, h.connect(t, nil), nil)
	said := notRunningOf(t, data)
	require.Len(t, said, maxNotRunning)
	assert.Equal(t, "plugin-00", said[0].Plugin)
	assert.Equal(t, "plugin-19", said[19].Plugin)
	assert.Contains(t, data, `"notRunningOmitted":10`)
}

// What the list of stopped plugins takes of a reply is never taken from the connections: at any size the reply holds as
// many of them in full as it would without it, and refuses them in no case in which it would not.
func TestTheStoppedPluginsTakeNoRoomFromTheConnections(t *testing.T) {
	rows := make([]catalogConnection, 40)
	for i := range rows {
		rows[i] = catalogConnection{
			ID: fmt.Sprintf("connection-%03d", i), Plugin: "fixture-plugin", Name: "Connection " + strconv.Itoa(i), State: stateConnected,
			Allowed: []string{"read", "write", "action", "telemetry", "connection-action"},
		}
	}
	held := stoppedList{said: make([]notRunningPlugin, maxNotRunning), omitted: 3}
	for i := range held.said {
		held.said[i] = notRunningPlugin{Plugin: fmt.Sprintf("stopped-%02d", i), Why: whyNeedsNewer}
	}
	answered := func(size int, list stoppedList) (bool, int, string) {
		frame := newReplyFrame(context.Background(), "omniview", kindConnections, "")
		frame.size, frame.identifies, frame.textOnly = size, connectionIdentifier, true
		result, err := connectionsReply(frame, rows, list, 0, "")
		require.NoError(t, err)
		require.LessOrEqual(t, len(wireTextOf(t, result)), size)
		text := blockText(t, result.Content[0])
		return strings.Contains(text, askRaiseSize), strings.Count(text, `"allowed"`), text
	}
	said, counted := 0, 0
	for size := agentout.MinPersonBytes / 2; size <= 3*agentout.MinPersonBytes; size += 113 {
		refusedWithout, fullWithout, _ := answered(size, stoppedList{})
		refused, full, text := answered(size, held)
		require.Equal(t, refusedWithout, refused, "size %d", size)
		require.Equal(t, fullWithout, full, "size %d", size)
		switch {
		case strings.Contains(text, `"stopped-00"`):
			said++
		case strings.Contains(text, `"notRunningOmitted":23`):
			counted++
		}
	}
	assert.Positive(t, said, "the list is given where there is room for it")
	assert.Positive(t, counted, "how many there are is given where there is no room for the list")
}
