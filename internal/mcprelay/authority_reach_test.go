package mcprelay_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/internal/mcprelay"
)

// An agent reads the connections the relay's policy allows: the plugin's switch is on and the connection is allowed. The
// answer is the one the authority gives an agent's call to get a connection, which is what an agent could read before the
// graph asked it of the policy.
func TestAuthorityReachFollowsThePluginSwitchAndTheConnectionPolicy(t *testing.T) {
	authority := mcprelay.NewAuthority()
	t.Cleanup(authority.Retire)
	config := mcprelay.DefaultConfig("secret")
	config.Enabled = true
	authority.UpdatePolicy(config)
	boundary := invocation.NewBoundary(authority)
	ctx := authority.Authenticate(t.Context())
	connectionOf := func(plugin, connection string) invocation.Target {
		return invocation.Target{Provider: plugin, Connection: connection, ResourceType: "", Object: "", Action: "", Scope: nil}
	}
	blocked := mcprelay.ConnectionPolicy{Access: actions.AccessBlocked}
	allowed := mcprelay.ConnectionPolicy{Access: actions.AccessAllowed}

	for _, tc := range []struct {
		name   string
		change func(*mcprelay.Config)
		reads  map[[2]string]bool
	}{
		{"by default every plugin and connection", func(*mcprelay.Config) {}, map[[2]string]bool{
			{"p1", "a"}: true, {"p1", "b"}: true, {"p2", "a"}: true,
		}},
		{"a plugin that is switched off", func(c *mcprelay.Config) { c.PluginEnabled["p1"] = false }, map[[2]string]bool{
			{"p1", "a"}: false, {"p1", "b"}: false, {"p2", "a"}: true,
		}},
		{"a connection that is blocked", func(c *mcprelay.Config) {
			c.PluginEnabled["p1"] = true
			c.Connections["p1"] = map[string]mcprelay.ConnectionPolicy{"a": blocked}
		}, map[[2]string]bool{{"p1", "a"}: false, {"p1", "b"}: true, {"p2", "a"}: true}},
		{"every connection blocked by default, and one allowed", func(c *mcprelay.Config) {
			c.BlockConnectionsByDefault = true
			c.Connections["p1"] = map[string]mcprelay.ConnectionPolicy{"b": allowed}
		}, map[[2]string]bool{{"p1", "a"}: false, {"p1", "b"}: true, {"p2", "a"}: false}},
		{"an allowed connection of a plugin that is switched off", func(c *mcprelay.Config) {
			c.PluginEnabled["p1"] = false
		}, map[[2]string]bool{{"p1", "a"}: false, {"p1", "b"}: false, {"p2", "a"}: false}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.change(&config)
			authority.UpdatePolicy(config)

			for key, want := range tc.reads {
				require.Equal(t, want, authority.Reads(key[0], key[1]), "%v", key)
				_, err := boundary.Admit(ctx, "resource.GetConnection", connectionOf(key[0], key[1]))
				require.Equal(t, want, err == nil, "the authority allows an agent's call about %v exactly when the graph reads it", key)
			}
		})
	}
}

func TestAuthorityReachReadsThePolicyAsItStandsNow(t *testing.T) {
	authority := mcprelay.NewAuthority()
	config := mcprelay.DefaultConfig("secret")
	config.Enabled = true
	authority.UpdatePolicy(config)
	require.True(t, authority.Reads("p1", "a"))

	config.PluginEnabled["p1"] = false
	authority.UpdatePolicy(config)

	require.False(t, authority.Reads("p1", "a"), "a policy that changed is read at the next call, and nothing is kept")
	require.True(t, authority.Reads("p2", "a"))
}
