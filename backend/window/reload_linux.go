//go:build !server && !android && cgo && !purego

package window

import (
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/internal/webkitgtk"
)

// Reload loads the page of window again, at the address it has; bypassCache is Force Reload. Wails 3.1.0 loads the bare
// "wails://" here (linux_cgo.go, reload), which is another origin than the window's "wails://localhost": the host then
// knows the page for no window of its own, and what the page kept is out of its reach.
func Reload(window application.Window, bypassCache bool) {
	application.InvokeSync(func() {
		view := webkitgtk.View(window.NativeWindow())
		switch {
		case view == nil:
		case bypassCache:
			webkitgtk.ReloadBypassingCache(view)
		default:
			webkitgtk.Reload(view)
		}
	})
}
