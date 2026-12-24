//go:build !ui_next

package categories

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCurrentFlavourOmitsNextAppearanceSettings(t *testing.T) {
	for _, key := range []string{"windowMaterial", "glassStyle", "chromeOpacity", "contentOpacity", "menuOpacity", "sheetOpacity", "themeMode", "themeDark", "themeLight"} {
		require.NotContains(t, Appearance.Settings, key)
	}
}
