package resource

import (
	"context"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// What a connection serves changes under an open window: a custom type is added or removed. A window keeps a catalog
// until it is told otherwise (see presentation.go), so the host tells it the revision it now holds. It learns of one by
// the reads it makes for other work, and by one of its own when the plugin publishes facts of a connection whose catalog
// a window holds (`recheckCatalog`): nothing else may be reading that connection.

// catalogRechecks are the routes whose catalog is being read again; true says that another read was asked meanwhile.
type catalogRechecks struct {
	mu    sync.Mutex
	again map[schemaRoute]bool
	// missed are the routes whose facts arrived while their first catalog was still being read, with the life of their
	// plugin: no window held it yet, so it is read once more when one does.
	missed map[schemaRoute]context.Context //nolint:containedctx // It ends the read owed to the route.
}

// catalogRecheckPause is left between two reads of a route: a plugin may publish facts of a connection often.
const catalogRecheckPause = time.Second

// recheckCatalog reads the catalog of a route that a window holds and tells its windows when it is not the one they were
// told. One read of a route is under way at a time and a pause follows it: what asks meanwhile is answered by one more.
func (c *controller) recheckCatalog(life context.Context, pluginID, connection string) {
	at := schemaRoute{pluginID: pluginID, connection: connection}
	c.rechecks.mu.Lock()
	defer c.rechecks.mu.Unlock()
	if _, running := c.rechecks.again[at]; running {
		c.rechecks.again[at] = true
		return
	}
	if c.rechecks.again == nil {
		c.rechecks.again = map[schemaRoute]bool{}
	}
	for {
		c.rechecks.again[at] = false
		c.rechecks.mu.Unlock()
		c.tellServedRevision(life, at)
		select {
		case <-time.After(catalogRecheckPause):
		case <-life.Done():
		}
		c.rechecks.mu.Lock()
		if !c.rechecks.again[at] || life.Err() != nil {
			break
		}
	}
	delete(c.rechecks.again, at)
}

// oweRecheck notes facts of a route that no window holds, if a catalog is being read that they may be newer than.
func (c *controller) oweRecheck(life context.Context, at schemaRoute) {
	c.presentationMu.Lock()
	reading := c.catalogReads > 0
	c.presentationMu.Unlock()
	if !reading {
		return
	}
	c.rechecks.mu.Lock()
	defer c.rechecks.mu.Unlock()
	if c.rechecks.missed == nil {
		c.rechecks.missed = map[schemaRoute]context.Context{}
	}
	c.rechecks.missed[at] = life
}

// payRecheck reads again a catalog that a window now holds, if facts of its route were missed.
func (c *controller) payRecheck(at schemaRoute) {
	c.rechecks.mu.Lock()
	life := c.rechecks.missed[at]
	delete(c.rechecks.missed, at)
	c.rechecks.mu.Unlock()
	if life != nil {
		go c.recheckCatalog(life, at.pluginID, at.connection)
	}
}

func (c *controller) tellServedRevision(life context.Context, at schemaRoute) {
	if len(c.catalogWindows(at)) == 0 {
		c.oweRecheck(life, at)
		return
	}
	// A read that fails says nothing: the next facts of the connection ask again.
	ctx, route := invocation.HostContext(life), resourcev2.AccessRoute{Connection: at.connection}
	admission, catalog, err := c.routeCatalog(ctx, at.pluginID, route)
	if err != nil {
		return
	}
	// The connection is bound to another revision before its windows are told of it, so that what it says of a type, one newly hidden from agents too, holds at once. After a bind that fails the windows
	// are told all the same, and the next recheck binds again.
	if c.boundAnother(at, catalog.Revision) {
		_, _ = c.resolveCatalogAuthorities(ctx, at.pluginID, route, catalog, admission)
	}
	c.presentationMu.Lock()
	defer c.presentationMu.Unlock()
	record := c.hintRoutes[at]
	if record == nil || record.served == catalog.Revision {
		return
	}
	record.served = catalog.Revision
	emitRevision(record.windows(), CatalogRevisionChange{PluginID: at.pluginID, ConnectionID: at.connection, Revision: catalog.Revision})
}

// boundAnother says that the connection of a route is not bound to this revision.
func (c *controller) boundAnother(at schemaRoute, revision string) bool {
	c.pluginsMu.RLock()
	defer c.pluginsMu.RUnlock()
	generation := c.plugins[at.pluginID]
	return generation != nil && generation.catalogBindings[at.connection].revision != revision
}

// EventCatalogRevision tells a window that a connection's catalog has another revision. It names a plugin, a connection
// and the revision, so it goes where [EventCatalogPresentation] goes: to the native windows that were served that
// connection's catalog, and to a page of a browser with no names.
const EventCatalogRevision = "resource/catalog/revision"

// CatalogRevisionChange is the payload of EventCatalogRevision.
type CatalogRevisionChange struct {
	// Every member is empty in what a page of a browser is told: any catalog it holds may have changed.
	PluginID     string `json:"pluginId"`
	ConnectionID string `json:"connectionId"`
	Revision     string `json:"revision"`
}

//nolint:gochecknoinits // Wails discovers event types only from direct RegisterEvent calls, which it asks to be made in init functions.
func init() {
	application.RegisterEvent[CatalogRevisionChange](EventCatalogRevision)
}

// catalogWindows are the windows that were served the catalog of a route.
func (c *controller) catalogWindows(at schemaRoute) []application.Window {
	c.presentationMu.Lock()
	defer c.presentationMu.Unlock()
	record := c.hintRoutes[at]
	if record == nil {
		return nil
	}
	return record.windows()
}

// toldRevision notes what the windows of a route are told, which a recheck is compared with, and answers whether they
// were not told it already.
func (c *controller) toldRevision(at schemaRoute, revision string) bool {
	c.presentationMu.Lock()
	defer c.presentationMu.Unlock()
	record := c.hintRoutes[at]
	if record == nil {
		return true
	}
	if record.served == revision {
		return false
	}
	record.served = revision
	return true
}

// emitRevision tells the windows of a route's new revision. It is found under the controller's locks and delivery can
// wait for a window's thread, so it is made on its own goroutine; a window only reads again, so order does not matter.
func emitRevision(windows []application.Window, change CatalogRevisionChange) {
	if len(windows) == 0 {
		return
	}
	go func() {
		var page application.Window
		for _, window := range windows {
			if invocation.IsBrowserPage(window) {
				page = window
			} else {
				emitTo(window, EventCatalogRevision, change)
			}
		}
		if page != nil {
			emitTo(page, EventCatalogRevision, CatalogRevisionChange{PluginID: "", ConnectionID: "", Revision: ""})
		}
	}()
}
