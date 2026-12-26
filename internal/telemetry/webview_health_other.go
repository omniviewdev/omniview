//go:build !darwin

package telemetry

import "github.com/wailsapp/wails/v3/pkg/application"

// WatchWindow does nothing off macOS: only WKWebView reports the end of its content process
// through a window event (Windows: wailslog, Linux: the heartbeat).
func (*WebviewHealth) WatchWindow(application.Window, func(application.Window)) {}
