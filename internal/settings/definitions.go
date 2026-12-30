package categories

import (
	"slices"

	"github.com/omniviewdev/plugin-sdk/settings"
)

// Definitions is the single category source for startup and configured-value UI reads.
// The host initializer copies these definitions before registering them. A build that cannot use a category names its
// ID in unavailable: the category is then left out, so that no window draws it and no value of it is stored.
func Definitions(isDev bool, unavailable ...string) []settings.Category {
	telemetry := Telemetry
	telemetry.Settings = buildTelemetrySettings(isDev)
	categories := []settings.Category{General, Checks, Appearance, Terminal, Editor, Developer, telemetry,
		Extensions, ResourceVisuals, Graph, GraphHistory, Layout, Keymap, Notifications, Network, AgentAccess}
	return slices.DeleteFunc(categories, func(category settings.Category) bool { return slices.Contains(unavailable, category.ID) })
}
