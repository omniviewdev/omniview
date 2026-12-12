package plugin

import (
	"os"
	"path/filepath"
	"runtime/debug"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/internal/themepack"
)

// A plugin directory without plugin.yaml is reported as 404 "Plugin metadata missing", not
// as a 500: metadata admission must preserve errors.Is(os.ErrNotExist).
func TestLoadPlugin_MissingManifestIsReportedAsNotFound(t *testing.T) {
	pm := newTestManager(t)
	require.NoError(t, pm.pluginsRoot.MkdirAll("no-meta", 0755))

	_, err := pm.LoadPlugin("no-meta", nil)

	var app *apperror.AppError
	require.ErrorAs(t, err, &app)
	require.Equal(t, 404, app.Status)
	require.Equal(t, "Plugin metadata missing", app.Title)
}

// Windows refuses to rename or remove a directory that holds an open file.
// The host must close the confined manifest even when the SDK rejects it.
func TestBundleMetadataLoaderClosesTheManifestOnEveryPath(t *testing.T) {
	descriptors := func() (int, bool) {
		entries, err := os.ReadDir("/dev/fd")
		return len(entries), err == nil
	}
	for name, files := range map[string]map[string]string{
		"a manifest":  {"plugin.yaml": "id: flux\nversion: 1.2.3\n"},
		"an empty":    {"plugin.yaml": ""},
		"not yaml":    {"plugin.yaml": "id: [unterminated\n"},
		"no manifest": {},
	} {
		t.Run(name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "plugin")
			require.NoError(t, os.Mkdir(dir, 0o700))
			for file, content := range files {
				require.NoError(t, os.WriteFile(filepath.Join(dir, file), []byte(content), 0o600))
			}
			previous := debug.SetGCPercent(-1) // no finalizer may close a leaked file during the test
			t.Cleanup(func() { debug.SetGCPercent(previous) })

			before, listed := descriptors()
			for range 4 {
				_, _ = themepack.LoadPluginMetadata(dir)
			}
			if listed {
				after, _ := descriptors()
				require.Equal(t, before, after, "the bundle loader left a file descriptor open")
			}
			require.NoError(t, os.Rename(dir, dir+".renamed"),
				"the plugin directory cannot be renamed while a file in it is open")
		})
	}
}
