//go:build !server && !mcp && !android && cgo && !purego

package consent

/*
#cgo !gtk3 pkg-config: gtk4 webkitgtk-6.0
#cgo gtk3 pkg-config: gtk+-3.0 webkit2gtk-4.1
#include <stdbool.h>
#include <stdlib.h>
bool omniviewLockConsentGTK(void *view, char *document);
*/
import "C"

import (
	"os"
	"strconv"
	"unsafe"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"github.com/omniviewdev/omniview/internal/webkitgtk"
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
			web := webkitgtk.View(view.NativeWindow())
			document := C.CString(consentOrigin + documentPath)
			if web == nil || !C.omniviewLockConsentGTK(web, document) {
				C.free(unsafe.Pointer(document))
				d.invalidate()
				return
			}
			// As on macOS: a question whose page ended is answered by nobody.
			webkitgtk.OnWebProcessTerminated(web, func(webkitgtk.Reason) { d.invalidate() })
			view.SetURL(documentPath)
		})
	})
}

// offerClose does nothing here: the window's title bar always has its close button, and closing denies.
func offerClose(*application.WebviewWindow, bool) {}

// The window stays off the screen until its page has drawn: nothing here covers it.
const coversWindow = false

func coverWindow(*application.WebviewWindow) {}

func uncoverWindow(*application.WebviewWindow) {}
