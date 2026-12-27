//go:build linux && !server && !android && cgo && !purego && !gtk3

package window

/*
#cgo pkg-config: gtk4
#include "front_linux.h"
*/
import "C"

import (
	"unsafe"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// maxSurfaces is more windows than the app opens.
const maxSurfaces = 64

// InFront is the window of app that the person is in (frontSurface), or nil: the one whose menu or key was used. Ask it
// wherever Wails' Window.Current would be asked.
func InFront(app *application.App) application.Window {
	return application.InvokeSyncWithResult(func() application.Window {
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
	})
}
