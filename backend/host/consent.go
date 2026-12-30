package host

import (
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/organization"
	organizationhost "github.com/omniviewdev/omniview/backend/pkg/organization/host"
	"github.com/omniviewdev/omniview/backend/pkg/plugin"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	"github.com/omniviewdev/omniview/backend/pkg/quit"
	settingsservice "github.com/omniviewdev/omniview/backend/pkg/settings"
	"github.com/omniviewdev/omniview/backend/pkg/visualassets"
	"github.com/omniviewdev/omniview/internal/atscreen"
	"github.com/omniviewdev/omniview/internal/consent"
)

// openAsking makes what asks the person in the consent window: the presenter with its count of open questions, the broker of actions and the endings.
func openAsking(
	app *application.App,
	visualAssets *visualassets.Disk,
	coreSettings *settingsservice.Service,
	resourceController resource.Controller,
	pluginManager *plugin.Manager,
	organized **organization.Service,
) (consent.Presenter, func() int, *actions.Broker, *actions.Endings) {
	presenter := consent.NewPresenter(app, func() consent.Theme {
		return consent.ThemeOf(coreSettings.CategoryValues("appearance"), (*pluginManager).BuiltinTheme)
	}, consent.Connections{
		Tile:        resource.ConnectionTiles(resourceController, visualAssets.Small),
		Environment: organizationhost.Environments(func() *organization.Service { return *organized }),
	})
	presenter, openQuestions := quit.CountQuestions(presenter)
	// A page's question names its plugin as the plugin manager knows it; without a name it says the id.
	broker := actions.NewBroker(presenter, actions.WithPluginNames(func(id string) string {
		meta, _ := (*pluginManager).GetPluginMeta(id)
		return meta.Name
	}), actions.WithPresence(atscreen.Here, atscreen.Awake))
	endings := resourceController.Endings(presenter)

	return presenter, openQuestions, broker, endings
}
