//go:build !server

package window

import (
	"runtime"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// runsNativeWindows says whether this build shows native webview windows.
const runsNativeWindows = true

// NewWebviewWindow creates a window and has the application run it.
func NewWebviewWindow(app *application.App, options application.WebviewWindowOptions) *application.WebviewWindow {
	return app.Window.NewWithOptions(withOwnMenu(runtime.GOOS, app.Menu.GetApplicationMenu(), options))
}

// withOwnMenu gives a window on Linux a copy of the application menu for its bar. Wails 3.1.0 on GTK4 empties and
// refills the menu a window is shown with. Under a bar that is already shown, GTK keeps the item that was active, and
// the next pointer that leaves that bar reads freed memory: opening Report a Problem or Settings from the menu ended
// the app. A copy is refilled under no bar. Its items act as the menu's do, and the accelerators are bound by the names
// of the actions, which the copy shares, so a change of bindings reaches every window.
func withOwnMenu(goos string, menu *application.Menu, options application.WebviewWindowOptions) application.WebviewWindowOptions {
	if goos == "linux" && menu != nil && options.UseApplicationMenu && options.Linux.Menu == nil {
		options.Linux.Menu = menu.Clone()
	}
	return options
}

// newRegistryWindow is never called in this build: it shows native windows.
func newRegistryWindow(*application.App, *application.WebviewWindow, windowSpec, windowEventSink) nativeWindow {
	return nil
}
