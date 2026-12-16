package mcprelay

import "github.com/omniviewdev/omniview/backend/pkg/access"

// The relay's authority says to the access policy which connections the session of an agent may read.
var _ access.AgentPolicy = (*Authority)(nil)

// Reads says whether the session of an agent may read a connection. It may when the relay is on, the session is one that this authority knows, of the current epoch and not ended, the
// plugin's switch is on and the connection's access is allowed: the facts the relay already uses to say which connections it names to an agent, answered on the settings as they stand now.
// A session that the authority does not know reads nothing: that holds for the receipt of a credential that opened no session, for a session that was closed, and for one that a change of the
// relay's token, port or switch, or the end of its credential, retired.
//
// It decides no more than that. Which connections the session reads of those it may, how much of each, and every other rule of what an agent reads are the access policy's, which asks this for one
// connection at a time, holding no lock of its own. It says the same of a connection that exists and of one that does not, so that it tells an agent nothing of what it may not read. It takes the
// authority's lock for the lookup and nothing else: it calls nothing of the access policy, the hub or a plugin.
func (a *Authority) Reads(session, plugin, connection string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	held := a.sessionIDs[session]
	if held == nil || held.epoch != a.epoch || held.ctx.Err() != nil {
		return false
	}
	return a.cfg.Enabled && a.cfg.PluginOn(plugin) && a.cfg.ConnectionAccess(plugin, connection)
}
