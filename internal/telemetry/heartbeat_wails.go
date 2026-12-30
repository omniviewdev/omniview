package telemetry

import (
	"github.com/wailsapp/wails/v3/pkg/application"
)

// WailsHeartbeatWindow is a Wails webview window as the heartbeat's [HeartbeatWindow]. Whether
// it is on screen comes from the host's window visibility tracking (backend/window/stall_visibility.go), not
// from listeners of its own.
type WailsHeartbeatWindow struct {
	window application.Window
}

// NewWailsHeartbeatWindow adapts the main window for the heartbeat.
func NewWailsHeartbeatWindow(window application.Window) *WailsHeartbeatWindow {
	return &WailsHeartbeatWindow{window: window}
}

// Ping sends p to this window's page only, not to every window.
func (w *WailsHeartbeatWindow) Ping(p Ping) {
	w.window.DispatchWailsEvent(&application.CustomEvent{Name: PingEvent, Data: p, Sender: ""})
}

// NewWailsWebviewNotifier sends a [WebviewNotice] to window's page only, as [WebviewNoticeEvent].
func NewWailsWebviewNotifier(window application.Window) func(WebviewNotice) {
	return func(n WebviewNotice) {
		window.DispatchWailsEvent(&application.CustomEvent{Name: WebviewNoticeEvent, Data: n, Sender: ""})
	}
}
