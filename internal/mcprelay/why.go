package mcprelay

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/actions"
)

// What the person is told of the saved rules that restrict a connection beside its own (id_view.go). It is said to their own
// window alone: the reply of an agent's tool names no former id.

// The reasons of ConnectionPolicyView.InheritedReason: the rules are of ids the connection had, or of ids that match no
// listed connection.
const (
	inheritedFormer    = "former"
	inheritedUnmatched = "unmatched"
)

// inheritedRules are the saved rules of other ids that restrict a connection: their ids, cut for display, why they do, and
// whether one of them keeps agents out.
type inheritedRules struct {
	from   []string
	reason string
	block  bool
}

// inheritedRules are those that the connection's own row does not lift. A connection that a plugin borrows inherits none.
func (c *Config) inheritedRules(scope Scope) inheritedRules {
	out := inheritedRules{from: []string{}, reason: "", block: false}
	if scope.OwnerID != "" {
		return out
	}
	own := c.scopedPolicy(scope)
	claimed := c.ids[scope.PluginID][scope.ConnectionID].former
	unmatched := false
	for id, row := range c.Connections[scope.PluginID] {
		if !c.ids.standsFor(scope.PluginID, id, scope.ConnectionID) {
			continue
		}
		former := slices.Contains(claimed, id)
		// An allowance lifts the block of an id that matches nothing, and of a former id blocked when it was given.
		blocks := row.Access == actions.AccessBlocked &&
			(own.Access != actions.AccessAllowed || (former && !slices.Contains(own.AllowedOver, id)))
		if !blocks && !restrictsTools(row, own) {
			continue
		}
		out.block = out.block || blocks
		unmatched = unmatched || !former
		out.from = append(out.from, id)
	}
	if len(out.from) == 0 {
		return out
	}
	slices.Sort(out.from)
	for i, id := range out.from {
		out.from[i] = boundedID(id)
	}
	out.reason = inheritedFormer
	if unmatched {
		out.reason = inheritedUnmatched
	}
	return out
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

// inheritedNone says whether a saved rule keeps the connection of scope at the preset None.
func (c *Config) inheritedNone(scope Scope) bool {
	own := c.scopedPolicy(scope).Preset
	return (own == "" || own == actions.PresetNone) &&
		c.anyInherited(scope, func(row ConnectionPolicy) bool { return row.Preset == actions.PresetNone })
}

// describeAccess is the access in force for the connection of scope, as a question to the person says it.
func describeAccess(cfg *Config, scope Scope) string {
	saved := cfg.scopedPolicy(scope).Access
	if scope.OwnerID != "" {
		return accessLabel(saved)
	}
	if rules := cfg.inheritedRules(scope); rules.block {
		quoted := make([]string, len(rules.from))
		for i, id := range rules.from {
			quoted[i] = strconv.Quote(id)
		}
		return "blocked by the rules saved for " + strings.Join(quoted, ", ")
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

// RemoveConnectionRule deletes the saved rule of a connection that is gone. It can only take a restriction away, so it always
// asks.
func (s *ServiceWrapper) RemoveConnectionRule(ctx context.Context, pluginID, connectionID string) error {
	scope := Scope{PluginID: pluginID, OwnerID: "", ConnectionID: connectionID}
	ctx, _, err := s.admitConnectionEdit(ctx, "connection-rule-remove", scope)
	if err != nil {
		return err
	}
	r := s.Relay
	// The connection can be listed again while the person decides: its rule is then kept.
	ctx = context.WithValue(ctx, settingsLockedRecheckKey{}, func() error {
		if !r.cfg.ids.gone(pluginID, connectionID) {
			return errRuleInUse
		}
		return nil
	})
	err = s.updateSettings(ctx, func(before, next *Config) (access.Confirmation, error) {
		if !before.ids.gone(pluginID, connectionID) || !before.hasRow(scope) {
			return settingsWithoutConfirmation(errRuleInUse)
		}
		rule := before.scopedPolicy(scope)
		delete(next.Connections[pluginID], connectionID)
		if rule.Access == actions.AccessBlocked {
			next.forgetAllowedOver(pluginID, connectionID)
		}
		return settingsConfirmation("connection-rule-remove", "Remove a saved connection rule",
			"The rule of a connection that is no longer listed is deleted. Agents lose every restriction that it puts on other connections.",
			"Remove rule", scope, map[string]string{settingsBeforeKey: accessLabel(rule.Access), settingsPresetKey: rule.Preset}), nil
	})
	if err == nil {
		r.builder.Request()
	}
	return err
}
