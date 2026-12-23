package mcprelay

import (
	"context"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
)

// What a person decided about a connection is saved under its id, and a plugin may list the same connection under another id
// after an update. So a saved row can restrict a connection that it is not saved under (standsFor). An inherited row only takes
// away, and what the person sets on a connection itself wins over it (policy.go). No row is moved or removed.
//
// A plugin that states the former ids of its connections says which rows are a connection's: those of the ids it had. What is
// closed of such a connection is also written under its own id, and, where it alone claims a former id, under that one
// (closedRows), so that a block holds when the claim goes and for a host that knows nothing of former ids. Of a plugin that
// states none, the host cannot tell a new id from a new connection, so a saved row of an id that is not listed restricts every
// listed connection of the plugin. A connection that is not listed is restricted by every other saved row of its plugin.

// listedID is a listed connection as the view holds it.
type listedID struct {
	// stated says that former holds every id the connection had; added that the host's profiles list it, not its plugin.
	stated, added bool
	former        []string
}

// idView is the connections that each plugin lists, as the relay last read them. It is never saved, and never changed: the
// next read replaces it whole. A nil view lists none, as before the first read.
type idView map[string]map[string]listedID

func viewOf(listed map[string][]resource.ConnectionIdentity) idView {
	view := make(idView, len(listed))
	for pluginID, connections := range listed {
		ids := make(map[string]listedID, len(connections))
		for _, connection := range connections {
			ids[connection.ID] = listedID{stated: connection.Stated, added: connection.Added, former: connection.FormerIDs}
		}
		view[pluginID] = ids
	}
	return view
}

// standsFor says whether the row saved under row restricts connection of pluginID besides the connection's own row. A claim is
// the plugin's word, so it never reaches the row of a connection that the plugin lists itself.
func (v idView) standsFor(pluginID, row, connection string) bool {
	if row == connection {
		return false
	}
	asked, listed := v[pluginID][connection]
	holder, rowListed := v[pluginID][row]
	if listed && asked.stated {
		return (!rowListed || holder.added) && slices.Contains(asked.former, row)
	}
	return !listed || !rowListed
}

// writable are the former ids of connection under which what is decided of it is written too: those that it alone claims and
// that no listed connection has.
func (v idView) writable(pluginID, connection string) []string {
	ids := v[pluginID]
	var former []string
	for _, old := range ids[connection].former {
		if _, listed := ids[old]; listed || old == "" {
			continue
		}
		claimers := 0
		for _, other := range ids {
			if slices.Contains(other.former, old) {
				claimers++
			}
		}
		if claimers == 1 {
			former = append(former, old)
		}
	}
	return former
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

// restrictedBy says whether the row saved under row takes anything from connection of pluginID by inheritance.
func (c *Config) restrictedBy(pluginID, row, connection string) bool {
	return c.Connections[pluginID][row].restricts() && c.ids.standsFor(pluginID, row, connection)
}

// narrowsAny says whether a row restricts a connection under after that was listed, and did not under c.
func (c *Config) narrowsAny(after *Config) bool {
	for pluginID, rows := range after.Connections {
		for connection := range c.ids[pluginID] {
			for row := range rows {
				if after.restrictedBy(pluginID, row, connection) && !c.restrictedBy(pluginID, row, connection) {
					return true
				}
			}
		}
	}
	return false
}

// closedRows are the rows to write so that a connection that is blocked, or has the preset none, stays so under every id it
// has: under its own id where it inherits that and sets nothing itself, and under the former ids that it alone claims. Only
// those two values are written, which nothing is narrower than, and only for the plugins that state former ids, whose claims
// are exact. former says that a row of a former id is among them, which restricts whatever else it stands for.
func (c *Config) closedRows() (map[Scope]ConnectionPolicy, bool) {
	var rows map[Scope]ConnectionPolicy
	former := false
	put := func(scope Scope, row ConnectionPolicy) {
		if rows == nil {
			rows = map[Scope]ConnectionPolicy{}
		}
		rows[scope] = row
	}
	for pluginID, connections := range c.ids {
		if len(c.Connections[pluginID]) == 0 {
			continue
		}
		for id, listed := range connections {
			if len(listed.former) == 0 {
				continue
			}
			scope := Scope{PluginID: pluginID, OwnerID: "", ConnectionID: id}
			own, changed := c.closedByInheritance(scope)
			if changed {
				put(scope, own)
			}
			for _, old := range c.ids.writable(pluginID, id) {
				to := Scope{PluginID: pluginID, OwnerID: "", ConnectionID: old}
				if row, closed := c.connectionRow(to).closedAs(own); closed {
					put(to, row)
					former = true
				}
			}
		}
	}
	return rows, former
}

// closedByInheritance is the row of a listed connection with the block and the preset none that it inherits and sets nothing
// against, and whether that adds to it.
func (c *Config) closedByInheritance(scope Scope) (ConnectionPolicy, bool) {
	own, changed := c.connectionRow(scope), false
	for _, old := range c.ids[scope.PluginID][scope.ConnectionID].former {
		if !c.ids.standsFor(scope.PluginID, old, scope.ConnectionID) {
			continue
		}
		row := c.Connections[scope.PluginID][old]
		if row.Access == actions.AccessBlocked && own.Access == actions.AccessInherit {
			own.Access, changed = actions.AccessBlocked, true
		}
		if row.Preset == actions.PresetNone && own.Preset == "" {
			own.Preset, changed = actions.PresetNone, true
		}
	}
	return own, changed
}

// closedAs is p closed wherever other is, and whether that adds to it.
func (p ConnectionPolicy) closedAs(other ConnectionPolicy) (ConnectionPolicy, bool) {
	changed := false
	if other.Access == actions.AccessBlocked && p.Access != actions.AccessBlocked {
		p.Access, changed = actions.AccessBlocked, true
	}
	if other.Preset == actions.PresetNone && p.Preset != actions.PresetNone {
		p.Preset, changed = actions.PresetNone, true
	}
	return p, changed
}

func (c *Config) putRows(rows map[Scope]ConnectionPolicy) {
	for scope, row := range rows {
		c.connectionPolicies(scope)[scope.ConnectionID] = row
	}
}

// takeView makes ids the view that the policy decides by, and keeps under every id what is closed (closedRows). It is no new
// revision of the policy for the calls that run: only those whose own answer it changes end (Authority.relist). A settings
// question is withdrawn only when rows were written, which its answer would otherwise save over. A save that fails leaves the
// rows in force in memory, which only restricts, and the relay owes the save until one succeeds.
func (r *Relay) takeView(ids idView) {
	r.mu.Lock()
	defer r.mu.Unlock()
	next := r.cfg
	next.ids = ids
	var rows map[Scope]ConnectionPolicy
	former := false
	if r.loaded {
		rows, former = next.closedRows()
	}
	if len(rows) > 0 {
		next = next.clone()
		next.putRows(rows)
		r.configRevision++
		if r.settingsCancel != nil {
			r.settingsCancel()
			r.settingsCtx, r.settingsCancel = nil, nil
		}
	}
	if len(rows) > 0 || r.viewUnsaved {
		err := r.save(next)
		r.viewUnsaved = err != nil
		if err != nil {
			r.log.Warnw(context.Background(), "mcp relay: could not save the rules kept for connections", "errorClass", telemetryutil.ErrorClass(err))
		}
	}
	altered := former || r.cfg.viewAlters(ids)
	r.cfg = next
	if len(rows) == 0 && !altered {
		r.authority.relist(ids)
		return
	}
	r.authority.narrow(next)
	r.emit(EventConfigChanged, "")
}

// relist takes a view that alters no answer (Relay.takeView).
func (a *Authority) relist(ids idView) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.cfg.ids = ids
}

// narrow takes the policy of a new view of the connections. Unlike UpdatePolicy it is no new revision: it ends the calls whose
// own answer it takes something from, and tells the graph's watches.
func (a *Authority) narrow(next Config) {
	a.mu.Lock()
	before := a.cfg
	a.cfg = next.clone()
	for _, call := range a.calls {
		if call.bound && a.narrowedLocked(call, &before) {
			call.cancel()
		}
	}
	var changed []string
	if len(a.observers) != 0 && !sameGraphAccess(before, a.cfg) {
		changed = []string{""}
	}
	a.unlockAndNotify(changed)
}

// narrowedLocked says whether the answer of the call c, admitted under before, is now another: its tool is no longer allowed
// on its connection, or must be confirmed and was admitted as one that need not be. A read of a provider's content, and a tool
// that reads the graph, may have read of any connection, so it ends when any listed connection has lost something.
func (a *Authority) narrowedLocked(c *authorityCall, before *Config) bool {
	if c.read != nil {
		return before.narrowsAny(&a.cfg)
	}
	if !a.allowedLocked(c) {
		return true
	}
	if len(c.tool.nativeOperations) > 0 && before.narrowsAny(&a.cfg) {
		return true
	}
	if c.connection == "" || c.confirm {
		return false
	}
	operation := c.tool
	if c.resolved != nil {
		operation = *c.resolved
	}
	return a.cfg.confirmOperation(c.tool.PluginID, c.connection, c.tool, operation)
}
