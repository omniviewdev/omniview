package categories

import (
	"maps"
	"testing"

	"github.com/omniviewdev/plugin-sdk/settings"
	"github.com/stretchr/testify/require"
)

func TestGlassIsOneChoice(t *testing.T) {
	require.Equal(t, true, Appearance.Settings["glass"].Default)
	for _, former := range []string{"windowMaterial", "glassStyle", "chromeOpacity", "contentOpacity", "menuOpacity", "sheetOpacity"} {
		require.NotContains(t, Appearance.Settings, former)
	}
}

// The former choices stay as they were: an earlier version reads them again when a person goes back to it.
func TestTheFormerMaterialBecomesGlass(t *testing.T) {
	for material, want := range map[string]bool{"opaque": false, "translucent": true, "glass": true} {
		former := map[string]any{
			"windowMaterial": material, "glassStyle": "clear", "chromeOpacity": 20, "contentOpacity": 0,
			"menuOpacity": 50, "sheetOpacity": 60, "density": "compact",
		}
		values, changed := MigrateAppearanceValues(former)
		require.True(t, changed)
		wanted := maps.Clone(former)
		wanted["glass"] = want
		require.Equal(t, wanted, values, material)

		values["windowMaterial"] = "opaque"
		values["glass"] = true
		again, changed := MigrateAppearanceValues(values)
		require.False(t, changed, "what is chosen in an earlier version later is its own")
		require.Equal(t, values, again)
	}
	alone := map[string]any{"sheetOpacity": 90}
	values, changed := MigrateAppearanceValues(alone)
	require.False(t, changed)
	require.Equal(t, alone, values, "a person who chose no material has the default")
	values, changed = MigrateAppearanceValues(map[string]any{"glass": false, "theme": "carbon", "themeMode": "system"})
	require.False(t, changed)
	require.Equal(t, map[string]any{"glass": false, "theme": "carbon", "themeMode": "system"}, values)
}

func TestThemeSlotsRejectInvalidValues(t *testing.T) {
	mode := Appearance.Settings["themeMode"]
	require.NoError(t, mode.Validate("fixed"))
	require.NoError(t, mode.Validate("system"))
	require.Error(t, mode.Validate("automatic"))
	for _, key := range []string{"themeDark", "themeLight"} {
		slot := Appearance.Settings[key]
		require.NoError(t, slot.Validate("plugin:unknown/family/variant"))
		require.Error(t, slot.Validate(""))
		require.Error(t, slot.Validate("theme with spaces"))
	}
}

func TestTabLabelsSchema(t *testing.T) {
	setting := Appearance.Settings["tabLabels"]
	require.Equal(t, "full", setting.Default)
	require.Equal(t, []string{"full", "short", "icon"}, optionValues(setting))
	for _, choice := range []string{"full", "short", "icon"} {
		require.NoError(t, setting.Validate(choice))
	}
	for _, invalid := range []any{"unsupported", "", "Full", nil, 1, true} {
		require.Error(t, setting.Validate(invalid))
	}
}

func optionValues(setting settings.Setting) []string {
	values := make([]string, 0, len(setting.Options))
	for _, option := range setting.Options {
		text, _ := option.Value.(string)
		values = append(values, text)
	}
	return values
}
