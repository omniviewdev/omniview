//go:build linux && !server && !android && cgo && !purego && !gtk3

package menus

/*
#cgo pkg-config: gtk4
#include "focus_linux.h"
*/
import "C"

import (
	"unsafe"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

// maxSurfaces is more windows than the app opens.
const maxSurfaces = 64

// windowInFront is the window of app that a menu's item or key was used in (frontSurface), or nil. Call it on GTK's main
// thread.
func windowInFront(app *application.App) application.Window {
	var seen [maxSurfaces]C.omniviewSurface
	out := &seen[0]
	count := int(C.omniviewSurfaces(out, maxSurfaces))
	all := make([]surface, count)
	for i, window := range seen[:count] {
		all[i] = surface{window: window.window, shown: window.shown != 0, active: window.active != 0, modal: window.modal != 0}
	}
	var current unsafe.Pointer
	if named := app.Window.Current(); named != nil {
		current = named.NativeWindow()
	}
	front := frontSurface(all, current)
	if front == nil {
		return nil
	}
	for _, window := range app.Window.GetAll() {
		if window.NativeWindow() == front {
			return window
		}
	}
	return nil
}

// keepPageFocus gives the page of window the keyboard again whenever a menu of its bar closes. GTK4 leaves it on the
// bar, where the page's shortcuts do nothing until a click in the page.
func keepPageFocus(window application.Window) {
	// The first load is the first moment at which there is a window to watch; a later one finds it watched.
	window.OnWindowEvent(events.Linux.WindowLoadStarted, func(*application.WindowEvent) {
		application.InvokeAsync(func() {
			if native := window.NativeWindow(); native != nil {
				C.omniviewReturnMenuFocus(native)
			}
		})
	})
}
