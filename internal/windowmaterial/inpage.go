//go:build ui_next && (server || !cgo || purego || (!darwin && !linux) || ios || android || (linux && gtk3))

package windowmaterial

import (
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/plugin"
	"github.com/omniviewdev/omniview/backend/pkg/settings"
)

// Configure keeps a solid native backing on unsupported toolkits, including
// Windows. Server windows exist only in the registry: never run or show them.
func Configure(app *application.App, service *settings.Service, options *application.WebviewWindowOptions, manager plugin.Manager) plugin.ThemeAppearanceConfirmation {
	options.Mac.Backdrop = application.MacBackdropNormal
	projection := newProjection(manager, false)
	return setup(app, service, projection, func() {}, func(string) settings.AppearanceMaterial {
		return projection.inPage()
	})
}
