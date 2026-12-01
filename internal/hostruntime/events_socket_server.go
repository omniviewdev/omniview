//go:build server

package hostruntime

import (
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// eventsSocketWait bounds the hold. On an idle machine the socket is registered a few milliseconds after the page's first call
// (INV1 measured 1 to 20 ms in both engines); under load it can take a second or more (INV422: the first socket of a page opened
// 1.08 to 1.12 s after the page was made, in loaded WebKit runs), so no capability may depend on the hold winning that race. When it expires the call is served as stock
// Wails serves it, as a call of the first native window.
const eventsSocketWait = time.Second

// EventsSocketMiddleware names a browser document's runtime call by the document and holds it until its events socket is
// registered. Stock Wails names a server-mode caller by the socket's BrowserWindow, a new one for each connection of the socket; until
// the socket is accepted, and while it is down, it resolves the call to the first native window instead. A capability that must stay
// with its document (an activity session) is bound to invocation.CallerOf, which is the document; the hold only keeps the window of
// a document's first calls from being the main window for the services that still bind to the window. Only a document is named and
// held: it sends an Origin with every POST and a client id from its runtime; a script (the seam's own calls, curl) sends no Origin and
// is neither.
func EventsSocketMiddleware() application.Middleware {
	return eventsSocketMiddleware(func(clientID string) bool { return application.GetBrowserWindow(clientID) != nil }, eventsSocketWait)
}
