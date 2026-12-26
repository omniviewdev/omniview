//go:build !server && !mcp && ((linux && !android && cgo && !purego) || windows)

package consent

import (
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// systemDialogShown says whether the main thread, which runs the dialog, still answers.
func systemDialogShown() bool {
	answered := make(chan struct{})
	application.InvokeAsync(func() { close(answered) })
	select {
	case <-answered:
		return true
	case <-time.After(aliveInterval):
		return false
	}
}

// raiseSystemDialog does nothing: Windows keeps the dialog above every window, and Linux lets no program take the front.
func raiseSystemDialog() {}
