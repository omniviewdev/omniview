//go:build !server && !mcp && !ios && cgo && !purego && !private_mac_apis

package consent

/*
#cgo CFLAGS: -x objective-c -fblocks
#cgo LDFLAGS: -framework Cocoa -framework WebKit
#include <stdbool.h>
#include <stdlib.h>
bool omniviewIsolateConsentWebView(const char *document);
void omniviewHideConsentFromDock(void);
bool omniviewSystemDialogShown(void);
void omniviewRaiseSystemDialog(void);
void omniviewConsentEscapeCloses(bool closes);
void omniviewConsentCover(void *window);
void omniviewConsentOffScreen(void *window);
void omniviewConsentUncover(void *window);
*/
import "C"

import (
	"unsafe"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

const (
	consentOrigin        = "wails://localhost"
	consentStartURL      = documentPath
	opaqueOriginPossible = true
)

func nativeOptions(_ string) (dialogPlatformOptions, bool) {
	document := C.CString(consentOrigin + documentPath)
	defer C.free(unsafe.Pointer(document))
	if !C.omniviewIsolateConsentWebView(document) {
		var options dialogPlatformOptions
		return options, false
	}
	// A warm child waits hidden for its prompt, as long as the host runs. It
	// must not take a Dock icon, a menu bar or focus until its window shows.
	C.omniviewHideConsentFromDock()
	return dialogPlatformOptions{
		mac: application.MacOptions{
			ApplicationShouldTerminateAfterLastWindowClosed: true,
			ActivationPolicy: application.ActivationPolicyAccessory,
		},
		windows: application.WindowsOptions{},
		linux:   application.LinuxOptions{},
	}, true
}

func prepareNativeWindow(view *application.WebviewWindow, d *dialog) {
	view.OnWindowEvent(events.Mac.WebViewWebContentProcessDidTerminate, func(*application.WindowEvent) {
		d.invalidate()
	})
}

// offerClose gives the window its close button, and Escape pressed on it closes it, while its page has drawn nothing: closing denies. The window has neither
// otherwise, and its page holds the Cancel and hears Escape.
func offerClose(view *application.WebviewWindow, offered bool) {
	state := application.ButtonHidden
	if offered {
		state = application.ButtonEnabled
	}
	view.SetCloseButtonState(state)
	C.omniviewConsentEscapeCloses(C.bool(offered))
}

// coversWindow says that a window can be on the screen unseen, where its page is drawn and painted as one that is seen.
const coversWindow = true

// coverWindow puts the window on the screen unseen, or takes it off again. Unseen, it is fully transparent, takes no key and no click, and is hidden from
// assistive technologies.
func coverWindow(view *application.WebviewWindow, covered bool) {
	if covered {
		C.omniviewConsentCover(view.NativeWindow())
		return
	}
	C.omniviewConsentOffScreen(view.NativeWindow())
}

func uncoverWindow(view *application.WebviewWindow) { C.omniviewConsentUncover(view.NativeWindow()) }

// systemDialogShown says whether the system's dialog is on screen and its main thread answers.
func systemDialogShown() bool { return bool(C.omniviewSystemDialogShown()) }

func raiseSystemDialog() { C.omniviewRaiseSystemDialog() }
