package mcprelay

import (
	"context"
	"maps"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
)

// What a person decided about a connection is saved under its id, and a plugin may list the same connection under another id
// after an update. So a saved row can restrict a connection that it is not saved under (standsFor). An inherited row only takes
// away, and what the person sets on a connection itself wins over it (policy.go). No row is moved or removed.
//
// A plugin that states the former ids of its connections says which rows are a connection's: those of the ids it had, also one
// that is listed now, since inheriting only takes away. What is closed of such a connection is also written under its own id,
// and, where it alone claims a former id that is not listed, under that one (closedRows), so that a block holds when the claim
// goes and for a host that knows nothing of former ids. Nothing else is ever written to a former id: a connection can drop out
// of the list for a moment while another claims its id. Of a plugin that states none, the host cannot tell a new id from a new
// connection, so a saved row of an id that is not listed restricts every listed connection of the plugin. A connection that is
// not listed is restricted by every other saved row of its plugin.

// listedID is a listed connection as the view holds it.
type listedID struct {
	// stated says that former holds every id the connection had; added that the host's profiles list it, not its plugin.
	stated, added bool
	former        []string
	// others are the ids that the listed connections claim, held for a connection that a person added: a row of one is the
	// claimer's, not an unmatched one.
	others map[string]bool
}

// idView is the connections that each plugin lists, as the relay last read them. It is never saved, and never changed: the
// next read replaces it whole. A nil view lists none, as before the first read.
type idView map[string]map[string]listedID

func viewOf(listed map[string][]resource.ConnectionIdentity) idView {
	view := make(idView, len(listed))
	for pluginID, connections := range listed {
		ids := make(map[string]listedID, len(connections))
		claimed := map[string]bool{}
		for _, connection := range connections {
			for _, old := range connection.FormerIDs {
				claimed[old] = true
			}
		}
		for _, connection := range connections {
			held := listedID{stated: connection.Stated, added: connection.Added, former: connection.FormerIDs, others: nil}
			if connection.Manual {
				held.others = claimed
			}
			ids[connection.ID] = held
		}
		view[pluginID] = ids
	}
	return view
}

// standsFor says whether the row saved under row restricts connection of pluginID besides the connection's own row. A
// connection that is not stated, because the plugin does not list it itself or cannot say now that it does, inherits the rows
// of the ids that are not listed, and those that it claims of the other connections of that kind. One that a person added
// inherits none that a listed connection claims.
func (v idView) standsFor(pluginID, row, connection string) bool {
	if row == connection {
		return false
	}
	asked, listed := v[pluginID][connection]
	holder, rowListed := v[pluginID][row]
	if listed && asked.stated {
		return slices.Contains(asked.former, row)
	}
	if asked.others[row] && !slices.Contains(asked.former, row) {
		return false
	}
	return !listed || !rowListed || (holder.added && slices.Contains(asked.former, row))
}

// writable are the former ids of connection under which what is closed of it is written too: those that it alone claims and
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
	own := c.Connections[scope.PluginID][scope.ConnectionID]
	for id, row := range c.Connections[scope.PluginID] {
		if c.ids.standsFor(scope.PluginID, id, scope.ConnectionID) && match(own.answeredFor(id, row)) {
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

// blockedBy says whether the row saved under old is a block that connection of pluginID inherits.
func (c *Config) blockedBy(pluginID, old, connection string) bool {
	return c.Connections[pluginID][old].Access == actions.AccessBlocked && c.ids.standsFor(pluginID, old, connection)
}

// blockedSince says whether a former id of the connection of scope is blocked that was not when the person allowed it: one
// that is not in allowedOver.
func (c *Config) blockedSince(scope Scope, allowedOver []string) bool {
	return slices.ContainsFunc(c.ids[scope.PluginID][scope.ConnectionID].former, func(old string) bool {
		return c.blockedBy(scope.PluginID, old, scope.ConnectionID) && !slices.Contains(allowedOver, old)
	})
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

// viewChangesAnswers says whether after answers otherwise than c for a connection that either lists: a row that restricts
// takes something from it, or gives something back, as to a connection that is listed for the first time.
func (c *Config) viewChangesAnswers(after *Config) bool {
	for pluginID, rows := range after.Connections {
		for _, listed := range []map[string]listedID{c.ids[pluginID], after.ids[pluginID]} {
			for connection := range listed {
				for row := range rows {
					if after.restrictedBy(pluginID, row, connection) != c.restrictedBy(pluginID, row, connection) {
						return true
					}
				}
			}
		}
	}
	return false
}

// closedRows are the rows to write so that a connection that is blocked, or has the preset none, stays so under every id it
// has: under its own id where it inherits that and sets nothing itself, and under the former ids that it alone claims. Only
// those two values are written, which nothing is narrower than, and only for the plugins that state former ids, whose claims
// are exact.
func (c *Config) closedRows() map[Scope]ConnectionPolicy {
	var rows map[Scope]ConnectionPolicy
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
			if listed.stated && len(listed.former) != 0 {
				c.closedUnder(Scope{PluginID: pluginID, OwnerID: "", ConnectionID: id}, put)
			}
		}
	}
	return rows
}

// closedUnder puts the rows of one stated connection that closedRows writes.
func (c *Config) closedUnder(scope Scope, put func(Scope, ConnectionPolicy)) {
	own, changed := c.closedByInheritance(scope)
	if changed {
		put(scope, own)
	}
	for _, old := range c.ids.writable(scope.PluginID, scope.ConnectionID) {
		to := Scope{PluginID: scope.PluginID, OwnerID: "", ConnectionID: old}
		if row, closed := c.connectionRow(to).closedAs(own, scope.ConnectionID); closed {
			put(to, row)
		}
	}
}

// closedByInheritance is the row of a listed connection with the block and the preset none that it inherits and sets nothing
// against, and whether that adds to it. A block made after the person allowed the connection is one it sets nothing against:
// the allowance goes, so that the block holds when the claim is gone.
func (c *Config) closedByInheritance(scope Scope) (ConnectionPolicy, bool) {
	own, changed := c.connectionRow(scope), false
	for _, old := range c.ids[scope.PluginID][scope.ConnectionID].former {
		row := own.answeredFor(old, c.Connections[scope.PluginID][old])
		later := own.Access == actions.AccessAllowed && !slices.Contains(own.AllowedOver, old)
		if row.Access == actions.AccessBlocked && (own.Access == actions.AccessInherit || later) {
			own.block(old)
			changed = true
		}
		if row.Preset == actions.PresetNone && own.Preset == "" {
			own.presetNone(old)
			changed = true
		}
	}
	return own, changed
}

// block is the app's block of a row for the rule of from.
func (p *ConnectionPolicy) block(from string) {
	p.Access, p.AllowedOver, p.BlockedFrom = actions.AccessBlocked, nil, from
}

// presetNone is the app's preset none on a row for the rule of from.
func (p *ConnectionPolicy) presetNone(from string) {
	p.Preset, p.NoneFrom = actions.PresetNone, from
}

// closedAs is p closed wherever other, the row of from, is, and whether that adds to it.
func (p ConnectionPolicy) closedAs(other ConnectionPolicy, from string) (ConnectionPolicy, bool) {
	changed := false
	if other.Access == actions.AccessBlocked && p.Access != actions.AccessBlocked {
		p.block(from)
		changed = true
	}
	if other.Preset == actions.PresetNone && p.Preset != actions.PresetNone {
		p.presetNone(from)
		changed = true
	}
	return p, changed
}

func (c *Config) putRows(rows map[Scope]ConnectionPolicy) {
	for scope, row := range rows {
		c.connectionPolicies(scope)[scope.ConnectionID] = row
	}
}

// takeView makes ids the view that the policy decides by, and keeps under every id what is closed (closedRows). It is no new
// revision of the policy for the calls that run: only those whose own answer it changes end (Authority.narrow), before
// anything is saved. A settings question is withdrawn only when rows were written, which its answer would otherwise save over.
// A save that fails leaves the rows in force in memory, which only restricts, and the relay owes the save until one succeeds.
// A plugin that lists nothing keeps the ids it listed last: while it restarts, its connections are not new ones that inherit
// the rows of each other. An id that was never listed inherits them as before.
func (r *Relay) takeView(ids idView) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for pluginID, last := range r.cfg.ids {
		if len(ids[pluginID]) == 0 && len(last) > 0 {
			ids[pluginID] = last
		}
	}
	next := r.cfg
	next.ids = ids
	rows := next.closedRows()
	if len(rows) > 0 {
		next = next.clone()
		next.putRows(rows)
		r.configRevision++
		if r.settingsCancel != nil {
			r.settingsCancel()
			r.settingsCtx, r.settingsCancel = nil, nil
		}
	}
	altered := len(rows) > 0 || r.cfg.viewAlters(ids)
	// The windows list connections and say which ids each claims: they read again when either changed, answers or not.
	news := altered || !r.cfg.ids.same(ids)
	r.cfg = next
	if altered {
		r.authority.narrow(next)
	} else {
		r.authority.relist(ids)
	}
	if news {
		// The watch of a subscription holds a bound read: one admitted before the view changed an answer is admitted again.
		r.projectProvidersLocked()
	}
	// Whatever is in force and could not be saved, the rows of this view or what a person took away, is saved now.
	if len(rows) > 0 || r.unsaved {
		if err := r.save(next); err != nil {
			r.unsaved = true
			r.log.Warnw(context.Background(), "mcp relay: could not save the rules kept for connections", "errorClass", telemetryutil.ErrorClass(err))
		}
	}
	if news {
		r.emit(EventConfigChanged, "")
	}
}

// same says that both views hold the same connections, with the same claims.
func (v idView) same(other idView) bool {
	return maps.EqualFunc(v, other, func(a, b map[string]listedID) bool {
		return maps.EqualFunc(a, b, func(x, y listedID) bool {
			return x.stated == y.stated && x.added == y.added && slices.Equal(x.former, y.former) && maps.Equal(x.others, y.others)
		})
	})
}

// relist takes a view that alters no answer of a connection that was listed (Relay.takeView).
func (a *Authority) relist(ids idView) {
	a.mu.Lock()
	defer a.mu.Unlock()
	before := a.cfg
	a.cfg.ids = ids
	a.countViewLocked(&before)
}

// countViewLocked makes a view that changes what a bound read answers, whichever way, another revision of the reads.
func (a *Authority) countViewLocked(before *Config) {
	if before.viewChangesAnswers(&a.cfg) {
		a.views++
	}
}

// narrow takes the policy of a new view of the connections. Unlike UpdatePolicy it is no new revision: it ends the calls whose
// own answer it takes something from, and tells the graph's watches.
func (a *Authority) narrow(next Config) {
	a.mu.Lock()
	before := a.cfg
	a.cfg = next.clone()
	a.countViewLocked(&before)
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
// on its connection, or must be confirmed and did not have to be. A read of a provider's content, the list of the connections
// and a tool that reads the graph or is the host's own may answer of any connection, so they end when any listed connection
// has lost something.
func (a *Authority) narrowedLocked(c *authorityCall, before *Config) bool {
	if c.read != nil {
		return before.narrowsAny(&a.cfg)
	}
	if !a.allowedLocked(c) {
		return true
	}
	// The list of the connections and a tool that reads the graph answer for every connection, and a host tool holds the
	// gate of the view it was admitted under (callGate), which may answer of any.
	if (c.tool.BuiltIn || c.tool.Host || len(c.tool.nativeOperations) > 0) && before.narrowsAny(&a.cfg) {
		return true
	}
	// What began, or has a person's yes, goes on also where it now asks, as under a rule that they save (carryLocked).
	if c.connection == "" || c.confirm || c.owed || c.begun || c.approved {
		return false
	}
	// A grouped tool asks before some of its operations only: the one that this call resolved decides.
	operation := c.tool
	if c.resolved != nil {
		operation = *c.resolved
	}
	return a.cfg.confirmOperation(c.tool.PluginID, c.connection, c.tool, operation)
}
