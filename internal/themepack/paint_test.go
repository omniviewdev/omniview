package themepack

import (
	"maps"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/plugin-sdk/pkg/theme"
)

func TestCacheColorsMatchesKitTintRules(t *testing.T) {
	tests := []struct {
		base, tint string
	}{
		{base: "void", tint: "#3D0000"},
		{base: "solarized-dark", tint: "#2E0000"},
		{base: "solarized-light", tint: "#380000"},
	}
	for _, tt := range tests {
		t.Run(tt.base, func(t *testing.T) {
			palette := CacheColors(theme.Variant{Base: tt.base, Colors: map[string]string{
				"data-blue": "#FF0000", "bg-island": "#000000", "tint-red": "#11223344", "demo.signal": "#a0b1c2",
			}}, nil)
			require.Equal(t, tt.tint, palette["tint-blue"])
			require.Equal(t, tt.tint, palette["status-info-tint"])
			require.Equal(t, "#11223344", palette["status-error-tint"], "an inherited explicit tint must win")
			require.Equal(t, "#a0b1c2", palette["demo.signal"])
		})
	}

	alpha := CacheColors(theme.Variant{Base: "void", Colors: map[string]string{
		"data-blue": "#FF000080", "bg-island": "#00000000",
	}}, nil)
	require.Equal(t, "#FF00001F", alpha["tint-blue"])
	require.Equal(t, "#FF00001F", alpha["status-info-tint"])
}

func TestCacheColorsPreservesCuratedBuiltinSwatches(t *testing.T) {
	const id = "solarized-light"
	base := paintVocabulary().Bases[id]
	customized := CacheColors(theme.Variant{Base: id, Colors: map[string]string{
		"fg-secondary": "#596F61", "fg-disabled": base["fg-disabled"],
	}}, nil)
	for _, role := range []string{"ansi-black", "data-gray", "status-running"} {
		require.Equal(t, base[role], customized[role], role)
	}
	require.Equal(t, "#596F61", customized["graph-edge"])

	recolored := CacheColors(theme.Variant{Base: id, Colors: map[string]string{
		"fg-disabled": "#777777", "fg-muted": "#000000", "icon-success": "#365A3D",
	}}, nil)
	require.Equal(t, "#777777", recolored["ansi-black"])
	require.Equal(t, "#000000", recolored["data-gray"])
	require.Equal(t, "#365A3D", recolored["status-running"])
	require.Equal(t, "#C5C0B1", recolored["tint-gray"])
	require.Equal(t, "#C5C0B1", recolored["status-stopped-tint"])
}

func TestCacheColorsResolvesAdditiveShadowInk(t *testing.T) {
	overrides := maps.Clone(paintVocabulary().Bases["void"])
	delete(overrides, "shadow-color")
	root := theme.Variant{Base: "void", NoBuiltinBase: true, Colors: overrides}
	require.Equal(t, "#000000", CacheColors(root, nil)["shadow-color"])

	root.Colors["shadow-color"] = "#66339980"
	require.Equal(t, "#66339980", CacheColors(root, nil)["shadow-color"])
}

func TestCacheColorsCompleteRootDoesNotTakeBuiltinTint(t *testing.T) {
	// A complete root supplies all required roles, but unpinned tints are
	// automatic. Its structural fallback base must not be used for mixing.
	overrides := maps.Clone(paintVocabulary().Bases["solarized-dark"])
	delete(overrides, "tint-blue")
	delete(overrides, "status-info-tint")
	overrides["data-blue"], overrides["bg-island"] = "#FF0000", "#000000"
	palette := CacheColors(theme.Variant{Base: "solarized-dark", NoBuiltinBase: true, Colors: overrides}, nil)
	require.Equal(t, "#3D0000", palette["tint-blue"])
	require.Equal(t, "#3D0000", palette["status-info-tint"])
}
