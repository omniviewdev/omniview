//go:build darwin && !server && cgo

package uiinspection

/*
#cgo CFLAGS: -x objective-c -fblocks
#cgo LDFLAGS: -framework Foundation -framework AppKit -framework WebKit
#include "native_darwin.h"
*/
import "C"

import (
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

// Install sets whether each window can be inspected, until the next launch. It must run before any window
// is created, restored windows among them.
func Install(app *application.App, enabled bool) {
	app.Window.OnCreate(func(window application.Window) {
		// OnCreate precedes native creation. Hooks run synchronously before
		// Wails' ordinary navigation-finished listeners show the window.
		// Development Wails builds may already enable inspection before this
		// first navigation finishes; this is not an initial-load policy hook.
		window.RegisterHook(events.Mac.WebViewDidFinishNavigation, func(_ *application.WindowEvent) {
			application.InvokeSync(func() {
				C.omniviewSetInspectable(window.NativeWindow(), C.bool(enabled))
			})
		})
	})
}
