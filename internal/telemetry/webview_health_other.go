//go:build !darwin && !(linux && !android && cgo && !purego && !server)

package telemetry

import "github.com/wailsapp/wails/v3/pkg/application"

// WatchWindow does nothing here: on Windows Wails recovers by itself and logs it (wailslog), and no other build has a
// native page.
func (*WebviewHealth) WatchWindow(application.Window, func() string, func(application.Window)) {}
