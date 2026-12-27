package window

import (
	"context"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// FromMainWindow says whether a bound call is from the page of the main native window. A browser tab is never it.
func FromMainWindow(ctx context.Context) bool {
	native, ok := ctx.Value(application.WindowKey).(application.Window)
	if !ok || native.Name() != MainWindowName {
		return false
	}
	browser, valid := callerWindow(ctx, browserWindow)
	return valid && browser == ""
}
