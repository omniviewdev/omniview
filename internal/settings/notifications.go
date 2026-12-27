package categories

import (
	"runtime"

	"github.com/omniviewdev/plugin-sdk/settings"
)

// Bounds of notifications.toastDuration, in seconds.
const (
	DefaultToastSeconds = 8
	MinToastSeconds     = 2
	MaxToastSeconds     = 60
)

const (
	settingToastDuration       = "toastDuration"
	orderNotifications   int32 = 10
	// SettingSystemNotifications says whether the system tells of runs while Omniview is not in front. Only macOS has it.
	SettingSystemNotifications = "system"
	groupActivity              = "activity"
	darwin                     = "darwin"
)

// Notifications holds how the window's own notices are shown. The window reads it.
//
//nolint:gochecknoglobals // host setting declaration
var Notifications = settings.Category{
	ID:          "notifications",
	Label:       "Notifications",
	Description: "",
	Icon:        "LuBell",
	Parent:      pageGeneral,
	Order:       orderNotifications,
	Groups:      notificationGroups(runtime.GOOS),
	Settings:    arrange(notificationSettings(runtime.GOOS), notificationsRows()...),
}

func notificationGroups(system string) []settings.Group {
	groups := []settings.Group{{ID: "toasts", Label: "Toasts"}}
	if system == darwin {
		groups = append(groups, settings.Group{ID: groupActivity, Label: "Activity"})
	}
	return numbered(groups)
}

func notificationSettings(system string) map[string]settings.Setting {
	fields := map[string]settings.Setting{
		settingToastDuration: {
			ID:          settingToastDuration,
			Type:        settings.Integer,
			Label:       "Notification duration",
			Description: "Failures and questions stay until closed.",
			Default:     DefaultToastSeconds,
			Validator:   validateToastDuration,
		},
	}
	if system == darwin {
		fields[SettingSystemNotifications] = settings.Setting{
			ID:      SettingSystemNotifications,
			Type:    settings.Toggle,
			Label:   "macOS notifications",
			Default: false,
		}
	}
	return fields
}

func validateToastDuration(value any) settings.ValidationResult {
	seconds, ok := wholeNumber(value)
	if ok && seconds >= MinToastSeconds && seconds <= MaxToastSeconds {
		return settings.ValidationResult{Valid: true, Code: validValueCode, Message: validValueMessage}
	}
	return settings.ValidationResult{Valid: false, Code: "toast_duration", Message: "Enter a whole number of seconds from 2 to 60."}
}
