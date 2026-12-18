//go:build darwin

package telemetry

import (
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

// WatchWindow records the end of window's WebKit content process and reloads the window. Call
// it for every window, as the window is made.
func (w *WebviewHealth) WatchWindow(window application.Window) {
	if w == nil {
		return
	}
	window.OnWindowEvent(events.Mac.WebViewWebContentProcessDidTerminate, func(*application.WindowEvent) {
		w.ContentProcessTerminated(window.Reload)
	})
}
