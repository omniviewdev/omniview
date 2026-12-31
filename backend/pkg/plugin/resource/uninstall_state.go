package resource

import (
	"errors"

	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
)

var _ plugintypes.PluginUninstallObserver = (*controller)(nil)

// OnPluginUninstalled releases the state bound to the removed store directory:
// the authority resolver and the store handle it holds. A plugin installed
// again under the same ID then starts from its new, empty store, rather than
// writing the old bindings through a handle on the deleted directory. It also
// erases the metadata the host kept for the plugin's connections (the copy in
// memory, its pending writes and its file): it describes what the plugin's
// connections connected to, and an uninstalled plugin leaves none of that
// behind. It erases the names a person gave the plugin's connections the same
// way (connection_book_names.go). It tells the host environment that the connections no
// longer exist (graph_host_writers.go). The creates that went on end as not known, and lose what finds them again. Everything else this controller keeps for the
// plugin went when the plugin stopped, and the store files went with the
// plugin directory.
func (c *controller) OnPluginUninstalled(pluginID string) error {
	c.finite.mu.Lock()
	delete(c.finite.authorities, pluginID)
	c.finite.mu.Unlock()
	c.forgetStoppedOwners(pluginID)
	// What only a person ends for a connection is kept through a stop, and ends with the plugin.
	c.forgetPlugin(pluginID)
	c.heldChanged()
	// The plugin's connections no longer exist: the host environment closes their nodes, as a plugin that is only stopped does not.
	c.graphIngest.Load().connectionsRemoved(pluginID)
	checksErr := c.checkHost.Load().pluginUninstalled(pluginID)
	return errors.Join(checksErr, c.ForgetRuns(pluginID), c.lastKnownMetadata.erase(pluginID), c.identities.erase(pluginID))
}
