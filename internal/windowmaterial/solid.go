//go:build !darwin || server || !cgo || purego || ios

package windowmaterial

import (
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/plugin"
	"github.com/omniviewdev/omniview/backend/pkg/settings"
)

// Configure keeps every window solid where the system has no material for one that is measured to be readable: everywhere
// but on a Mac. Server windows exist only in the registry: never run or show them.
func Configure(app *application.App, service *settings.Service, options *application.WebviewWindowOptions, manager plugin.Manager) plugin.ThemeAppearanceConfirmation {
	options.Mac.Backdrop = application.MacBackdropNormal
	backWebViews(app, options)
	projection := newProjection(manager, false)
	return setup(app, service, projection, func() {}, func(string) settings.AppearanceMaterial {
		return projection.solid()
	})
}
