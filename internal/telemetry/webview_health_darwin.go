//go:build darwin

package telemetry

import (
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"github.com/omniviewdev/omniview/telemetry/gen/go/telemetrykeys"
)

// WatchWindow records the end of window's WebKit content process and reloads the window. Call
// it for every window, as the window is made. ended lets go of what the page held. Wails has asked
// for a reload already by then; the one after ended, which comes even if ended panics, makes sure
// that no page goes on which ended could have taken something from. So a crash loop reloads here too,
// and asks besides.
func (w *WebviewHealth) WatchWindow(window application.Window, ended func(application.Window)) {
	if w == nil {
		return
	}
	window.OnWindowEvent(events.Mac.WebViewWebContentProcessDidTerminate, func(*application.WindowEvent) {
		// WKWebView gives no reason.
		w.PageProcessEnded(telemetrykeys.WebviewEngineWkwebview, telemetrykeys.WebviewTerminationReasonUnknown,
			func() { ended(window) }, window.Reload, func() {
				window.Reload()
				askToReload(window, window.Reload)
			})
	})
}
