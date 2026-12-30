package host

import (
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/plugin"
	settingsservice "github.com/omniviewdev/omniview/backend/pkg/settings"
	"github.com/omniviewdev/omniview/backend/window"
	"github.com/omniviewdev/omniview/internal/instance"
	"github.com/omniviewdev/omniview/internal/wkperf"
)

// openMainWindow creates the main window from the template that the other windows are made of.
func openMainWindow(
	perf *wkperf.Recorder,
	profile *instance.Profile,
	app *application.App,
	coreSettings *settingsservice.Service,
	pluginManager *plugin.Manager,
	themeService *plugin.ThemeService,
) (application.WebviewWindowOptions, *application.WebviewWindow) {
	windowTemplate := newWindowTemplate(app, coreSettings, (*pluginManager), (*profile), themeService)

	// Create the main window
	mainWindowOptions := windowTemplate
	mainWindowOptions.Name = window.MainWindowName
	mainWindowOptions.Width = DefaultWebviewWidth
	mainWindowOptions.Height = DefaultWebviewHeight
	mainWindowOptions.MinWidth = MinWebviewWidth
	mainWindowOptions.MinHeight = MinWebviewHeight
	perf.Mark("host.window.new.entry")
	mainWindow := window.NewWebviewWindow(app, mainWindowOptions)
	perf.Mark("host.window.new.return")

	return windowTemplate, mainWindow
}
