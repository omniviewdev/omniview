package consent

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestThemeOfNamesTheThemesOfTheApp(t *testing.T) {
	builtin := func(id, scheme string) string { return id + "/" + scheme }
	values := map[string]any{"themeMode": "fixed", "theme": "light", "themeDark": "carbon", "themeLight": "solarized-light"}
	require.Equal(t, Theme{Fixed: "light/", Dark: "", Light: ""}, ThemeOf(values, builtin))
	values["themeMode"] = "system"
	require.Equal(t, Theme{Fixed: "", Dark: "carbon/dark", Light: "solarized-light/light"}, ThemeOf(values, builtin))
	require.Equal(t, Theme{Fixed: "", Dark: "", Light: ""}, ThemeOf(nil, builtin), "a build with no theme setting names none")
}
