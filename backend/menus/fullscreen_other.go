//go:build !(darwin && cgo && !ios && !server && !purego)

package menus

// followFullScreen does nothing: only macOS adds an item of its own to the View menu (fullscreen_darwin.go).
func followFullScreen() {}
