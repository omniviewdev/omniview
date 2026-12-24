package mcprelay

import (
	"maps"
	"reflect"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/plugin-sdk/pkg/ident"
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

// Presets and overrides can revoke a read even when connection access stays the same.
func sameGraphAccess(before, after Config) bool {
	if !before.GraphReads || !after.GraphReads {
		return before.GraphReads == after.GraphReads
	}
	return before.BlockConnectionsByDefault == after.BlockConnectionsByDefault &&
		maps.Equal(before.PluginEnabled, after.PluginEnabled) &&
		reflect.DeepEqual(before.Global, after.Global) &&
		reflect.DeepEqual(before.UserPresets, after.UserPresets) &&
		reflect.DeepEqual(before.Connections, after.Connections) &&
		reflect.DeepEqual(before.ids, after.ids)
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
// graph switch is on and the connection allows resource reads under the current policy.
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

// connectionReadableLocked is what a read of the graph needs of a connection: the graph switch and the resource reads.
func (a *Authority) connectionReadableLocked(plugin, connection string) bool {
	return a.cfg.GraphReads && a.cfg.readsGroup(plugin, connection, resourceReadGroup)
}

// readsGroup says whether an agent has a read group of the resource tools on a plugin's own connection. Reach, native
// admission and the gate of page context use this one effective policy, saved presets and overrides included. A "none"
// preset opts out even with a group exception.
func (c *Config) readsGroup(plugin, connection, group string) bool {
	preset := c.effectivePreset(Scope{PluginID: plugin, OwnerID: "", ConnectionID: connection})
	var read ToolInfo
	read.PluginID, read.MCPName = plugin, ident.MCPName(plugin, "resource_"+group)
	read.Group, read.ReadOnly = group, true
	return preset != actions.PresetNone && c.ConnectionEnabled(plugin, connection, read)
}
