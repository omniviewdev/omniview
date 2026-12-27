//go:build darwin

package telemetry

import (
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"github.com/omniviewdev/omniview/telemetry/gen/go/telemetrykeys"
)

// WatchWindow records the end of window's WebKit content process and reloads the window. Call
// it for every window, as the window is made; called says what a dialog calls it. ended lets go of what the page held. Wails has asked
// for a reload already by then; the one after ended, which comes even if ended panics, makes sure
// that no page goes on which ended could have taken something from. So a crash loop reloads here too,
// and asks besides, unless the window is not on screen.
func (w *WebviewHealth) WatchWindow(window application.Window, called func() string, ended func(application.Window)) {
	if w == nil {
		return
	}
	window.OnWindowEvent(events.Mac.WebViewWebContentProcessDidTerminate, func(*application.WindowEvent) {
		// What ends the process of a closed window's page is no crash.
		if window.NativeWindow() == nil {
			return
		}
		// WKWebView gives no reason.
		w.PageProcessEnded(window.Name(), telemetrykeys.WebviewEngineWkwebview, telemetrykeys.WebviewTerminationReasonUnknown,
			func() { ended(window) }, window.Reload, func() {
				window.Reload()
				if window.IsVisible() {
					askToReload(window, called(), window.Reload)
				}
			})
	})
}
