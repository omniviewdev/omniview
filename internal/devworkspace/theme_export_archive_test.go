package devworkspace

import (
	"encoding/json"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/themepack"
	"github.com/omniviewdev/plugin-sdk/pkg/theme"
	"github.com/omniviewdev/plugin-sdk/pkg/theme/cli"
)

func TestExportedThemeFolderPackagesAndLints(t *testing.T) {
	g := graphFixture(t, graphFixtureOptions{Stage: graphFixturePlanned})
	plugin := g.workspace.Manifest.Plugins[0]
	const familyPath = "themes/arctic.theme.json"
	fixture := filepath.Join("..", "..", "ui-next", "plugins", "fixture", "theme-pack", filepath.FromSlash(familyPath))
	source, err := os.ReadFile(fixture)
	require.NoError(t, err)
	parsed, err := theme.ParseFamily("arctic", source)
	require.NoError(t, err)
	colors := themepack.CacheColors(parsed.Variants[0], nil)
	// The window leaves these out of what it exports: no theme sets them.
	maps.DeleteFunc(colors, func(role, _ string) bool { return strings.HasPrefix(role, "identity-") })
	portable, err := json.Marshal(map[string]any{
		"schema": "omniview.theme/v1", "contract": 3, "id": "arctic", "name": "Arctic",
		"variants": []map[string]any{{
			"id": "night", "name": "Arctic Night", "scheme": "dark", "contrast": "normal",
			"colors": colors,
		}},
	})
	require.NoError(t, err)
	bundle, err := themepack.PrepareExportBundle("arctic", source, portable)
	require.NoError(t, err)
	folder, err := bundle.WriteDirectory(g.workspace.Root)
	require.NoError(t, err)

	t.Run("strict theme lint", func(t *testing.T) {
		if _, lookupErr := exec.LookPath("node"); lookupErr != nil {
			t.Skip("theme lint requires Node.js")
		}
		report, lintErr := cli.LintPath(t.Context(), folder)
		require.NoError(t, lintErr)
		require.False(t, report.Failed(), "%+v", report.Findings)
	})

	plugin.ID = "theme-arctic"
	for i, repository := range g.workspace.Manifest.Repositories {
		if repository.ID == plugin.RepositoryID {
			g.workspace.Manifest.Repositories[i].Directory = filepath.Base(folder)
			break
		}
	}
	archive, receipt, err := g.PublishPluginArchive(t.Context(), plugin)
	require.NoError(t, err)
	manifest, err := os.ReadFile(filepath.Join(folder, "plugin.yaml"))
	require.NoError(t, err)
	require.Equal(t, map[string][]byte{"plugin.yaml": manifest, familyPath: portable}, readArchiveFiles(t, archive))
	require.Equal(t, []string{"themes"}, receipt.Capabilities)
	require.Empty(t, receipt.BackendSHA256)
}
