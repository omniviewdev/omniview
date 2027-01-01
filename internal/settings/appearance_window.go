package categories

import "github.com/omniviewdev/plugin-sdk/settings"

const (
	themeMode          = "themeMode"
	themeDark          = "themeDark"
	themeLight         = "themeLight"
	transparency       = "transparency"
	tabLabels          = "tabLabels"
	reduceTransparency = "reduceTransparency"
)

const (
	subtleTransparency = 30
	// What a person who never chose sees: the kit's DEFAULT_TRANSPARENCY, for which the themes' styles are made.
	defaultTransparency = 60
)

// withWindowAppearance adds the system theme slots, how much of the desktop the window shows and the tab label format.
func withWindowAppearance(fields map[string]settings.Setting) map[string]settings.Setting {
	// The terminals and code editors take the text size too.
	textSize := fields["textSize"]
	textSize.Description = "Scale interface, terminal and code editor text independently of density."
	fields["textSize"] = textSize
	fields[themeMode] = settings.Setting{
		ID: themeMode, Type: settings.Text, Label: "Theme mode", Default: choiceSystem,
		Description: "Use one theme, or switch between a dark and a light theme with the system appearance. For the colors of earlier versions, choose Fixed, the Void theme and Transparency at Solid.",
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
	step := float64(transparencyStep)
	fields[transparency] = settings.Setting{
		ID: transparency, Type: settings.Integer, Label: "Transparency", Default: defaultTransparency, Step: &step,
		Description: "How much of the desktop shows through the frame and the sidebar. Pages, menus and dialogs stay solid.",
		Keywords:    []string{"glass", "opacity", "translucent", "blur"},
		Options: []settings.SettingOption{
			{Value: 0, Label: "Solid", Description: ""},
			{Value: subtleTransparency, Label: "Subtle", Description: ""},
			{Value: defaultTransparency, Label: "Balanced", Description: ""},
			{Value: int(maxPercent), Label: "Very glassy", Description: ""},
		},
		Validator: func(value any) settings.ValidationResult {
			if share, ok := value.(int); ok && share >= 0 && share <= maxPercent {
				return settings.ValidationResult{Valid: true, Code: "", Message: ""}
			}
			return settings.ValidationResult{Valid: false, Code: "transparency_range", Message: "Choose a transparency from 0 to 100."}
		},
	}
	fields[reduceTransparency] = settings.Setting{
		ID: reduceTransparency, Type: settings.Toggle, Label: "Reduce transparency", Default: false,
		Description: "Draw the window solid, whatever Transparency says. That choice is kept for when this is off.",
	}
	return fields
}
