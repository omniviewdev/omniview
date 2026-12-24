//go:build ui_next

package categories

import (
	"math"
	"testing"

	"github.com/omniviewdev/plugin-sdk/settings"
	"github.com/stretchr/testify/require"
)

func TestMaterialSchema(t *testing.T) {
	for key, choices := range map[string][]string{
		"windowMaterial": {"opaque", "translucent", "glass"}, "glassStyle": {"regular", "clear"},
	} {
		setting := Appearance.Settings[key]
		require.Equal(t, choices[0], setting.Default)
		for _, choice := range choices {
			require.NoError(t, setting.Validate(choice))
		}
		require.Error(t, setting.Validate("unsupported"))
	}
	for key, value := range map[string]int{"chromeOpacity": 62, "contentOpacity": 94, "menuOpacity": 90, "sheetOpacity": 96} {
		setting := Appearance.Settings[key]
		require.Equal(t, value, setting.Default)
		for _, valid := range []any{0, 100, float64(72)} {
			require.NoError(t, setting.Validate(valid))
		}
		for _, invalid := range []any{-1, 101, 2.5, math.NaN(), math.Inf(1), nil, "70", true} {
			require.Error(t, setting.Validate(invalid))
		}
	}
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

func TestSurfaceOpacitiesAreLockedWhileTheWindowIsOpaque(t *testing.T) {
	for _, key := range []string{"chromeOpacity", "contentOpacity", "menuOpacity", "sheetOpacity"} {
		setting := Appearance.Settings[key]
		require.NotNil(t, setting.EnabledWhen, key)
		require.Equal(t, "windowMaterial", setting.EnabledWhen.Setting, key)
		require.Equal(t, []any{"translucent", "glass"}, setting.EnabledWhen.In, key)
		require.Equal(t, "Requires a translucent material.", setting.DisabledReason, key)
	}
}
