package plugin

import (
	"bytes"
	"context"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/lifecycle"
	"github.com/omniviewdev/omniview/internal/themepack"
)

const exportSourceTheme = `{
	"schema":"omniview.theme/v1","contract":3,"id":"portable","name":"Portable",
	"variants":[{"id":"night","name":"Portable Night","scheme":"dark","extends":"theme:plugin:arctic/arctic/night"}]
}`

func exportFixture(t *testing.T, choose func(context.Context) (string, error)) (*pluginManager, *ThemeService, UserThemeRecord, json.RawMessage) {
	t.Helper()
	pm := newTestManager(t)
	store, err := NewUserThemeStore(pm)
	require.NoError(t, err)
	service := &ThemeService{
		Mgr: pm, UserThemes: store, ChooseUserThemeExportDirectory: choose,
		AuthorizeUserThemes: func(context.Context) bool { return true },
	}
	record, err := service.SaveUserTheme(t.Context(), exportSourceTheme, "")
	require.NoError(t, err)

	// Use the real Arctic paint as the resolved payload, but do not install its
	// source plugin. The archive must be able to start without that owner.
	path := filepath.Join("..", "..", "..", "ui-next", "plugins", "fixture", "theme-pack", themePath)
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	paint := themepack.CacheColors(admitThemeDocument(t, themeOwner, string(raw))[0].Variants[0].Paint, nil)
	// The window leaves these out of what it exports: no theme sets them.
	maps.DeleteFunc(paint, func(role, _ string) bool { return strings.HasPrefix(role, "identity-") })
	portable, err := json.Marshal(map[string]any{
		"schema": "omniview.theme/v1", "contract": 3, "id": "portable", "name": "Portable",
		"variants": []map[string]any{{
			"id": "night", "name": "Portable Night", "scheme": "dark", "contrast": "normal", "colors": paint,
			"material": "opaque-only", "presets": map[string]string{"shape": "round"},
			"syntaxStyle":  map[string]string{"syntax-comment": "bold italic"},
			"pluginColors": map[string]map[string]string{"fixture-a-ok": {"status-crashloop": "#F3A6E8"}},
		}},
	})
	require.NoError(t, err)
	return pm, service, record, portable
}

func TestExportUserThemeInstallsWithoutSourceOwner(t *testing.T) {
	destination := t.TempDir()
	if parent := os.Getenv("OMNIVIEW_TEST_THEME_EXPORT_PARENT"); parent != "" {
		// Optional artifact for the real-window install proof. Never reuse a
		// destination, even when the caller runs the test more than once.
		var err error
		destination, err = os.MkdirTemp(parent, "theme-export-")
		require.NoError(t, err)
	}
	pm, service, saved, portable := exportFixture(t, func(context.Context) (string, error) { return destination, nil })
	folder, err := service.ExportUserTheme(t.Context(), saved.ID, saved.Revision, portable)
	require.NoError(t, err)
	require.Equal(t, filepath.Join(destination, "theme-portable"), folder)
	t.Logf("Exported plugin directory: %s", folder)
	const familyPath = "themes/portable.theme.json"
	var entries []tarEntry
	for _, name := range []string{"plugin.yaml", familyPath} {
		path := filepath.Join(folder, filepath.FromSlash(name))
		data, readErr := os.ReadFile(path)
		require.NoError(t, readErr)
		entries = append(entries, tarEntry{name: name, mode: 0o644, body: string(data)})
	}
	meta, err := pm.InstallPluginFromPath(writeTestTarball(t, entries))
	require.NoError(t, err)
	require.Equal(t, []string{"themes"}, meta.Capabilities)
	info, err := pm.GetPlugin(meta.ID)
	require.NoError(t, err)
	require.Equal(t, string(lifecycle.PhaseRunning), info.Phase)
	pm.recordsMu.RLock()
	variant, _ := pm.themeCandidatesLocked("plugin:theme-portable/portable/night")
	pm.recordsMu.RUnlock()
	require.NotNil(t, variant.variant)
	require.True(t, variant.variant.Paint.NoBuiltinBase)
	require.Equal(t, "#486884", variant.variant.Paint.Colors["accent"])
	require.Equal(t, "#F3A6E8", variant.variant.Paint.Colors["fixture-a-ok.status-crashloop"])
	require.Equal(t, "bold italic", variant.variant.Paint.SyntaxStyle["syntax-comment"])
	require.Equal(t, "round", variant.variant.Paint.Shape)
	require.Equal(t, "opaque-only", variant.variant.Material)

	_, err = service.ExportUserTheme(t.Context(), saved.ID, saved.Revision, portable)
	require.ErrorContains(t, err, "already exists")
	unchanged, err := os.ReadFile(filepath.Join(folder, filepath.FromSlash(familyPath)))
	require.NoError(t, err)
	require.JSONEq(t, string(portable), string(unchanged))
}

func TestExportUserThemeRejectsUnauthorizedAndStaleSources(t *testing.T) {
	destination := t.TempDir()
	_, service, saved, portable := exportFixture(t, func(context.Context) (string, error) {
		t.Fatal("unauthorized export reached the native chooser")
		return "", nil
	})
	service.AuthorizeUserThemes = func(context.Context) bool { return false }
	_, err := service.ExportUserTheme(t.Context(), saved.ID, saved.Revision, portable)
	require.ErrorIs(t, err, errUserThemePermission)

	service.AuthorizeUserThemes = func(context.Context) bool { return true }
	tampered := bytes.Replace(portable, []byte(`"id":"portable"`), []byte(`"id":"somewhere-else"`), 1)
	_, err = service.ExportUserTheme(t.Context(), saved.ID, saved.Revision, tampered)
	require.ErrorContains(t, err, "match the saved family")

	service.ChooseUserThemeExportDirectory = func(ctx context.Context) (string, error) {
		_, renameErr := service.RenameUserTheme(ctx, saved.ID, "New name", saved.Revision)
		return destination, renameErr
	}
	_, err = service.ExportUserTheme(t.Context(), saved.ID, saved.Revision, portable)
	require.ErrorIs(t, err, errUserThemeConflict)
	files, err := os.ReadDir(destination)
	require.NoError(t, err)
	require.Empty(t, files)
}

func TestExportUserThemeRejectsExistingLink(t *testing.T) {
	destination, outside := t.TempDir(), t.TempDir()
	_, service, saved, portable := exportFixture(t, func(context.Context) (string, error) { return destination, nil })
	require.NoError(t, os.Symlink(outside, filepath.Join(destination, "theme-portable")))
	_, err := service.ExportUserTheme(t.Context(), saved.ID, saved.Revision, portable)
	require.ErrorContains(t, err, "already exists")
	files, err := os.ReadDir(outside)
	require.NoError(t, err)
	require.Empty(t, files)
}
