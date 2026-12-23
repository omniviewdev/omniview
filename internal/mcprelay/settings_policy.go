package mcprelay

import (
	"errors"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
)

// An inherited override lies between its explicitly restrictive and permissive
// values. Granting a future exception merits consent even when the current
// preset or an undiscovered tool would not use it yet.
func overrideWidens(before, after *bool, permissive bool) bool {
	switch {
	case before == nil:
		return after != nil && *after == permissive
	case after == nil:
		return *before != permissive
	default:
		return *before != permissive && *after == permissive
	}
}

func overrideSetting(value *bool, yes, no string) string {
	if value == nil {
		return "inherit"
	}
	if *value {
		return yes
	}
	return no
}

func currentPreset(cfg *Config, scope Scope) string {
	if scope.global() {
		return cfg.Global.Preset
	}
	if preset := cfg.scopedPolicy(scope).Preset; preset != "" {
		return preset
	}
	return "inherit global policy"
}

func accessLabel(access string) string {
	if access == actions.AccessInherit {
		return "inherit default access"
	}
	return access
}

func scopedToolOverride(cfg *Config, scope Scope, name string) ToolOverride {
	if scope.global() {
		return cfg.Global.ToolOverrides[name]
	}
	return cfg.scopedPolicy(scope).ToolOverrides[name]
}

type settingsToolPolicy struct {
	cfg        *Config
	connection Policy
}

func toolPolicyForSettings(cfg *Config, scope Scope) settingsToolPolicy {
	return settingsToolPolicy{cfg: cfg, connection: cfg.scopedPolicy(scope).Policy}
}

func (p settingsToolPolicy) enables(name string, other, trustedRead bool) bool {
	tool := actions.AgentToolPolicy{Name: name, Class: actions.AgentHostTool, ReadOnlyHint: trustedRead}
	global, connection := p.cfg.Global.toolScope(name), p.connection.toolScope(name)
	if other {
		// The unlisted representative matches no user preset or override.
		global.EnabledOverride, connection.EnabledOverride = nil, nil
		return tool.Enabled(global, connection, noPresetTools)
	}
	return tool.Enabled(global, connection, p.cfg.presetTools)
}

func noPresetTools(string) []string { return nil }

func (p settingsToolPolicy) specialNames(into map[string]struct{}) {
	for _, scope := range [...]Policy{p.cfg.Global, p.connection} {
		for name, override := range scope.ToolOverrides {
			if override.Enabled != nil {
				into[name] = struct{}{}
			}
		}
		for _, name := range p.cfg.presetTools(scope.Preset) {
			into[name] = struct{}{}
		}
	}
}

// Evaluate both classes and every named exception. Comparing only catalog
// rows would miss absent tools and the future authority of a saved name.
func presetWidens(before, after *Config, scope Scope) bool {
	// Leaving "none" can open graph reach even when a resource-read exception
	// already enabled the same tools in the old preset.
	if after.GraphReads && before.effectivePreset(scope) == actions.PresetNone && after.effectivePreset(scope) != actions.PresetNone {
		return true
	}
	old, next := toolPolicyForSettings(before, scope), toolPolicyForSettings(after, scope)
	if nameWidens(old, next, "", true) {
		return true
	}
	names := map[string]struct{}{}
	old.specialNames(names)
	next.specialNames(names)
	for name := range names {
		if nameWidens(old, next, name, false) {
			return true
		}
	}
	return false
}

// Inheritance can remove a standing local restriction even when current global
// policy also denies the same tools. Do not treat that as a restrictive edit.
func inheritanceRemovesRestriction(before *Config, scope Scope, name string) bool {
	if scope.global() || name != "" {
		return false
	}
	old := before.scopedPolicy(scope)
	if old.Preset != "" && old.Preset != actions.PresetAll {
		return true
	}
	for _, override := range old.ToolOverrides {
		if override.Enabled != nil && !*override.Enabled {
			return true
		}
	}
	return false
}

func nameWidens(old, next settingsToolPolicy, name string, other bool) bool {
	return (!old.enables(name, other, false) && next.enables(name, other, false)) ||
		(!old.enables(name, other, true) && next.enables(name, other, true))
}

func presetConnections(cfg *Config, name string) []string {
	var scopes []string
	_ = cfg.eachConnectionPolicy(func(scope Scope, policy ConnectionPolicy) error {
		if policy.Preset == name {
			scopes = append(scopes, scope.String())
		}
		return nil
	})
	slices.Sort(scopes)
	return scopes
}

func savedPresetWidens(before, after *Config, name string) bool {
	if presetWidens(before, after, globalPolicyScope()) {
		return true
	}
	// Saving applies the preset globally and can also replace a definition still used by a connection's explicit preset: a
	// connection of a plugin's own, or one that it borrows.
	return errors.Is(before.eachConnectionPolicy(func(scope Scope, policy ConnectionPolicy) error {
		if policy.Preset == name && presetWidens(before, after, scope) {
			return errPresetWidens
		}
		return nil
	}), errPresetWidens)
}

// errPresetWidens ends the walk of savedPresetWidens at the first scope that the save widens.
var errPresetWidens = errors.New("the preset widens a connection")
