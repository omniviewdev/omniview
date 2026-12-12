//go:build !server && !mcp && !ios && cgo && !purego && !private_mac_apis

package consent

/*
#cgo CFLAGS: -x objective-c -fblocks
#cgo LDFLAGS: -framework Cocoa -framework WebKit
#include <stdbool.h>
#include <stdlib.h>
bool omniviewIsolateConsentWebView(const char *document);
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
	return dialogPlatformOptions{
		mac:     application.MacOptions{ApplicationShouldTerminateAfterLastWindowClosed: true},
		windows: application.WindowsOptions{},
		linux:   application.LinuxOptions{},
	}, true
}

func prepareNativeWindow(view *application.WebviewWindow, d *dialog) {
	view.OnWindowEvent(events.Mac.WebViewWebContentProcessDidTerminate, func(*application.WindowEvent) {
		d.invalidate()
	})
}
