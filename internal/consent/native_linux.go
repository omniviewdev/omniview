//go:build !server && !mcp && !android && cgo && !purego

package consent

/*
#cgo !gtk3 pkg-config: gtk4 webkitgtk-6.0
#cgo gtk3 pkg-config: gtk+-3.0 webkit2gtk-4.1
#include <stdbool.h>
#include <stdlib.h>
bool omniviewLockConsentGTK(void *window, char *document);
*/
import "C"

import (
	"os"
	"strconv"
	"unsafe"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

const (
	consentOrigin        = "wails://localhost"
	consentStartURL      = "about:blank"
	opaqueOriginPossible = true
)

func nativeOptions(_ string) (dialogPlatformOptions, bool) {
	// GTK reads the isolated HOME/XDG directories; never register under the
	// product's application ID or route startup to another child.
	return dialogPlatformOptions{
		mac:     application.MacOptions{},
		windows: application.WindowsOptions{},
		linux:   application.LinuxOptions{ApplicationID: "com.omniview.consent.p" + strconv.Itoa(os.Getpid())},
	}, true
}

func prepareNativeWindow(view *application.WebviewWindow, d *dialog) {
	// Wails does not expose the WebKit view until window startup. Load only
	// a hidden, inert blank page before installing the native policy.
	attached := false
	view.OnWindowEvent(events.Linux.WindowLoadFinished, func(*application.WindowEvent) {
		application.InvokeAsync(func() {
			if attached {
				return
			}
			attached = true
			document := C.CString(consentOrigin + documentPath)
			if !C.omniviewLockConsentGTK(view.NativeWindow(), document) {
				C.free(unsafe.Pointer(document))
				d.invalidate()
				return
			}
			view.SetURL(documentPath)
		})
	})
}

// offerClose does nothing here: the window's title bar always has its close button, and closing denies.
func offerClose(*application.WebviewWindow, bool) {}

// The window stays off the screen until its page has drawn: nothing here covers it.
const coversWindow = false

func coverWindow(*application.WebviewWindow, bool) {}

func uncoverWindow(*application.WebviewWindow) {}
