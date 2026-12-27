//go:build server || android || !linux || !cgo || purego || gtk3

package menus

import "github.com/wailsapp/wails/v3/pkg/application"

// keepPageFocus does nothing here: macOS, Windows and GTK3 give the page the keyboard again as their menus close.
func keepPageFocus(application.Window) {}

// windowInFront is the window Wails names: on macOS none while a panel has the keyboard. Windows and GTK3 are not
// asked more.
func windowInFront(app *application.App) application.Window { return app.Window.Current() }
