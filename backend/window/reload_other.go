//go:build server || android || !linux || !cgo || purego

package window

import "github.com/wailsapp/wails/v3/pkg/application"

// Reload loads the page of window again; bypassCache is Force Reload.
func Reload(window application.Window, bypassCache bool) {
	if bypassCache {
		window.ForceReload()
		return
	}
	window.Reload()
}
