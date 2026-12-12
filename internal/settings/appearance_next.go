//go:build ui_next

package categories

import "github.com/omniviewdev/plugin-sdk/settings"

const (
	themeMode      = "themeMode"
	themeDark      = "themeDark"
	themeLight     = "themeLight"
	windowMaterial = "windowMaterial"
	glassStyle     = "glassStyle"
	tabLabels      = "tabLabels"
	fullOpacity    = 100
)

// The current shell enumerates every setting the host supplies. Only the next
// shell supports system theme slots, window materials, and the tab label format.
func withNextAppearance(fields map[string]settings.Setting) map[string]settings.Setting {
	fields[themeMode] = settings.Setting{
		ID: themeMode, Type: settings.Text, Label: "Theme mode", Default: "fixed",
		Options: []settings.SettingOption{
			{Value: "fixed", Label: "Fixed", Description: ""},
			{Value: "system", Label: "Follow System", Description: ""},
		},
		Validator: validateAppearanceChoice("fixed", "system"),
	}
	fields[themeDark] = settings.Setting{
		ID: themeDark, Type: settings.Text, Label: "Dark theme", Default: "void",
		Validator: validateThemeID,
	}
	fields[themeLight] = settings.Setting{
		ID: themeLight, Type: settings.Text, Label: "Light theme", Default: "light",
		Validator: validateThemeID,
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
	fields[windowMaterial] = settings.Setting{
		ID: windowMaterial, Type: settings.Text, Label: "Material", Default: "opaque",
		Options: []settings.SettingOption{
			{Value: "opaque", Label: "Opaque", Description: ""},
			{Value: "translucent", Label: "Translucent", Description: ""},
			{Value: "glass", Label: "Liquid Glass", Description: ""},
		},
		Validator: validateAppearanceChoice("opaque", "translucent", "glass"),
	}
	fields[glassStyle] = settings.Setting{
		ID: glassStyle, Type: settings.Text, Label: "Glass style", Default: "regular",
		Options: []settings.SettingOption{
			{Value: "regular", Label: "Regular", Description: ""},
			{Value: "clear", Label: "Clear", Description: ""},
		},
		Validator: validateAppearanceChoice("regular", "clear"),
	}
	for _, surface := range [...]struct {
		id, label string
		opacity   int
	}{
		{"chromeOpacity", "Window chrome", 62},
		{"contentOpacity", "Content", 94},
		{"menuOpacity", "In-app menus", 90},
		{"sheetOpacity", "Sheets and dialogs", 96},
	} {
		fields[surface.id] = settings.Setting{
			ID: surface.id, Type: settings.Integer, Label: surface.label, Default: surface.opacity,
			Validator: validateSurfaceOpacity,
		}
	}
	return fields
}

func validateSurfaceOpacity(value any) settings.ValidationResult {
	// The SDK normalizes JSON numbers and rejects fractional or non-finite integers first.
	n, ok := value.(int)
	if !ok || n < 0 || n > fullOpacity {
		return settings.ValidationResult{Valid: false, Code: "opacity_range", Message: "Choose a percentage from 0 to 100."}
	}
	return settings.ValidationResult{Valid: true, Code: "", Message: ""}
}
