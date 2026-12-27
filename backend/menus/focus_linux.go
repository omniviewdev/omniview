//go:build linux && !server && !android && cgo && !purego && !gtk3

package menus

/*
#cgo pkg-config: gtk4
void omniviewReturnMenuFocus(void *window);
*/
import "C"

import (
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

// keepPageFocus gives the page of window the keyboard again whenever its menu bar's menu closes. GTK4 leaves it on the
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
