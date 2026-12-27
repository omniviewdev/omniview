package mcprelay

import (
	"errors"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
)

// The tools of a plugin that run on no connection. They follow the default like a connection does, and the person makes one choice for all
// of them of a plugin (Config.PluginReach): under Never none is on, whatever else turns it on.

// pluginWide says whether the tool is a plugin's own that runs on no connection. The host's tools are not: they answer of the connections
// that are open, and the list of a plugin's connections names no other.
func (t ToolInfo) pluginWide() bool { return t.Scope != ScopeConnection && !t.Host && !t.BuiltIn }

// pluginWide says whether the scope is the tools of one plugin that run on no connection.
func (s Scope) pluginWide() bool { return s.PluginID != "" && s.OwnerID == "" && s.ConnectionID == "" }

// offered says whether agents get a tool that runs on no connection.
func (c *Config) offered(t ToolInfo) bool {
	if !t.pluginWide() {
		return c.GlobalEnabled(t)
	}
	reach, chosen := c.PluginReach[t.PluginID]
	if !chosen {
		return !c.BlockConnectionsByDefault && c.GlobalEnabled(t)
	}
	if single := c.globalScope(t).EnabledOverride; !c.toolAllowed(t) || single != nil && !*single {
		return false
	}
	return reach == ReachChange || reach == ReachRead && !t.canChange()
}

// pluginReachOf is reachOf for the tools of a plugin that run on no connection.
func (c *Config) pluginReachOf(plugin string, catalog []ToolInfo) (Reach, int) {
	switch reach, chosen := c.PluginReach[plugin]; {
	case chosen && (reach == ReachRead || reach == ReachChange):
		return reach, 0
	case chosen || c.BlockConnectionsByDefault:
		return ReachNever, 0
	case toolPolicyForSettings(c, globalPolicyScope()).enables("", true, false):
		return ReachChange, 0
	}
	reads, changing := false, 0
	for i := range catalog {
		switch tool := catalog[i]; {
		case tool.Status != StatusOK || tool.PluginID != plugin || !tool.pluginWide() || !c.offered(tool):
		case tool.canChange():
			changing++
		default:
			reads = true
		}
	}
	// As for a connection (reachOf): no tool on, and a default that reads none, is Never.
	if !reads && changing == 0 && !toolPolicyForSettings(c, globalPolicyScope()).enables("", true, true) {
		return ReachNever, 0
	}
	return ReachRead, changing
}

func (c *Config) setPluginReach(plugin string, reach Reach) error {
	switch reach {
	case ReachNever, ReachRead, ReachChange:
		if c.PluginReach == nil {
			c.PluginReach = map[string]Reach{}
		}
		c.PluginReach[plugin] = reach
	case ReachDefault:
		delete(c.PluginReach, plugin)
	default:
		return errNoReach
	}
	return nil
}

// pluginReachOpens says whether next gives agents more of the tools of a plugin that run on no connection.
func pluginReachOpens(before, next *Config, plugin string, catalog []ToolInfo) bool {
	order := []Reach{ReachNever, ReachRead, ReachChange}
	was, _ := before.pluginReachOf(plugin, catalog)
	if reach, _ := next.pluginReachOf(plugin, catalog); slices.Index(order, reach) > slices.Index(order, was) {
		return true
	}
	for i := range catalog {
		if tool := catalog[i]; tool.PluginID == plugin && tool.pluginWide() && next.offered(tool) && !before.offered(tool) {
			return true
		}
	}
	return false
}

// pluginWideScopes are the plugins with tools that run on no connection.
func pluginWideScopes(catalog []ToolInfo) []Scope {
	var out []Scope
	seen := map[string]bool{}
	for i := range catalog {
		if tool := catalog[i]; tool.Status == StatusOK && tool.pluginWide() && !seen[tool.PluginID] {
			seen[tool.PluginID] = true
			out = append(out, Scope{PluginID: tool.PluginID, OwnerID: "", ConnectionID: ""})
		}
	}
	return out
}

// pluginWideView is the row of the tools of a plugin that run on no connection. It has no connection's name or id.
func (c *Config) pluginWideView(scope Scope, name func(pluginID string) string) ConnectionPolicyView {
	view := c.connectionView(scope, "", name)
	view.Access, view.Preset, view.EffectivePreset = actions.AccessInherit, "", actions.PresetReadOnly
	if reach, chosen := c.PluginReach[scope.PluginID]; chosen {
		view.Access = actions.AccessAllowed
		if reach == ReachNever {
			view.Access = actions.AccessBlocked
		}
	}
	return view
}

// keepsOff says whether the choice for the tools of a plugin that run on no connection keeps the tool of this name off, whatever is
// saved for it alone.
func (c *Config) keepsOff(name string, catalog []ToolInfo) bool {
	return slices.ContainsFunc(catalog, func(t ToolInfo) bool {
		reach, chosen := c.PluginReach[t.PluginID]
		return chosen && t.Status == StatusOK && t.MCPName == name && t.pluginWide() && reach != ReachChange && (reach != ReachRead || t.canChange())
	})
}

var (
	errNoPluginTools = errors.New("the plugin has no tools that run without a connection")
	errKeptOff       = errors.New("the tool stays off: choose Change for the tools of the plugin without a connection")
)
