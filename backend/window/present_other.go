//go:build !(darwin && cgo && !ios && !server && !purego)

package window

import "github.com/wailsapp/wails/v3/pkg/application"

// holdUntilPainted does nothing: only a macOS web view is known to show its own
// backing before its first frame (present_darwin.go).
func holdUntilPainted(application.Window) {}

// endPathPanel does nothing: there the dialog keeps its window from being closed.
func endPathPanel(application.Window) {}

// Present reports whether the window is there for a person: shown or minimised, whatever covers it.
func Present(window application.Window) bool { return window.IsVisible() || window.IsMinimised() }
