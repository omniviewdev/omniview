package resource

import (
	"errors"
	"slices"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

// PageContext is what page context asks the host of its plugins and their connections (agentcontext.Connections and
// agentcontext.Types). Every method answers from memory: none starts a connection or asks a plugin.
type PageContext struct {
	c          *controller
	pluginName func(plugin string) (string, bool)
}

// NewPageContext is the page context's view of the host's resource controller, with pluginName to say which plugins the
// host knows and what it calls them.
func NewPageContext(ctrl Controller, pluginName func(plugin string) (string, bool)) (PageContext, error) {
	implementation, ok := ctrl.(*controller)
	if !ok {
		return PageContext{}, errors.New("page context reads the host's resource controller")
	}
	return PageContext{c: implementation, pluginName: pluginName}, nil
}

// PluginName is the name of the plugin, and whether the host knows the plugin.
func (p PageContext) PluginName(plugin string) (string, bool) { return p.pluginName(plugin) }

// Name is the name of a connection of the plugin's own as a window says it, and whether the plugin lists a connection of
// that id. What it borrows is not listed with its own.
func (p PageContext) Name(plugin, connection string) (string, bool) {
	p.c.connsMu.RLock()
	listed := p.c.connections[plugin]
	i := slices.IndexFunc(listed, hasID(connection))
	var source string
	if i >= 0 {
		source = listed[i].Name
	}
	p.c.connsMu.RUnlock()
	if i < 0 {
		return "", false
	}
	return p.c.displayedName(plugin, connection, source), true
}

// Owners are the plugins that own a connection of that id: those that list it, those whose list a failure emptied, and
// those that listed it when they stopped, whether or not they were switched off since. One that is uninstalled owns
// nothing. To those of an id that one of these has come the plugins that run and have not listed their connections yet:
// nothing says that the id is not theirs. An id that nothing lists has no owner.
func (p PageContext) Owners(connection string) []string {
	p.c.pluginsMu.RLock()
	defer p.c.pluginsMu.RUnlock()
	p.c.connsMu.RLock()
	defer p.c.connsMu.RUnlock()
	var owners []string
	for plugin, listed := range p.c.connections {
		if slices.ContainsFunc(listed, hasID(connection)) {
			owners = append(owners, plugin)
		}
	}
	for plugin, lost := range p.c.lostConnections {
		if _, ok := lost[connection]; ok && !slices.Contains(owners, plugin) {
			owners = append(owners, plugin)
		}
	}
	for plugin, ids := range p.c.stoppedOwners {
		if _, ok := ids[connection]; ok && !slices.Contains(owners, plugin) {
			owners = append(owners, plugin)
		}
	}
	if len(owners) == 0 {
		return nil
	}
	for plugin, state := range p.c.plugins {
		if state.listPendingLocked() && !slices.Contains(owners, plugin) {
			owners = append(owners, plugin)
		}
	}
	return owners
}

// listPendingLocked says whether the plugin runs, can have connections and has listed none successfully in this
// generation: an empty list is a list. pluginsMu is held.
func (s *pluginState) listPendingLocked() bool {
	return s.ctx.Err() == nil && s.unlistedLocked()
}

// unlistedLocked is listPendingLocked, also of a generation that ends: one that failed to start has listed nothing.
func (s *pluginState) unlistedLocked() bool {
	return !s.listed.Load() && (!s.featuresReady ||
		s.features.Has(resourcev2.FeatureConnections) || s.features.Has(resourcev2.FeatureConnectionBrowser))
}

func hasID(connection string) func(types.Connection) bool {
	return func(listed types.Connection) bool { return listed.ID == connection }
}

// rememberOwnedLocked keeps the ids of a plugin that stops, for [PageContext.Owners]. connsMu is held.
func (b *connectionBook) rememberOwnedLocked(pluginID string) {
	listed, lost := b.connections[pluginID], b.lostConnections[pluginID]
	if len(listed) == 0 && len(lost) == 0 {
		return
	}
	ids := b.stoppedOwners[pluginID]
	if ids == nil {
		ids = make(map[string]struct{}, len(listed)+len(lost))
		if b.stoppedOwners == nil {
			b.stoppedOwners = make(map[string]map[string]struct{})
		}
		b.stoppedOwners[pluginID] = ids
	}
	for i := range listed {
		ids[listed[i].ID] = struct{}{}
	}
	for id := range lost {
		ids[id] = struct{}{}
	}
}

// HeldType is the declaration of the type in the catalog that the host holds for the connection (controller.HeldType).
func (p PageContext) HeldType(plugin, connection, typ string) (resourcev2.ResourceType, bool) {
	return p.c.HeldType(plugin, connection, typ)
}

// Observe has changed told when the plugins that list a connection, or the types that are held of one, may be others. It
// must not block: it is told under the controller's locks. The host has one such observer.
func (p PageContext) Observe(changed func()) {
	p.c.heldObserver.Store(&changed)
	p.c.OnCatalogRetired(func(string, string) { changed() })
	p.c.OnInventoryChange(changed)
}

func (c *controller) heldChanged() {
	if changed := c.heldObserver.Load(); changed != nil {
		(*changed)()
	}
}
