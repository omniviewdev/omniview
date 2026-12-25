package categories

import "github.com/omniviewdev/plugin-sdk/settings"

// Update modes for general.update_mode.
const (
	UpdateModeAutomatic = "automatic"
	UpdateModeCheckOnly = "check_only"
	UpdateModeManual    = "manual"
)

// Ids of the settings added to the general category.
const (
	settingUpdateMode     = "update_mode"
	settingRestoreSession = "restoreSession"
	settingCheckInterval  = "check_interval_hours"
	settingLiveMetrics    = "live_metrics"
	groupMetrics          = "metrics"
	groupUpdates          = "updates"
)

// Choices of general.live_metrics: how often the window reads the values of metrics that it shows.
const (
	LiveMetricsNormal = "normal"
	LiveMetricsSlower = "slower"
	LiveMetricsOff    = "off"
)

// Bounds of general.check_interval_hours: an hour to a week.
const (
	DefaultCheckIntervalHours = 6
	MaxCheckIntervalHours     = 168
)

//nolint:gochecknoglobals // we're providing this as a package level variable
var General = settings.Category{
	ID:          "general",
	Label:       "General",
	Description: "",
	Icon:        "LuSettings2",
	Order:       orderGeneral,
	Groups:      generalGroups(),
	Settings: arrange(map[string]settings.Setting{
		settingUpdateMode: {
			ID:          settingUpdateMode,
			Type:        settings.Text,
			Label:       "Update mode",
			Default:     UpdateModeCheckOnly,
			Description: "",
			Options: []settings.SettingOption{
				{Value: UpdateModeAutomatic, Label: "Automatic", Description: "Download updates in the background and ask to restart"},
				{Value: UpdateModeCheckOnly, Label: "Check only", Description: "Tell you when an update is available. Nothing is downloaded until you ask."},
				{Value: UpdateModeManual, Label: "Manual", Description: "Check only when you ask"},
			},
			Validator: validateUpdateMode,
		},
		settingCheckInterval: {
			ID:          settingCheckInterval,
			Type:        settings.Integer,
			Label:       "Check every",
			Default:     DefaultCheckIntervalHours,
			Description: "",
			Validator:   validateCheckInterval,
		},
		settingRestoreSession: {
			ID:          settingRestoreSession,
			Type:        settings.Toggle,
			Label:       "Reopen tabs on launch",
			Default:     true,
			Description: "",
		},
		settingLiveMetrics: {
			ID:          settingLiveMetrics,
			Type:        settings.Text,
			Label:       "Live metrics",
			Description: "Slower reads once a minute.",
			Default:     LiveMetricsNormal,
			Options: []settings.SettingOption{
				{Value: LiveMetricsNormal, Label: "Normal", Description: ""},
				{Value: LiveMetricsSlower, Label: "Slower", Description: ""},
				{Value: LiveMetricsOff, Label: labelOff, Description: ""},
			},
			Validator: validateLiveMetrics,
		},
		// Language setting
		"language": {
			ID:          "language",
			Type:        settings.Text,
			Label:       "Language",
			Default:     "en",
			Description: "",
			Options: []settings.SettingOption{
				{Value: "en", Label: "English", Description: ""},
				{Value: "es", Label: "Spanish", Description: ""},
			},
		},
	}, generalRows()...),
}
