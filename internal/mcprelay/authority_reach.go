package mcprelay

import "github.com/omniviewdev/omniview/backend/pkg/access"

// The relay's authority says to the access policy which connections an agent may read.
var _ access.AgentPolicy = (*Authority)(nil)

// Reads says whether the relay's policy lets an agent read a connection: the plugin switch is on and the connection is
// allowed. They are the two checks Authorize makes when a call that is bound to no tool gets a connection, answered on
// the policy as it stands now.
func (a *Authority) Reads(plugin, connection string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cfg.PluginOn(plugin) && a.cfg.ConnectionAccess(plugin, connection)
}
