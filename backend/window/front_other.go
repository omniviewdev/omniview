//go:build server || android || !linux || !cgo || purego || gtk3

package window

import "github.com/wailsapp/wails/v3/pkg/application"

// InFront is the window Wails names: on macOS none while a panel has the keyboard. Windows and GTK3 are not asked more.
func InFront(app *application.App) application.Window { return app.Window.Current() }
