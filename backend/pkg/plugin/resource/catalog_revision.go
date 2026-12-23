package resource

import (
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// What a connection serves changes under an open window: a custom type is added or removed. A window keeps a catalog
// until it is told otherwise (see presentation.go), so the host tells it the revision it now holds.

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
