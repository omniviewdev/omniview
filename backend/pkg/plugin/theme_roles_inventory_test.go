package plugin

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestThemeRoleArchiveAdmissionAndInventory(t *testing.T) {
	packageWithRoles := func(manifest string) string {
		t.Helper()
		return writeTestTarball(t, []tarEntry{
			{name: "plugin.yaml", mode: 0644, body: manifest},
			{name: "assets/entry.js", mode: 0644, body: "page"},
		})
	}
	const manifest = `id: example
version: 1.0.0
name: Example
capabilities: [ui]
accent: {colors: {primary: '#123456'}}
roles:
  - id: retrying
    refines: status-progress
    default: {light: '#112233'}
  - id: outline
    derive: accent
`
	pm := newTestManager(t)
	_, err := pm.InstallPluginFromPath(packageWithRoles(manifest))
	require.NoError(t, err)
	first := listedPlugin(t, pm, "example")
	require.Len(t, first.ThemeRoles, 2)
	require.Equal(t, "status-progress", first.ThemeRoles[0].Refines)
	require.Equal(t, "#112233", first.ThemeRoles[0].Default["light"])
	require.Equal(t, "accent", first.ThemeRoles[1].Derive)
	require.Equal(t, "#123456", first.Metadata.Theme.Colors.Primary)

	invalid := strings.NewReplacer("version: 1.0.0", "version: 2.0.0", "status-progress", "status-progress-tint").Replace(manifest)
	_, err = pm.InstallPluginFromPath(packageWithRoles(invalid))
	require.ErrorContains(t, err, "must name a built-in status ink")
	again := listedPlugin(t, pm, "example")
	require.Equal(t, "1.0.0", again.Metadata.Version)
	require.Equal(t, first.ThemeRoles, again.ThemeRoles)
}
