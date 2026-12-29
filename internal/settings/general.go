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
	settingWhatsNew       = "whats_new"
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

// Choices of general.whats_new: when the What's new page opens by itself after an update.
const (
	WhatsNewLarge  = "large"
	WhatsNewAlways = "always"
	WhatsNewNever  = "never"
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
		settingWhatsNew: {
			ID:          settingWhatsNew,
			Type:        settings.Text,
			Label:       "What’s new",
			Default:     WhatsNewLarge,
			Description: "",
			Options: []settings.SettingOption{
				{Value: WhatsNewLarge, Label: "After large updates", Description: "Open the page after a large update, and show a notice after others"},
				{Value: WhatsNewAlways, Label: "After every update", Description: "Open the page after every update"},
				{Value: WhatsNewNever, Label: "Never", Description: "Show a notice only when an update leaves something for you to do"},
			},
			Validator: validateWhatsNew,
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
			Description: "",
			Default:     LiveMetricsNormal,
			Options: []settings.SettingOption{
				{Value: LiveMetricsNormal, Label: "Every 15 s", Description: ""},
				{Value: LiveMetricsSlower, Label: "Every minute", Description: ""},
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
