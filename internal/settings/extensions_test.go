package categories

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/plugin-sdk/settings"
)

func extensionIDs(t *testing.T, count int) string {
	t.Helper()
	ids := make([]string, count)
	for i := range ids {
		ids[i] = fmt.Sprintf("plugin-%d/offer", i)
	}
	text, err := json.Marshal(ids)
	require.NoError(t, err)
	return string(text)
}

func TestDisabledExtensionsListValidation(t *testing.T) {
	for name, value := range map[string]string{
		"an empty list": "[]",
		"several IDs, with every character a segment may have": `["zeta/tab","acme.cloud/tab-2","1/offer_1"]`,
		"the most it can name":                                 extensionIDs(t, maxDisabledExtensions),
	} {
		t.Run("accepts "+name, func(t *testing.T) {
			assert.True(t, validateDisabledExtensions(value).Valid)
		})
	}

	for name, value := range map[string]string{
		"null":                         "null",
		"an element that is no string": `["acme/tab",1]`,
		"an ID with a space":           `["acme/my tab"]`,
		"a reserved name":              `["acme/constructor"]`,
		"the same ID twice":            `["acme/tab","acme/tab"]`,
		"one ID too many":              extensionIDs(t, maxDisabledExtensions+1),
		"text too long":                "[]" + strings.Repeat(" ", maxDisabledExtensionsBytes-1),
		"a segment too long":           fmt.Sprintf(`["a/%sa"]`, strings.Repeat("a", maxExtensionSegment)),
	} {
		t.Run("refuses "+name, func(t *testing.T) {
			result := validateDisabledExtensions(value)
			assert.False(t, result.Valid)
			assert.Equal(t, "disabled_extensions", result.Code)
		})
	}

	assert.False(t, validateDisabledExtensions(42).Valid, "a value that is no text")
}

func TestExtensionsAreOnUntilAPersonTurnsThemOff(t *testing.T) {
	enabled, disabled := Extensions.Settings[settingExtensionsEnabled], Extensions.Settings[settingExtensionsDisabled]
	assert.Equal(t, settings.Toggle, enabled.Type)
	assert.Equal(t, true, enabled.Default, "nothing is off by default")
	assert.Equal(t, settings.Text, disabled.Type)
	assert.Equal(t, "[]", disabled.Default, "no contribution is off by default")
	assert.Contains(t, enabled.Description, "OMNIVIEW_DISABLE_UI_EXTENSIONS=1", "the setting says that the startup override turns extensions off whatever it says")
	for _, setting := range []settings.Setting{enabled, disabled} {
		assert.False(t, setting.RequiresRestart, "a switch is applied as it is turned, never after a restart")
		assert.False(t, setting.DevOnly, "recovery is not a developer's setting")
		assert.False(t, setting.Sensitive)
	}

	provider := settings.NewProvider(settings.ProviderOpts{PluginSettings: []settings.Category{Extensions}})
	list, err := provider.GetString("extensions.disabled")
	require.NoError(t, err)
	assert.Equal(t, "[]", list)
	require.NoError(t, provider.SetSetting("extensions.disabled", `["acme/tab"]`))
	for _, refused := range []any{`["acme/tab","acme/tab"]`, "not a list", 3} {
		require.Error(t, provider.SetSetting("extensions.disabled", refused), "%v", refused)
	}
	list, err = provider.GetString("extensions.disabled")
	require.NoError(t, err)
	assert.Equal(t, `["acme/tab"]`, list, "a refused list leaves the saved one as it was")
}
