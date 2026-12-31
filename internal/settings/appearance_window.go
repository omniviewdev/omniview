package categories

import "github.com/omniviewdev/plugin-sdk/settings"

const (
	themeMode          = "themeMode"
	themeDark          = "themeDark"
	themeLight         = "themeLight"
	glass              = "glass"
	tabLabels          = "tabLabels"
	reduceTransparency = "reduceTransparency"
)

// withWindowAppearance adds the system theme slots, the window's glass and the tab label format.
func withWindowAppearance(fields map[string]settings.Setting) map[string]settings.Setting {
	// The terminals and code editors take the text size too.
	textSize := fields["textSize"]
	textSize.Description = "Scale interface, terminal and code editor text independently of density."
	fields["textSize"] = textSize
	fields[themeMode] = settings.Setting{
		ID: themeMode, Type: settings.Text, Label: "Theme mode", Default: choiceSystem,
		Description: "Use one theme, or switch between a dark and a light theme with the system appearance. For the colors of earlier versions, choose Fixed, the Void theme and Glass off.",
		Options: []settings.SettingOption{
			{Value: "fixed", Label: "Fixed", Description: ""},
			{Value: choiceSystem, Label: "Follow system", Description: ""},
		},
		Validator: validateAppearanceChoice("fixed", choiceSystem),
	}
	fields[themeDark] = settings.Setting{
		ID: themeDark, Type: settings.Text, Label: "Dark theme", Default: "system-dark",
		Description: "Used while the system appearance is dark.",
		Validator:   validateThemeID,
	}
	fields[themeLight] = settings.Setting{
		ID: themeLight, Type: settings.Text, Label: "Light theme", Default: "system-light",
		Description: "Used while the system appearance is light.",
		Validator:   validateThemeID,
	}
	fields[tabLabels] = settings.Setting{
		ID: tabLabels, Type: settings.Text, Label: "Tab labels", Default: "full",
		Description: "How much of a tab's name its tab shows: the full title, the name of the resource without its kind, or the icon alone. A tab's tooltip always says the full name.",
		Options: []settings.SettingOption{
			{Value: "full", Label: "Full", Description: ""},
			{Value: "short", Label: "Short", Description: ""},
			{Value: "icon", Label: "Icon only", Description: ""},
		},
		Validator: validateAppearanceChoice("full", "short", "icon"),
	}
	fields[glass] = settings.Setting{
		ID: glass, Type: settings.Toggle, Label: "Glass", Default: true,
		Description: "Let the desktop show through the frame and the sidebar. Pages are solid.",
	}
	fields[reduceTransparency] = settings.Setting{
		ID: reduceTransparency, Type: settings.Toggle, Label: "Reduce transparency", Default: false,
		Description: "Draw the window solid, whatever Glass says. That choice is kept for when this is off.",
	}
	return fields
}
