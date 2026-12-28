//go:build darwin && cgo && !ios && !server && !purego

package menus

/*
#include <stdlib.h>
void ovFollowFullScreen(const char *title);
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework AppKit
*/
import "C"

import "unsafe"

// followFullScreen has macOS keep the full screen item that it adds to the View menu: its title says what it would do to
// the window in front, and it is off for a window that has no full screen. Wails makes every menu one whose items the
// system leaves alone. Call it on the main thread, each time the application's menu was set.
func followFullScreen() {
	title := C.CString(viewLabel)
	defer C.free(unsafe.Pointer(title))
	C.ovFollowFullScreen(title)
}
