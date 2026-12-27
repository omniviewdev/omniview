package resource

import (
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/resourcecatalog"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/typeselect"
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
	declared, listed, _ := c.heldDeclaration(pluginID, connection, typ, false)
	return declared, listed
}

// heldCatalog is the catalog that the host holds for a plugin's connection now (see [controller.HeldType]), which asks
// no plugin. It is the host's own copy and must not be changed.
func (c *controller) heldCatalog(pluginID, connection string) (resourcev2.Catalog, bool) {
	c.pluginsMu.RLock()
	defer c.pluginsMu.RUnlock()
	c.presentationMu.Lock()
	defer c.presentationMu.Unlock()
	record, _ := c.heldRecordLocked(pluginID, connection)
	if record == nil {
		var none resourcev2.Catalog
		return none, false
	}
	return record.catalog, true
}

// heldRecordLocked is the record of a connection whose catalog is the one the connection is bound to now, or nil; its
// second answer says whether the connection could have one. pluginsMu and presentationMu are held.
func (c *controller) heldRecordLocked(pluginID, connection string) (*routeHints, bool) {
	generation := c.plugins[pluginID]
	if generation == nil || generation.provider == nil || generation.ctx.Err() != nil || generation.sourceTransitioning(connection) {
		return nil, false
	}
	// What the connection's catalog reads have committed. A read can commit a catalog that no record holds.
	bound, ok := generation.catalogBindings[connection]
	if !ok {
		return nil, true
	}
	current := resourcecatalog.ConnectionKey{
		PluginID: pluginID, Generation: generation.generationID, Connection: connection, Epoch: generation.sourceEpoch[connection],
	}
	record := c.hintRoutes[schemaRoute{pluginID: pluginID, connection: connection}]
	if record == nil || record.connection != current || record.catalog.Revision != bound.revision {
		return nil, true
	}
	return record, true
}

// heldRevision is the revision of the last catalog that was read of a connection, and false while none is held.
func (c *controller) heldRevision(pluginID, connection string) (string, bool) {
	c.presentationMu.Lock()
	defer c.presentationMu.Unlock()
	record := c.hintRoutes[schemaRoute{pluginID: pluginID, connection: connection}]
	if record == nil {
		return "", false
	}
	return record.catalog.Revision, true
}

// heldDeclaration is [controller.HeldType]: the declaration and whether the catalog lists the type. It says besides whether that catalog says what the type is: it lists it, or it does not and
// could read every type that the name could be, so that the connection has none of it. With await, a catalog that is not held just now is told to the linked reads once it is (see
// [controller.tellAwaitedLocked]).
func (c *controller) heldDeclaration(pluginID, connection, typ string, await bool) (resourcev2.ResourceType, bool, bool) {
	var none resourcev2.ResourceType
	c.pluginsMu.RLock()
	defer c.pluginsMu.RUnlock()
	// presentationMu is taken after pluginsMu. Both are held until a catalog that is found missing is noted, so that no commit of it comes between.
	c.presentationMu.Lock()
	defer c.presentationMu.Unlock()
	record, live := c.heldRecordLocked(pluginID, connection)
	if record == nil {
		if live && await {
			c.hintRouteLocked(schemaRoute{pluginID: pluginID, connection: connection}).awaited = true
		}
		return none, false, false
	}
	i := typeIndex(&record.catalog, typ)
	if i < 0 {
		return none, false, !slices.ContainsFunc(record.catalog.Unread, func(selector string) bool { return typeselect.Matches(selector, typ) })
	}
	return record.catalog.Types[i], true, true
}

// tellAwaited tells the linked reads of a connection that the host holds its catalog, where one of them did not find it held. No lock of the controller is held.
func (c *controller) tellAwaited(pluginID, connection string) {
	c.pluginsMu.RLock()
	defer c.pluginsMu.RUnlock()
	generation := c.plugins[pluginID]
	if generation == nil {
		return
	}
	bound, ok := generation.catalogBindings[connection]
	if !ok {
		return
	}
	c.presentationMu.Lock()
	defer c.presentationMu.Unlock()
	c.tellAwaitedLocked(pluginID, connection, bound.revision)
}

// tellAwaitedLocked is [controller.tellAwaited] of a connection that is bound to a revision. pluginsMu and presentationMu are held: the ingest only notes it.
func (c *controller) tellAwaitedLocked(pluginID, connection, revision string) {
	record := c.hintRoutes[schemaRoute{pluginID: pluginID, connection: connection}]
	if record == nil || !record.awaited || record.catalog.Revision != revision {
		return
	}
	record.awaited = false
	c.graphIngest.Load().linkedChanged(ingestConnectionKey{pluginID: pluginID, connection: connection})
}
