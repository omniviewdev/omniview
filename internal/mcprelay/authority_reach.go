package mcprelay

import (
	"maps"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/access"
)

// The relay's authority says to the access policy which connections the session of an agent may read.
var _ access.AgentPolicy = (*Authority)(nil)
var _ access.AgentChanges = (*Authority)(nil)

// ObserveAgents subscribes a registry to changes in the relay's connection rules and session ends.
func (a *Authority) ObserveAgents(observer access.AgentObserver) func() {
	a.mu.Lock()
	if a.observers == nil {
		a.observers = make(map[access.AgentObserver]struct{})
	}
	a.observers[observer] = struct{}{}
	a.mu.Unlock()
	return func() {
		a.mu.Lock()
		delete(a.observers, observer)
		a.mu.Unlock()
	}
}

// The registry may ask Reads under its own lock. Always release the authority lock before
// invalidating watches, and finish invalidation before returning to the caller that revoked access.
func (a *Authority) unlockAndNotify(changed []string) {
	if len(changed) == 0 || len(a.observers) == 0 {
		a.mu.Unlock()
		return
	}
	observers := slices.Collect(maps.Keys(a.observers))
	a.mu.Unlock()
	for _, session := range changed {
		for _, observer := range observers {
			observer.AgentReachChanged(session)
		}
	}
}

// A change of a tool preset or confirmation rule alone does not change graph reach.
func sameGraphAccess(before, after Config) bool {
	return before.BlockConnectionsByDefault == after.BlockConnectionsByDefault &&
		maps.Equal(before.PluginEnabled, after.PluginEnabled) &&
		maps.EqualFunc(before.Connections, after.Connections, func(a, b map[string]ConnectionPolicy) bool {
			return maps.EqualFunc(a, b, func(x, y ConnectionPolicy) bool { return x.Access == y.Access })
		})
}

// SessionCurrent reports whether the relay still holds this session, including for operations that name no connection.
func (a *Authority) SessionCurrent(session string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.sessionCurrentLocked(session)
}

func (a *Authority) sessionCurrentLocked(session string) bool {
	held := a.sessionIDs[session]
	return a.cfg.Enabled && held != nil && held.epoch == a.epoch && held.ctx.Err() == nil
}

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
	return a.sessionCurrentLocked(session) && a.connectionReadableLocked(plugin, connection)
}

// connectionReadableLocked says whether the settings let an agent read a connection: the plugin's switch is on and the connection's access is allowed. It is the one place the two facts are
// read together, for the session's reach ([Authority.Reads]) and for what the boundary admits of a host tool that reads through a service of the host.
func (a *Authority) connectionReadableLocked(plugin, connection string) bool {
	return a.cfg.PluginOn(plugin) && a.cfg.ConnectionAccess(plugin, connection)
}
