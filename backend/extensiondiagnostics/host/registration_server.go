//go:build server

package host

import (
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// Before the browser event websocket connects, Wails injects its virtual native
// window. It is not the browser caller's identity and must never receive a lease.
func registrationPending(window application.Window) bool {
	return !invocation.IsBrowserPage(window)
}
