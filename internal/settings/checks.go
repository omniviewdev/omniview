package categories

import "github.com/omniviewdev/plugin-sdk/settings"

const (
	settingBackgroundChecks       = "background"
	groupBackgroundChecks         = "background"
	orderChecks             int32 = 30
)

// Checks holds what the person decides about the checks of every connection.
//
//nolint:gochecknoglobals // host setting declaration
var Checks = settings.Category{
	ID:          "checks",
	Label:       "Checks",
	Description: "What the app looks for in your connections",
	Icon:        "LuListChecks",
	Parent:      pageGeneral,
	Order:       orderChecks,
	Groups:      []settings.Group{{ID: groupBackgroundChecks, Label: "Background", Order: 1}},
	Settings: arrange(map[string]settings.Setting{
		settingBackgroundChecks: {
			ID:          settingBackgroundChecks,
			Type:        settings.Toggle,
			Label:       "Run checks in the background",
			Description: "Check what your open connections hold and keep what is found. Turning this off stops every read the checks make in the background.",
			Default:     true,
		},
	}, newRow(settingBackgroundChecks, groupBackgroundChecks)),
}
