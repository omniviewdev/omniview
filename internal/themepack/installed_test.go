package themepack

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const earlierTheme = "theme:\n  colors:\n    primary: \"#336699\"\n"

func TestAnInstalledManifestOfAnEarlierHostSaysTheEditsThatWereMade(t *testing.T) {
	for name, tc := range map[string]struct {
		manifest     string
		edits        []string
		capabilities []string
	}{
		"theme":            {"id: a\ncapabilities: [ui]\n" + earlierTheme, []string{"`theme` read as `accent`"}, []string{"ui"}},
		"tools":            {"id: a\ncapabilities: [ui, tools]\n", []string{"capability `tools` read as `settings`"}, []string{"ui", "settings"}},
		"tools beside one": {"id: a\ncapabilities: [settings, tools]\n", []string{"capability `tools` left out"}, []string{"settings"}},
		"both": {
			"id: a\ncapabilities: [ui, tools]\n" + earlierTheme,
			[]string{"`theme` read as `accent`", "capability `tools` read as `settings`"}, []string{"ui", "settings"},
		},
		"neither": {"id: a\ncapabilities: [ui]\n", nil, []string{"ui"}},
	} {
		t.Run(name, func(t *testing.T) {
			manifest, err := DecodeInstalled([]byte(tc.manifest))

			require.NoError(t, err)
			assert.Equal(t, tc.edits, manifest.Retired)
			assert.Equal(t, tc.capabilities, manifest.Meta.Capabilities)
		})
	}
}

func TestAnInstalledManifestThatStaysRefusedKeepsTheFirstRefusal(t *testing.T) {
	for name, manifest := range map[string]string{
		"an accent beside the theme": "id: a\n" + earlierTheme + "accent:\n  colors:\n    primary: \"#000000\"\n",
		"a second fault":             "id: a\ncapabilities: [ui, bogus]\n" + earlierTheme,
	} {
		t.Run(name, func(t *testing.T) {
			_, first := DecodeManifest([]byte(manifest))
			require.Error(t, first)

			_, err := DecodeInstalled([]byte(manifest))

			require.EqualError(t, err, first.Error())
		})
	}
}

func TestAThemePackOfAnEarlierHostStillMatchesItsPaintSource(t *testing.T) {
	dir := t.TempDir()
	declaration := validDeclaration + earlierTheme
	require.NoError(t, os.WriteFile(filepath.Join(dir, manifestName), []byte(declaration), 0o600))
	require.NoError(t, os.Mkdir(filepath.Join(dir, "themes"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, filepath.FromSlash(familyPath)), []byte(validFamily), 0o600))
	root, err := os.OpenRoot(dir)
	require.NoError(t, err)
	defer root.Close()
	installed, err := DecodeInstalled([]byte(declaration))
	require.NoError(t, err)

	assert.True(t, MatchesPaintSource(root, installed.Meta, false, familyPath, []byte(validFamily)))
	assert.False(t, MatchesPaintSource(root, installed.Meta, true, familyPath, []byte(validFamily)), "a linked source is held to the strict loader")
}
