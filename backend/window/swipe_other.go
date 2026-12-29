//go:build !(darwin && cgo && !ios && !server && !purego)

package window

// WatchSwipes does nothing: only macOS has the gesture.
func WatchSwipes() {}
