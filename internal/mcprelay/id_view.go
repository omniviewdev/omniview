package mcprelay

import "github.com/omniviewdev/omniview/backend/pkg/actions"

// What a person decided about a connection is saved under its id, and a plugin may list the same connection under another id
// after an update, which the host cannot tell from a new connection. So a saved row of an id that is not listed restricts every
// listed connection of its plugin, and a connection that is not listed is restricted by every other saved row of its plugin. An
// inherited row only takes away, and what the person sets on a connection itself wins over it (policy.go). No row is written,
// moved or removed for it: which rows stand for a connection is worked out at each decision.

// idView is the ids of the connections that each plugin lists, as the relay last read them. It is never saved, and never
// changed: the next read replaces it whole. A nil view lists none, as before the first read.
type idView map[string]map[string]bool

func viewOf(listed map[string][]string) idView {
	view := make(idView, len(listed))
	for pluginID, connections := range listed {
		ids := make(map[string]bool, len(connections))
		for _, id := range connections {
			ids[id] = true
		}
		view[pluginID] = ids
	}
	return view
}

// standsFor says whether the row saved under row restricts connection of pluginID besides the connection's own row. A row of a
// listed connection is that connection's alone, when the connection asked about is listed too.
func (v idView) standsFor(pluginID, row, connection string) bool {
	return row != connection && (!v[pluginID][row] || !v[pluginID][connection])
}

// anyInherited says whether match holds for a row that the connection of the scope inherits. A connection that a plugin borrows
// inherits none here: it is reached only on an allowance under its owner, and only while the owner's own connection is allowed.
func (c *Config) anyInherited(scope Scope, match func(ConnectionPolicy) bool) bool {
	if scope.OwnerID != "" {
		return false
	}
	for id, row := range c.Connections[scope.PluginID] {
		if c.ids.standsFor(scope.PluginID, id, scope.ConnectionID) && match(row) {
			return true
		}
	}
	return false
}

// restricts says whether a row that is inherited can take anything away: the other rows change no answer.
func (p ConnectionPolicy) restricts() bool {
	if p.Access == actions.AccessBlocked || (p.Preset != "" && p.Preset != actions.PresetAll) {
		return true
	}
	for _, override := range p.ToolOverrides {
		if (override.Enabled != nil && !*override.Enabled) || (override.Confirm != nil && *override.Confirm) {
			return true
		}
	}
	return false
}

// viewAlters says whether ids changes what the policy answers for a connection that is listed now: whether a row that restricts
// starts or stops standing for one. A connection that was not listed inherits every other row, and can only inherit fewer.
func (c *Config) viewAlters(ids idView) bool {
	for pluginID, rows := range c.Connections {
		for connection := range c.ids[pluginID] {
			for row, policy := range rows {
				if policy.restricts() && c.ids.standsFor(pluginID, row, connection) != ids.standsFor(pluginID, row, connection) {
					return true
				}
			}
		}
	}
	return false
}

// takeView makes ids the view that the policy decides by. One that alters no answer for a connection that was listed is taken
// as it is, so that a new connection ends no call and withdraws no question; any other is a new revision of the policy.
func (r *Relay) takeView(ids idView) {
	r.mu.Lock()
	defer r.mu.Unlock()
	next := r.cfg
	next.ids = ids
	if !r.cfg.viewAlters(ids) {
		r.cfg = next
		r.authority.relist(ids)
		return
	}
	r.adoptPolicyLocked(next)
	r.emit(EventConfigChanged, "")
}

// relist takes a view that alters no answer (Relay.takeView): it is no new revision, and ends no call.
func (a *Authority) relist(ids idView) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.cfg.ids = ids
}
