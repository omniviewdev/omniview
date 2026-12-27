//go:build darwin && cgo && !ios && !server && !purego

package window

/*
#include <stdbool.h>
void ovHoldUntilPainted(void *window);
void ovEndPathPanel(void *window);
bool ovPresent(void *window);
#cgo CFLAGS: -x objective-c -fobjc-arc -fblocks
#cgo LDFLAGS: -framework AppKit -framework WebKit
*/
import "C"

import "github.com/wailsapp/wails/v3/pkg/application"

// holdUntilPainted keeps a window that is about to be ordered in out of sight
// until its page has drawn a frame in it. It makes the window fully transparent
// now; the window turns opaque again once three animation frames of its page have
// run, or after a quarter of a second if they do not.
//
// WebKit paints a page only for a window that is on screen. The web view of a
// window that was never shown (the main window at launch, Settings created
// ahead of its first open) has no layers to composite when the window is first
// ordered in, so for one to four display frames the user sees what is under the
// page: the window's backdrop colour or the web view's own system-grey backing.
// Ordered in invisible, the window lets WebKit paint, and the first frame the
// user sees holds the page. Call it on the native thread, before the window is
// ordered in.
func holdUntilPainted(window application.Window) {
	C.ovHoldUntilPainted(window.NativeWindow())
}

// endPathPanel cancels the panel for a file or a folder that is open on a window about to be hidden. Left alone it would wait on a window that nobody sees, and
// whoever asked for the path with it.
func endPathPanel(window application.Window) {
	if window.NativeWindow() == nil {
		return
	}
	application.InvokeSync(func() {
		if native := window.NativeWindow(); native != nil {
			C.ovEndPathPanel(native)
		}
	})
}

// Present reports whether the window is there for a person: shown, minimised, or hidden with the whole app, whatever covers it and on whichever Space it is.
// The window's own IsVisible says no for one that another covers.
func Present(window application.Window) bool {
	present := false
	application.InvokeSync(func() {
		native := window.NativeWindow()
		present = native != nil && bool(C.ovPresent(native))
	})
	return present
}
