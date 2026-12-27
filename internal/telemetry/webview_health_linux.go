//go:build !server && !android && cgo && !purego

package telemetry

import (
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"github.com/omniviewdev/omniview/internal/webkitgtk"
	"github.com/omniviewdev/omniview/telemetry/gen/go/telemetrykeys"
)

// WatchWindow records the end of window's WebKitGTK web process and loads its page again (PageProcessEnded). Call it for
// every window, as the window is made. ended lets go of what the page held. Wails 3.1 does not pass the signal on, so it is
// taken from the window's view, which there is one of from the first load on.
func (w *WebviewHealth) WatchWindow(window application.Window, ended func(application.Window)) {
	if w == nil {
		return
	}
	// Read and written on GTK's main thread alone.
	watched := false
	// The view is looked for each time: a window that was closed meanwhile has none.
	reload := func() {
		application.InvokeAsync(func() {
			if view := webkitgtk.View(window.NativeWindow()); view != nil {
				webkitgtk.Reload(view)
			}
		})
	}
	window.OnWindowEvent(events.Linux.WindowLoadStarted, func(*application.WindowEvent) {
		application.InvokeAsync(func() {
			view := webkitgtk.View(window.NativeWindow())
			if watched || view == nil {
				return
			}
			watched = true
			webkitgtk.OnWebProcessTerminated(view, func(reason webkitgtk.Reason) {
				w.PageProcessEnded(telemetrykeys.WebviewEngineWebkitgtk, terminationReason(reason),
					func() { ended(window) }, reload, func() { askToReload(window, reload) })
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
