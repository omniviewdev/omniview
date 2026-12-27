// Package webkitgtk reaches the WebKitGTK view of a window on Linux, for what Wails 3.1 does not pass on: above all, that
// the web process of the view ended. It holds nothing on another system.
package webkitgtk

// Reason is why a web process ended, with WebKitGTK's own values.
type Reason int

// The reasons of WebKitWebProcessTerminationReason.
const (
	Crashed Reason = iota
	ExceededMemoryLimit
	TerminatedByAPI
)
