//go:build !(darwin && cgo && !ios && !server && !purego)

package window

import "github.com/wailsapp/wails/v3/pkg/application"

// holdUntilPainted does nothing: only a macOS web view is known to show its own
// backing before its first frame (present_darwin.go).
func holdUntilPainted(application.Window) {}
