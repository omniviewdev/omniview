package mcprelay

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
)

// An uninstall takes from the saved rules what they give agents of the plugin: a plugin installed under the id again, which
// need not be the same, starts at the default. What refuses stays, and the page shows it while the plugin is not installed.

func (r *Relay) isInstalled(pluginID string) bool { return r.installed == nil || r.installed(pluginID) }

// forgetError is a change of an uninstall that could not be saved, which the host names as what it is (plugin.UninstallObserver).
type forgetError struct{ error }

func (forgetError) UninstallSubject() string { return "what agents were allowed to do with it" }

func (e forgetError) Unwrap() error { return e.error }

// OnPluginFirstInstall ends what the saved rules give agents of an ID under which a plugin is installed that was not: a
// plugin whose directory was removed by hand leaves its rules behind with nobody told (plugin.FirstInstallObserver).
func (r *Relay) OnPluginFirstInstall(ctx context.Context, pluginID string) error {
	return r.OnPluginUninstalled(ctx, pluginID)
}

// ensureLoaded reads the saved rules once: a host that finishes an uninstall while it starts needs them before Start does.
func (r *Relay) ensureLoaded() error {
	r.loading.Lock()
	defer r.loading.Unlock()
	r.mu.Lock()
	loaded := r.loaded
	r.mu.Unlock()
	if loaded {
		return nil
	}
	return r.loadConfig()
}

// OnPluginUninstalled ends what the saved rules give agents of a plugin that is gone (the host's UninstallObserver). It asks
// no one, being a narrowing, and fails where the change could not be saved, which has the host call it again.
func (r *Relay) OnPluginUninstalled(ctx context.Context, pluginID string) error {
	r.mu.Lock()
	// An uninstall that a restart interrupted is finished while the host starts, before the relay does.
	starting := !r.loaded
	r.mu.Unlock()
	if err := r.ensureLoaded(); err != nil {
		return forgetError{err}
	}
	r.mu.Lock()
	next := r.cfg.clone()
	// The view keeps the connections of a plugin that lists none; this one has none left.
	next.ids = maps.Clone(next.ids)
	_, held := next.ids[pluginID]
	delete(next.ids, pluginID)
	changed := next.forgetPlugin(pluginID, r.readTools())
	// Nothing of it was saved or seen: no new revision, which would end a settings question that waits.
	if changed || held {
		r.adoptPolicyLocked(next)
		r.projectPolicyLocked(r.configRevision, false)
	}
	ready := r.inventoryReady
	// A change of this uninstall that is owed to the disk fails it until it is saved; one that is owed for something else
	// is tried with it and fails nothing here.
	owed := changed || r.unsaved && r.owedUninstalls[pluginID]
	var err error
	if changed || r.unsaved {
		err = r.save(next)
		r.unsaved = err != nil
		switch {
		case err == nil:
		case owed:
			if r.owedUninstalls == nil {
				r.owedUninstalls = map[string]bool{}
			}
			r.owedUninstalls[pluginID] = true
		default:
			err = nil
		}
	}
	r.mu.Unlock()
	// Start reads the inventory and publishes it, after the services that are still to start.
	if !starting {
		if !ready {
			r.resync()
		}
		r.builder.Request()
	}
	r.emit(EventConfigChanged, "")
	if err != nil {
		r.log.Errorw(ctx, "mcp relay: a change that takes access away is in force and could not be saved", errorLogFields(err)...)
		return forgetError{fmt.Errorf("%w: %w", errNotSaved, err)}
	}
	return nil
}

// forgetPlugin takes from every rule what it gives of the tools and connections of a plugin, its own, those it borrows and
// those it lends, and says whether anything changed. reads are the listed tools that read-only gives.
func (c *Config) forgetPlugin(pluginID string, reads []ToolInfo) bool {
	ids := map[string]bool{}
	for id := range c.Connections[pluginID] {
		ids[id] = true
	}
	for id := range c.LegacyConnections[pluginID] {
		ids[id] = true
	}
	for _, owners := range c.BorrowedConnections {
		for id := range owners[pluginID] {
			ids[id] = true
		}
	}
	// Before the rows, which are held against the presets as they are without the plugin's tools.
	changed := c.forgetToolChoices(pluginID)
	for id := range ids {
		changed = c.endRows(pluginID, id, reads, true) || changed
	}
	for _, rows := range c.BorrowedConnections[pluginID] {
		for id := range rows {
			changed = c.endRow(pluginID, rows, id, reads, true) || changed
		}
	}
	// A Read under a default of all is a refusal, as Never is.
	if reach, chosen := c.PluginReach[pluginID]; chosen && reach != ReachNever {
		if reach != ReachRead || c.BlockConnectionsByDefault || c.Global.Preset != actions.PresetAll {
			delete(c.PluginReach, pluginID)
			changed = true
		}
	}
	return changed
}

// forgetToolChoices takes the tools of a plugin out of the global choices that turn one on or waive its confirmation, and out
// of the person's presets.
func (c *Config) forgetToolChoices(pluginID string) bool {
	// A choice saved before the owner was kept is told by its name.
	ofPlugin := func(name, owner string) bool {
		return owner == pluginID || owner == "" && strings.HasPrefix(name, pluginID+"_")
	}
	changed := false
	for name, choice := range c.Global.ToolOverrides {
		if !ofPlugin(name, choice.Owner) {
			continue
		}
		kept, removed := restrictingOnly(map[string]ToolOverride{name: choice})
		if !removed {
			continue
		}
		if restricting, ok := kept[name]; ok {
			c.Global.ToolOverrides[name] = restricting
		} else {
			delete(c.Global.ToolOverrides, name)
		}
		changed = true
	}
	for name, preset := range c.UserPresets {
		count := len(preset.Tools)
		preset.Tools = slices.DeleteFunc(slices.Clone(preset.Tools), func(tool string) bool { return ofPlugin(tool, preset.Owners[tool]) })
		if len(preset.Tools) == count {
			continue
		}
		preset.Owners = maps.Clone(preset.Owners)
		maps.DeleteFunc(preset.Owners, func(_, owner string) bool { return owner == pluginID })
		c.UserPresets[name], changed = preset, true
	}
	return changed
}
