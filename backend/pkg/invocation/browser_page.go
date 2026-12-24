package invocation

import "github.com/wailsapp/wails/v3/pkg/application"

// IsBrowserPage says that a window is the page of a browser: the window that Wails makes for each connection of a page's events socket names it by a client. Wails cannot address such
// a window, and sends what it emits to every page and every socket.
func IsBrowserPage(window application.Window) bool {
	_, page := window.(interface{ ClientID() string })
	return page
}
