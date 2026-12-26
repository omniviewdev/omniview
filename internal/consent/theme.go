package consent

// Theme is the theme of the app, by the ids of the built-in themes: the question is drawn in it, and never with the colors of a plugin.
// Fixed is the one theme, or Dark and Light are the two of an app that follows the system.
type Theme struct {
	Fixed string `json:"fixed,omitempty"`
	Dark  string `json:"dark,omitempty"`
	Light string `json:"light,omitempty"`
}

// ThemeOf reads the theme from the app's appearance settings. builtin is the built-in theme that stands for a chosen one, of the scheme if that is set.
func ThemeOf(appearance map[string]any, builtin func(id, scheme string) string) Theme {
	theme := Theme{Fixed: "", Dark: "", Light: ""}
	chosen := func(key, scheme string) string {
		if id, _ := appearance[key].(string); id != "" {
			return builtin(id, scheme)
		}
		return ""
	}
	if appearance["themeMode"] == "system" {
		theme.Dark, theme.Light = chosen("themeDark", "dark"), chosen("themeLight", "light")
	} else {
		theme.Fixed = chosen("theme", "")
	}
	return theme
}
