package mcprelay

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/plugin-sdk/pkg/ident"
)

// What the person is told of the saved rules that restrict a connection beside its own (id_view.go). It is said to their own
// window alone: the reply of an agent's tool names no former id.

// The reasons of ConnectionPolicyView.InheritedReason: the rules are of ids the connection had, or of ids that match no
// listed connection.
const (
	inheritedFormer    = "former"
	inheritedUnmatched = "unmatched"
)

// inheritedRules are the saved rules of other ids that restrict a connection, each id cut for display: all of them, those
// that keep agents out and those that match no listed connection. blockSaved and noneSaved are not among them: ids under
// which the app saved the person's own block, and preset none, of this connection (closedRows).
type inheritedRules struct {
	from       []string
	blockedBy  []string
	unmatched  []string
	blockSaved []string
	noneSaved  []string
}

// reason is inheritedUnmatched when no rule is of an id that the connection had.
func (r inheritedRules) reason() string {
	switch {
	case len(r.from) == 0:
		return ""
	case len(r.unmatched) == len(r.from):
		return inheritedUnmatched
	default:
		return inheritedFormer
	}
}

// inheritedRules are those that the connection's own row does not lift. A connection that a plugin borrows inherits none.
func (c *Config) inheritedRules(scope Scope) inheritedRules {
	out := inheritedRules{from: []string{}, blockedBy: []string{}, unmatched: []string{}, blockSaved: []string{}, noneSaved: []string{}}
	if scope.OwnerID != "" {
		return out
	}
	own := c.scopedPolicy(scope)
	claimed := c.ids[scope.PluginID][scope.ConnectionID].former
	rows := c.Connections[scope.PluginID]
	ids := make([]string, 0, len(rows))
	for id := range rows {
		if c.ids.standsFor(scope.PluginID, id, scope.ConnectionID) {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	for _, id := range ids {
		shown := boundedID(id)
		row := out.withoutOwn(own.answeredFor(id, rows[id]), own, scope.ConnectionID, shown)
		former := slices.Contains(claimed, id)
		// An allowance lifts the block of an id that matches nothing, and of a former id blocked when it was given.
		blocks := row.Access == actions.AccessBlocked &&
			(own.Access != actions.AccessAllowed || (former && !slices.Contains(own.AllowedOver, id)))
		if !blocks && !restrictsTools(row, own) {
			continue
		}
		out.from = append(out.from, shown)
		if blocks {
			out.blockedBy = append(out.blockedBy, shown)
		}
		if !former {
			out.unmatched = append(out.unmatched, shown)
		}
	}
	return out
}

// withoutOwn is row, saved under the id shown, less what the app saved there of the person's own block and preset none of
// connection (own), which it notes apart.
func (r *inheritedRules) withoutOwn(row, own ConnectionPolicy, connection, shown string) ConnectionPolicy {
	if own.Access == actions.AccessBlocked && row.Access == actions.AccessBlocked && row.BlockedFrom == connection {
		r.blockSaved = append(r.blockSaved, shown)
		row.Access = actions.AccessInherit
	}
	if own.Preset == actions.PresetNone && row.Preset == actions.PresetNone && row.NoneFrom == connection {
		r.noneSaved = append(r.noneSaved, shown)
		row.Preset = ""
	}
	return row
}

// restrictsTools says whether a preset or an override of the inherited row takes something that own does not decide itself. An
// own preset None under an inherited one decides nothing that the rule does not.
func restrictsTools(row, own ConnectionPolicy) bool {
	if row.Preset != "" && row.Preset != actions.PresetAll &&
		(own.Preset == "" || (own.Preset == actions.PresetNone && row.Preset == actions.PresetNone)) {
		return true
	}
	for name, override := range row.ToolOverrides {
		decided := own.ToolOverrides[name]
		if override.Enabled != nil && !*override.Enabled && own.Preset == "" && decided.Enabled == nil {
			return true
		}
		if override.Confirm != nil && *override.Confirm && decided.Confirm == nil {
			return true
		}
	}
	return false
}

// inheritedNone says whether a saved rule of another id keeps the connection of scope at the preset None. What the app saved
// of the person's own choice is not another's.
func (c *Config) inheritedNone(scope Scope) bool {
	own := c.scopedPolicy(scope).Preset
	return (own == "" || own == actions.PresetNone) && c.anyInherited(scope, func(row ConnectionPolicy) bool {
		return row.Preset == actions.PresetNone && (own != actions.PresetNone || row.NoneFrom != scope.ConnectionID)
	})
}

// describeAccess is the access in force for the connection of scope, as a question to the person says it.
func describeAccess(cfg *Config, scope Scope) string {
	saved := cfg.scopedPolicy(scope).Access
	if scope.OwnerID != "" {
		return accessLabel(saved)
	}
	if blockedBy := cfg.inheritedRules(scope).blockedBy; len(blockedBy) > 0 {
		quoted := make([]string, len(blockedBy))
		for i, id := range blockedBy {
			quoted[i] = strconv.Quote(id)
		}
		rule := "rule"
		if len(blockedBy) > 1 {
			rule = "rules"
		}
		return "blocked by the " + rule + " saved for " + strings.Join(quoted, ", ")
	}
	if saved != actions.AccessInherit {
		return saved
	}
	byDefault := actions.AccessAllowed
	if cfg.BlockConnectionsByDefault {
		byDefault = actions.AccessBlocked
	}
	return accessLabel(saved) + " (" + byDefault + ")"
}

// connectionView is the row of scope as any caller of the policy list gets it, with plugins named by name.
func (c *Config) connectionView(scope Scope, connectionName string, name func(pluginID string) string) ConnectionPolicyView {
	policy := c.scopedPolicy(scope)
	view := ConnectionPolicyView{
		PluginID: scope.PluginID, PluginName: name(scope.PluginID), OwnerID: scope.OwnerID, OwnerName: "",
		ConnectionID: scope.ConnectionID, ConnectionName: connectionName, Access: policy.Access,
		EffectiveAccess: c.connectionAllowed(scope), Preset: policy.Preset, EffectivePreset: c.effectivePreset(scope),
		Reach: ReachNever, ChangingTools: 0, Tools: []ReachTool{},
		InheritedFrom: []string{}, InheritedReason: "", BlockAlsoBlocks: []string{},
		BlockedFrom: "", NoneFrom: "", BlockedFromClaimed: false, NoneFromClaimed: false, ReasonsTold: false,
		InheritedNone: false, AnyTool: false, ServerOff: !c.Enabled, PluginOff: !c.PluginOn(scope.PluginID),
		OwnerOff: scope.OwnerID != "" && !c.PluginOn(scope.OwnerID), TakenFromEarlier: c.fromEarlier,
		InheritedBlockedBy: []string{}, InheritedUnmatched: []string{}, BlockSavedFor: []string{}, NoneSavedFor: []string{}, Gone: false,
	}
	if scope.OwnerID != "" {
		view.OwnerName = name(scope.OwnerID)
	}
	return view
}

// unread says that the view does not hold the connection yet, of a plugin that has saved rows it could inherit.
func (c *Config) unread(pluginID, connectionID string) bool {
	_, held := c.ids[pluginID][connectionID]
	return !held && len(c.Connections[pluginID]) > 0
}

// anyTool says whether some tool of the catalog is turned on for the connection of scope, whatever its access.
func (c *Config) anyTool(scope Scope, catalog []ToolInfo) bool {
	return slices.ContainsFunc(catalog, func(t ToolInfo) bool {
		return t.PluginID == scope.PluginID && t.Scope == ScopeConnection && t.ConnectionOwner == scope.OwnerID && c.toolAllowed(t) &&
			c.enabledIn(scope, t.agentPolicy(), c.globalScope(t), c.presetToolsOf(t), true)
	})
}

// goneRules are the saved rules that restrict something and that nothing listed answers for: the plugins' own rows whose
// connection is gone, and, of a plugin that is not installed, every row, every loan from or to it and its rule for the tools
// that run on no connection. The host's own tools are never gone.
func (c *Config) goneRules(installed func(pluginID string) bool) []Scope {
	gone := func(pluginID string) bool { return !ident.ReservedPluginID(pluginID) && !installed(pluginID) }
	out := c.goneLoans(gone)
	for pluginID, rows := range c.Connections {
		uninstalled := gone(pluginID)
		for id, row := range rows {
			saved := row.Access != actions.AccessInherit || row.Preset != "" || len(row.ToolOverrides) > 0
			if saved && (uninstalled || c.ids.gone(pluginID, id)) {
				out = append(out, Scope{PluginID: pluginID, OwnerID: "", ConnectionID: id})
			}
		}
	}
	for pluginID := range c.PluginReach {
		if gone(pluginID) {
			out = append(out, Scope{PluginID: pluginID, OwnerID: "", ConnectionID: ""})
		}
	}
	for pluginID := range c.PluginEnabled {
		if _, chosen := c.PluginReach[pluginID]; !chosen && !c.PluginOn(pluginID) && gone(pluginID) {
			out = append(out, Scope{PluginID: pluginID, OwnerID: "", ConnectionID: ""})
		}
	}
	return out
}

// goneLoans are the saved rows that restrict a loan from or to a plugin that is gone.
func (c *Config) goneLoans(gone func(pluginID string) bool) []Scope {
	var out []Scope
	for consumer, owners := range c.BorrowedConnections {
		for owner, rows := range owners {
			if !gone(consumer) && !gone(owner) {
				continue
			}
			for id, row := range rows {
				if row.Access == actions.AccessBlocked || row.Preset != "" || len(row.ToolOverrides) > 0 {
					out = append(out, Scope{PluginID: consumer, OwnerID: owner, ConnectionID: id})
				}
			}
		}
	}
	return out
}

// tellSavedRules puts on the view of a plugin's own connection what the person is told of the saved rules on and beside its
// row.
func (c *Config) tellSavedRules(view *ConnectionPolicyView, scope Scope) {
	policy := c.scopedPolicy(scope)
	view.BlockedFrom, view.NoneFrom = boundedID(policy.BlockedFrom), boundedID(policy.NoneFrom)
	claimed := c.ids[scope.PluginID][scope.ConnectionID].former
	view.BlockedFromClaimed = slices.Contains(claimed, policy.BlockedFrom)
	view.NoneFromClaimed = slices.Contains(claimed, policy.NoneFrom)
	view.InheritedNone = c.inheritedNone(scope)
	if view.Gone {
		return
	}
	rules := c.inheritedRules(scope)
	view.InheritedFrom, view.InheritedReason = rules.from, rules.reason()
	view.InheritedBlockedBy, view.InheritedUnmatched = rules.blockedBy, rules.unmatched
	view.BlockSavedFor, view.NoneSavedFor = rules.blockSaved, rules.noneSaved
	// Only what its plugin states is written under the former ids (closedRows).
	if !c.ids[scope.PluginID][scope.ConnectionID].stated {
		return
	}
	for _, former := range c.ids.writable(scope.PluginID, scope.ConnectionID) {
		view.BlockAlsoBlocks = append(view.BlockAlsoBlocks, boundedID(former))
	}
}

// ruleDetails is what a saved row holds, as the question to remove it lists it.
func ruleDetails(rule ConnectionPolicy) map[string]string {
	details := map[string]string{}
	if rule.Access != actions.AccessInherit {
		details[settingsBeforeKey] = rule.Access
	}
	if rule.Preset != "" {
		details[settingsPresetKey] = rule.Preset
	}
	tools := map[string][]string{}
	for name, override := range rule.ToolOverrides {
		if override.Enabled != nil {
			kind := "tools turned off"
			if *override.Enabled {
				kind = "tools turned on"
			}
			tools[kind] = append(tools[kind], name)
		}
		if override.Confirm != nil {
			kind := "tools that need not ask"
			if *override.Confirm {
				kind = "tools that ask first"
			}
			tools[kind] = append(tools[kind], name)
		}
	}
	for kind, names := range tools {
		slices.Sort(names)
		details[kind] = strings.Join(names, ", ")
	}
	return details
}

// gone says that no listed connection of the plugin has or claims id, of a plugin that lists some: a list that failed is
// empty, and calls no rule gone.
func (v idView) gone(pluginID, id string) bool {
	ids := v[pluginID]
	if _, listed := ids[id]; listed || len(ids) == 0 {
		return false
	}
	for _, connection := range ids {
		if slices.Contains(connection.former, id) {
			return false
		}
	}
	return true
}

// errRuleInUse refuses to remove the rule of an id that a listed connection has or claims: it is that connection's to decide.
var errRuleInUse = errors.New("the rule is of a connection that is listed, or that a listed connection was: it cannot be removed")

// settingsLockedRecheckKey carries a check that an approved settings change runs under the relay's lock, before it is saved.
type settingsLockedRecheckKey struct{}

// RemoveConnectionRule deletes the saved rule of a connection that is gone, or of a loan from or to a plugin that is. It
// can only take a restriction away, so it always asks.
func (s *ServiceWrapper) RemoveConnectionRule(ctx context.Context, scope Scope) error {
	pluginID, connectionID := scope.PluginID, scope.ConnectionID
	// A loan of a plugin that is gone is lent no more, so it is admitted as the plugin's connection: goneRules holds what
	// may be removed.
	ctx, label, err := s.admitConnectionEdit(ctx, "connection-rule-remove", Scope{PluginID: pluginID, OwnerID: "", ConnectionID: connectionID})
	if err != nil {
		return err
	}
	r := s.Relay
	switch {
	case scope.pluginWide():
		label = r.shownPluginName(pluginID) + " · No connection"
	case scope.OwnerID != "":
		label = r.shownPluginName(pluginID) + " · " + boundedID(connectionID) + " (lent by " + r.shownPluginName(scope.OwnerID) + ")"
	}
	// The connection can be listed again while the person decides: its rule is then kept.
	ctx = context.WithValue(ctx, settingsLockedRecheckKey{}, func() error {
		if !slices.Contains(r.cfg.goneRules(r.isInstalled), scope) {
			return errRuleInUse
		}
		return nil
	})
	err = s.updateSettings(ctx, func(before, next *Config) (access.Confirmation, error) {
		if !slices.Contains(before.goneRules(r.isInstalled), scope) {
			return settingsWithoutConfirmation(errRuleInUse)
		}
		r.forgetGone(next, pluginID, scope.OwnerID)
		if scope.pluginWide() {
			delete(next.PluginReach, pluginID)
			delete(next.PluginEnabled, pluginID)
			return settingsConfirmation("connection-rule-remove", "Remove a saved plugin rule",
				"Removes the saved rule of a plugin that is not installed. If it is installed again, it starts at the default.",
				"Remove rule", scope, map[string]string{settingsScopeKey: label}), nil
		}
		rule := before.scopedPolicy(scope)
		next.removeRule(scope, rule)
		details := ruleDetails(rule)
		details[settingsScopeKey] = label
		return settingsConfirmation("connection-rule-remove", "Remove a saved connection rule",
			"Removes the saved rule of a connection that is no longer listed. Agents may then do more, and connections that this rule restricted may be open to them again. "+
				"If the connection comes back, it has no saved rule: one on a disk that is not mounted looks gone too.",
			"Remove rule", scope, details), nil
	})
	if err == nil {
		r.builder.Request()
	}
	return err
}

// forgetGone takes from next what the rules give of those of the plugins that are not installed: what a removed rule
// held may be what kept one off, and nothing that an earlier version left allowed opens with it.
func (r *Relay) forgetGone(next *Config, plugins ...string) {
	for _, plugin := range plugins {
		if plugin != "" && !r.isInstalled(plugin) {
			next.forgetPlugin(plugin, r.readTools())
		}
	}
}

// removeRule deletes the saved row of a connection, or of a loan.
func (c *Config) removeRule(scope Scope, rule ConnectionPolicy) {
	if scope.OwnerID != "" {
		delete(c.BorrowedConnections[scope.PluginID][scope.OwnerID], scope.ConnectionID)
		return
	}
	delete(c.Connections[scope.PluginID], scope.ConnectionID)
	c.forgetNoneAnswered(scope.PluginID, scope.ConnectionID)
	if rule.Access == actions.AccessBlocked {
		c.forgetAllowedOver(scope.PluginID, scope.ConnectionID)
	}
}
