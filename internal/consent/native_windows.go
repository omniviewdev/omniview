//go:build !server && !mcp

package consent

import (
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
	"golang.org/x/sys/windows"
)

const (
	consentOrigin        = "http://wails.localhost"
	consentStartURL      = documentPath
	opaqueOriginPossible = false
	profileReleaseLimit  = 2 * time.Second
	profileReleasePoll   = 50 * time.Millisecond
)

func nativeOptions(profile string) (dialogPlatformOptions, bool) {
	return dialogPlatformOptions{
		mac:     application.MacOptions{},
		windows: application.WindowsOptions{WebviewUserDataPath: filepath.Join(profile, "webview")},
		linux:   application.LinuxOptions{},
	}, true
}

func prepareNativeWindow(view *application.WebviewWindow, d *dialog) {
	// Wails does not expose WebView2's native navigation-cancel or external
	// drop switches. Keep the window hidden until the dedicated document has
	// installed its drop guards and taken the one-time request. A subsequent
	// navigation revokes the challenge, even if the document tries to go back.
	var loaded atomic.Bool
	view.RegisterHook(events.Windows.WebViewNavigationCompleted, func(*application.WindowEvent) {
		if loaded.Swap(true) {
			d.invalidate()
		}
	})
}

func removeProfile(profile string) {
	deadline := time.Now().Add(profileReleaseLimit)
	for {
		err := os.RemoveAll(profile)
		// WebView2's browser can hold file handles briefly after the host
		// exits. Retry only the Windows errors this produces, with a cap.
		if !errors.Is(err, windows.ERROR_SHARING_VIOLATION) && !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
			return
		}
		if !time.Now().Before(deadline) {
			return
		}
		time.Sleep(profileReleasePoll)
	}
}

// offerClose does nothing here: the window's title bar always has its close button, and closing denies.
func offerClose(*application.WebviewWindow, bool) {}

// The window stays off the screen until its page has drawn: nothing here covers it.
const coversWindow = false

func coverWindow(*application.WebviewWindow, bool) {}

func uncoverWindow(*application.WebviewWindow) {}
