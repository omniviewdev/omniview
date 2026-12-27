package menus

import "unsafe"

// surface is what GTK says of one window of the process.
type surface struct {
	window               unsafe.Pointer
	shown, active, modal bool
}

// frontSurface is the window a menu's item or key was used in, of all the windows of the process: the active one, a
// dialog's too. GTK may call none active with the keyboard in one, as under some window managers after a start; then
// current, which Wails names, if it is on screen, or another that is. It is nil where a modal dialog is up and nothing
// is active, and where no window is on screen.
//
// Wails' name for the current window is not enough: until a window was focused anew it names the newest one, the
// Settings window that waits hidden.
func frontSurface(all []surface, current unsafe.Pointer) unsafe.Pointer {
	var named, first unsafe.Pointer
	modal := false
	for _, window := range all {
		if !window.shown {
			continue
		}
		if window.active {
			return window.window
		}
		modal = modal || window.modal
		if window.window == current {
			named = current
		}
		if first == nil {
			first = window.window
		}
	}
	switch {
	case modal:
		return nil
	case named != nil:
		return named
	default:
		return first
	}
}
