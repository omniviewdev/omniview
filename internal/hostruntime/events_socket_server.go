//go:build server

package hostruntime

import (
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// eventsSocketWait bounds the hold that keeps a document's first calls from being resolved to the first native window before its events socket is registered.
const eventsSocketWait = time.Second

// EventsSocketMiddleware names a browser document's runtime call by the document (invocation.CallerOf) and holds it until the document's events socket
// is registered. Only a document is named and held: it sends an Origin with every POST and a client id from its runtime; a script (the seam's own calls, curl) sends no Origin.
func EventsSocketMiddleware() application.Middleware {
	return eventsSocketMiddleware(func(clientID string) bool { return application.GetBrowserWindow(clientID) != nil }, eventsSocketWait)
}
