//go:build !server && !android && cgo && !purego

package telemetry

import (
	"unsafe"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"github.com/omniviewdev/omniview/internal/webkitgtk"
	"github.com/omniviewdev/omniview/telemetry/gen/go/telemetrykeys"
)

// WatchWindow records the end of window's WebKitGTK web process and loads its page again (PageProcessEnded). Call it for
// every window, as the window is made; called says what a dialog calls it. ended lets go of what the page held. Wails 3.1
// does not pass the signal on, so it is taken from the window's view, which there is one of from the first load on.
func (w *WebviewHealth) WatchWindow(window application.Window, called func() string, ended func(application.Window)) {
	if w == nil {
		return
	}
	// All of page, and watched, is read and written on GTK's main thread alone. The view is looked for each time: a window
	// that was closed meanwhile has none.
	watched := false
	view := func() unsafe.Pointer { return webkitgtk.View(window.NativeWindow()) }
	page := &deadPage{
		owed:  false,
		shown: func() bool { v := view(); return v != nil && webkitgtk.OnScreen(v) },
		ask:   func(reload func()) { askToReload(window, called(), reload) },
		load: func() {
			if v := view(); v != nil {
				webkitgtk.Reload(v)
			}
		},
	}
	reload := func() { application.InvokeAsync(page.reload) }
	window.OnWindowEvent(events.Linux.WindowLoadStarted, func(*application.WindowEvent) {
		application.InvokeAsync(func() {
			v := view()
			if watched || v == nil {
				return
			}
			watched = true
			webkitgtk.OnShown(v, page.opened)
			webkitgtk.OnWebProcessTerminated(v, func(reason webkitgtk.Reason) {
				// A closed window's view may live on: what ends its process is no crash.
				if window.NativeWindow() == nil {
					return
				}
				w.PageProcessEnded(window.Name(), telemetrykeys.WebviewEngineWebkitgtk, terminationReason(reason),
					func() { ended(window) }, reload, func() {
						application.InvokeAsync(func() { page.keepsEnding(reload) })
					})
			})
		})
	})
}

// terminationReason is the omniview.webview.termination_reason value of a WebKitGTK reason.
func terminationReason(reason webkitgtk.Reason) string {
	switch reason {
	case webkitgtk.Crashed:
		return telemetrykeys.WebviewTerminationReasonCrashed
	case webkitgtk.ExceededMemoryLimit:
		return telemetrykeys.WebviewTerminationReasonExceededMemoryLimit
	case webkitgtk.TerminatedByAPI:
		return telemetrykeys.WebviewTerminationReasonTerminatedByApi
	}
	return telemetrykeys.WebviewTerminationReasonUnknown
}
