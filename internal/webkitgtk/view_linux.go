//go:build !server && !android && cgo && !purego

package webkitgtk

/*
#cgo !gtk3 pkg-config: gtk4 webkitgtk-6.0
#cgo gtk3 pkg-config: gtk+-3.0 webkit2gtk-4.1
#include <stdint.h>
void *omniviewWebView(void *window);
void omniviewWatchWebProcess(void *view, uintptr_t handle);
void omniviewReloadWebView(void *view);
void omniviewReloadWebViewBypassingCache(void *view);
void omniviewWatchShown(void *view, uintptr_t handle);
int omniviewOnScreen(void *view);
*/
import "C"

import (
	"runtime/cgo"
	"unsafe"
)

// View is the web view of a GTK window, as Wails' NativeWindow answers it, or nil when the window has none. Call it, and
// everything that takes what it answers, on GTK's main thread.
func View(window unsafe.Pointer) unsafe.Pointer {
	if window == nil {
		return nil
	}
	return C.omniviewWebView(window)
}

// OnWebProcessTerminated calls ended each time the web process of view ends, on a goroutine of its own: WebKitGTK tells it
// on GTK's main thread and brings no page back by itself. Call it once for a view.
func OnWebProcessTerminated(view unsafe.Pointer, ended func(Reason)) {
	C.omniviewWatchWebProcess(view, C.uintptr_t(cgo.NewHandle(ended)))
}

// Reload loads the page of view again, at the address it had, in a new web process if the last one ended.
func Reload(view unsafe.Pointer) { C.omniviewReloadWebView(view) }

// ReloadBypassingCache is [Reload] with nothing taken from the cache.
func ReloadBypassingCache(view unsafe.Pointer) { C.omniviewReloadWebViewBypassingCache(view) }

// OnShown calls shown, on GTK's main thread, each time the window of view comes on screen after it was off. Call it once
// for a view. A minimised window does not leave the screen for this.
func OnShown(view unsafe.Pointer, shown func()) {
	C.omniviewWatchShown(view, C.uintptr_t(cgo.NewHandle(shown)))
}

// OnScreen says whether the window of view is on screen: a hidden one is not.
func OnScreen(view unsafe.Pointer) bool { return C.omniviewOnScreen(view) != 0 }

//export omniviewViewShown
func omniviewViewShown(handle C.uintptr_t) {
	if shown, ok := cgo.Handle(handle).Value().(func()); ok {
		shown()
	}
}

//export omniviewWebProcessEnded
func omniviewWebProcessEnded(handle C.uintptr_t, reason C.int) {
	if ended, ok := cgo.Handle(handle).Value().(func(Reason)); ok {
		go ended(Reason(reason))
	}
}

//export omniviewForgotten
func omniviewForgotten(handle C.uintptr_t) { cgo.Handle(handle).Delete() }
