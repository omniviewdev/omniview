package categories

import (
	"maps"
	"testing"

	"github.com/omniviewdev/plugin-sdk/settings"
	"github.com/stretchr/testify/require"
)

func TestTransparencyIsOneChoice(t *testing.T) {
	setting := Appearance.Settings["transparency"]
	require.Equal(t, 60, setting.Default)
	require.Equal(t, settings.DisplaySlider, setting.Display)
	for _, place := range setting.Options {
		require.NoError(t, setting.Validate(place.Value), place.Label)
		share, _ := place.Value.(int)
		require.Zero(t, share%5, "a named place that the slider cannot reach: %s", place.Label)
	}
	for _, invalid := range []any{-1, 101, 2.5, "60", nil, true} {
		require.Error(t, setting.Validate(invalid), "%v", invalid)
	}
	for _, former := range []string{"glass", "windowMaterial", "glassStyle", "chromeOpacity", "contentOpacity", "menuOpacity", "sheetOpacity"} {
		require.NotContains(t, Appearance.Settings, former)
	}
}

// The former choices stay as they were: an earlier version reads them again when a person goes back to it.
func TestTheFormerWindowBecomesTheNearestTransparency(t *testing.T) {
	for name, test := range map[string]struct {
		former map[string]any
		want   any // nothing: the default
	}{
		"nothing was said":                {map[string]any{"chromeOpacity": 20, "glassStyle": "clear"}, nil},
		"solid":                           {map[string]any{"windowMaterial": "opaque", "chromeOpacity": 20}, 0},
		"translucent, as it came":         {map[string]any{"windowMaterial": "translucent"}, nil},
		"translucent, as clear as it got": {map[string]any{"windowMaterial": "translucent", "chromeOpacity": 0}, 40},
		"glass, as it came":               {map[string]any{"windowMaterial": "glass"}, nil},
		"glass, stored as it came":        {map[string]any{"windowMaterial": "glass", "glassStyle": "regular", "chromeOpacity": 62.0}, nil},
		"glass, with a cover by hand":     {map[string]any{"windowMaterial": "glass", "chromeOpacity": 61}, 45},
		"glass, as clear as it got":       {map[string]any{"windowMaterial": "glass", "chromeOpacity": 0}, 100},
		"glass under a full cover":        {map[string]any{"windowMaterial": "glass", "chromeOpacity": 100.0}, 0},
		"glass under nearly a full one":   {map[string]any{"windowMaterial": "glass", "chromeOpacity": 99}, 5},
		"clear glass":                     {map[string]any{"windowMaterial": "glass", "glassStyle": "clear"}, 100},
		"clear glass, mostly covered":     {map[string]any{"windowMaterial": "glass", "glassStyle": "clear", "chromeOpacity": 80}, 50},
		"a cover that is no number":       {map[string]any{"windowMaterial": "glass", "chromeOpacity": "thin"}, nil},
		"a cover that is no share":        {map[string]any{"windowMaterial": "glass", "chromeOpacity": -40}, 100},
		"a material that is none":         {map[string]any{"windowMaterial": 7}, nil},
		"the switch, off":                 {map[string]any{"glass": false}, 0},
		"the switch, on":                  {map[string]any{"glass": true}, nil},
		"the switch off, after glass":     {map[string]any{"glass": false, "windowMaterial": "glass"}, 0},
		"the switch on, after solid":      {map[string]any{"glass": true, "windowMaterial": "opaque"}, nil},
		"the switch on, after clear":      {map[string]any{"glass": true, "windowMaterial": "glass", "glassStyle": "clear", "chromeOpacity": 30}, 100},
	} {
		t.Run(name, func(t *testing.T) {
			test.former["density"] = "compact"
			before := maps.Clone(test.former)
			values, changed := MigrateAppearanceValues(test.former)
			require.Equal(t, before, test.former, "the migration changed its input")
			require.Equal(t, test.want != nil, changed)
			wanted := maps.Clone(before)
			if test.want != nil {
				wanted["transparency"] = test.want
			}
			require.Equal(t, wanted, values)

			if test.want == nil {
				return
			}
			values["windowMaterial"], values["glass"] = "translucent", true
			again, changed := MigrateAppearanceValues(values)
			require.False(t, changed, "what is chosen in an earlier version later is its own")
			require.Equal(t, values, again)
		})
	}
}

func TestTransparencyStandsOnAStepOfItsSlider(t *testing.T) {
	for stored, want := range map[any]any{62: 60, 63.0: 65, 1: 0, 98: 100} {
		values, changed := MigrateAppearanceValues(map[string]any{"transparency": stored})
		require.True(t, changed)
		require.Equal(t, want, values["transparency"], "%v", stored)
	}
	for _, kept := range []any{0, 60, 60.0, 100.0, -1, 101, 2.5, "62", nil} {
		values, changed := MigrateAppearanceValues(map[string]any{"transparency": kept})
		require.False(t, changed, "%v", kept)
		require.Equal(t, kept, values["transparency"])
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
