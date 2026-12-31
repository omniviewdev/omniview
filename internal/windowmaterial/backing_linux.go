//go:build linux && !android && !server && cgo && !purego && !gtk3

package windowmaterial

/*
#cgo linux pkg-config: gtk4 webkitgtk-6.0
#include "native_linux.h"
*/
import "C"

import (
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

// backWebViews opens every window in the page's color. WebKitGTK keeps the color that it has at its first composite, so the
// web view starts clear, and the color that the page asks for is painted behind it (backend/window, FirstPaintReady).
func backWebViews(app *application.App, options *application.WebviewWindowOptions) {
	options.BackgroundType = application.BackgroundTypeTransparent
	options.BackgroundColour = application.NewRGBA(0, 0, 0, 0)
	app.Window.OnCreate(func(w application.Window) {
		ready := func(*application.WindowEvent) {
			if app.Context().Err() != nil {
				return
			}
			application.InvokeSync(func() {
				if pointer := w.NativeWindow(); pointer != nil {
					C.ovBackWebView(pointer)
				}
			})
		}
		w.OnWindowEvent(events.Linux.WindowLoadStarted, ready)
		w.OnWindowEvent(events.Common.WindowRuntimeReady, ready)
	})
}
