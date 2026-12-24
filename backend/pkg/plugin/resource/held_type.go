package resource

import (
	"github.com/omniviewdev/omniview/backend/pkg/resourcecatalog"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// HeldType is the declaration of a type of a plugin's connection, in the catalog that the host holds for it now. It
// reads memory only: it starts no connection, asks no plugin and keeps nothing.
//
// It answers false where the host holds no such declaration: before a catalog of the connection was read, after a stop, a
// change of the connection's configuration or the end of the plugin's process, when the connection is bound to another
// catalog than the one held, and for a type that the catalog does not list. A caller that hides values by the
// declaration hides them when the answer is false.
//
// The declaration is the host's own copy and must not be changed.
func (c *controller) HeldType(pluginID, connection, typ string) (resourcev2.ResourceType, bool) {
	var none resourcev2.ResourceType
	c.pluginsMu.RLock()
	defer c.pluginsMu.RUnlock()
	generation := c.plugins[pluginID]
	if generation == nil || generation.provider == nil || generation.ctx.Err() != nil || generation.sourceTransitioning(connection) {
		return none, false
	}
	// What the connection's catalog reads have committed. A read can commit a catalog that no record holds.
	bound, ok := generation.catalogBindings[connection]
	if !ok {
		return none, false
	}
	current := resourcecatalog.ConnectionKey{
		PluginID: pluginID, Generation: generation.generationID, Connection: connection, Epoch: generation.sourceEpoch[connection],
	}

	// presentationMu is taken after pluginsMu.
	c.presentationMu.Lock()
	defer c.presentationMu.Unlock()
	record := c.hintRoutes[schemaRoute{pluginID: pluginID, connection: connection}]
	if record == nil || record.connection != current || record.catalog.Revision != bound.revision {
		return none, false
	}
	i := typeIndex(&record.catalog, typ)
	if i < 0 {
		return none, false
	}
	return record.catalog.Types[i], true
}
