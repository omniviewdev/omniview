//go:build linux && !android && !server && cgo && !gtk3 && !purego

package window

/*
#cgo pkg-config: gtk4 webkitgtk-6.0
void omniviewEndPageWithWindow(void *window);
*/
import "C"

import "github.com/wailsapp/wails/v3/pkg/application"

// endPageWithWindow has the window's web view disposed when the window is destroyed, which ends its page process. Wails
// 3.1.0 keeps a reference to a GTK4 window that it never drops (windowNew), and GTK4 disposes a window's children only
// with the last reference, so every closed window left a WebKitWebProcess of several hundred MB running. Call it while
// the window is open.
func endPageWithWindow(window *application.WebviewWindow) {
	application.InvokeSync(func() {
		C.omniviewEndPageWithWindow(window.NativeWindow())
	})
}
