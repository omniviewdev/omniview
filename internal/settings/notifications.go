package categories

import "github.com/omniviewdev/plugin-sdk/settings"

// Bounds of notifications.toastDuration, in seconds.
const (
	DefaultToastSeconds = 8
	MinToastSeconds     = 2
	MaxToastSeconds     = 60
)

const (
	settingToastDuration       = "toastDuration"
	orderNotifications   int32 = 10
)

// Notifications holds how the window's own notices are shown. The window reads it.
//
//nolint:gochecknoglobals,exhaustruct // host setting declaration
var Notifications = settings.Category{
	ID:          "notifications",
	Label:       "Notifications",
	Description: "How the app tells you things",
	Icon:        "LuBell",
	Parent:      pageGeneral,
	Order:       orderNotifications,
	Groups:      []settings.Group{{ID: "toasts", Label: "Toasts", Order: 1}},
	Settings: arrange(map[string]settings.Setting{
		settingToastDuration: {
			ID:          settingToastDuration,
			Type:        settings.Integer,
			Label:       "Notification duration",
			Description: "How long a notice stays on screen before it closes by itself. Failures and notices that ask for a decision stay until you close them.",
			Default:     DefaultToastSeconds,
			Validator:   validateToastDuration,
		},
	}, notificationsRows...),
}

func validateToastDuration(value any) settings.ValidationResult {
	seconds, ok := wholeNumber(value)
	if ok && seconds >= MinToastSeconds && seconds <= MaxToastSeconds {
		return settings.ValidationResult{Valid: true, Code: validValueCode, Message: validValueMessage}
	}
	return settings.ValidationResult{Valid: false, Code: "toast_duration", Message: "Enter a whole number of seconds from 2 to 60."}
}
