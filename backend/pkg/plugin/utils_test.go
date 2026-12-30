package plugin

import (
	"archive/tar"
	"compress/gzip"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/registry"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
)

type tarEntry struct {
	name   string
	mode   int64
	dir    bool
	body   string
	binary []byte
	link   string
}

func writeTestTarball(t *testing.T, entries []tarEntry) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "plugin.tar.gz")
	f, err := os.Create(path)
	require.NoError(t, err)
	defer f.Close()

	// Keep a real gzip stream without repeatedly compressing the same executable.
	level := gzip.DefaultCompression
	for _, e := range entries {
		if e.binary != nil {
			level = gzip.NoCompression
			break
		}
	}
	gz, err := gzip.NewWriterLevel(f, level)
	require.NoError(t, err)
	tw := tar.NewWriter(gz)
	for _, e := range entries {
		body := e.binary
		if body == nil {
			body = []byte(e.body)
		}
		hdr := &tar.Header{Name: e.name, Mode: e.mode, Size: int64(len(body)), Typeflag: tar.TypeReg}
		if e.dir {
			hdr.Typeflag = tar.TypeDir
			hdr.Size = 0
		} else if e.link != "" {
			hdr.Typeflag = tar.TypeSymlink
			hdr.Linkname = e.link
			hdr.Size = 0
		}
		require.NoError(t, tw.WriteHeader(hdr))
		if hdr.Typeflag == tar.TypeReg {
			_, err = tw.Write(body)
			require.NoError(t, err)
		}
	}
	require.NoError(t, tw.Close())
	require.NoError(t, gz.Close())
	return path
}

const uiOnlyYaml = "id: flux\nversion: 0.3.0\ncapabilities:\n  - ui\n"
const backendYaml = "id: kubernetes\nversion: 0.3.2\ncapabilities:\n  - resource\n  - ui\n"

func TestCheckTarball_UIOnlyWithoutBinary(t *testing.T) {
	path := writeTestTarball(t, []tarEntry{
		{name: "plugin.yaml", mode: 0644, body: uiOnlyYaml},
		{name: "assets/", mode: 0755, dir: true},
		{name: "assets/entry.js", mode: 0644, body: "export default {}"},
		{name: "bin/", mode: 0755, dir: true},
	})
	assert.NoError(t, checkTarball(path))
}

func TestCheckTarball_BackendWithBinary(t *testing.T) {
	path := writeTestTarball(t, []tarEntry{
		{name: "./plugin.yaml", mode: 0644, body: backendYaml},
		{name: "./bin/plugin", mode: 0755, body: "#!/bin/sh\n"},
	})
	assert.NoError(t, checkTarballForPlatform(path, "plugin", true))
}

func TestCheckTarball_WindowsBinary(t *testing.T) {
	path := writeTestTarball(t, []tarEntry{
		{name: "plugin.yaml", mode: 0644, body: backendYaml},
		{name: "bin/plugin.exe", mode: 0644, body: "windows binary"},
	})
	assert.NoError(t, checkTarballForPlatform(path, "plugin.exe", false))
	assert.ErrorContains(t, checkTarballForPlatform(path, "plugin", true), "missing required binary")
}

func TestCheckTarball_NativeArchiveStartsValidation(t *testing.T) {
	path := writeTestTarball(t, []tarEntry{
		{name: "plugin.yaml", mode: 0644, body: backendYaml},
		{name: "bin/" + plugintypes.BinaryName(), mode: 0755, body: "native binary"},
		{name: "assets/", mode: 0755, dir: true},
	})
	require.NoError(t, checkTarball(path))
	destination := t.TempDir()
	require.NoError(t, unpackPluginArchive(path, destination, "", nil))
	require.NoError(t, validateForStart(config.PluginMeta{Capabilities: []string{"resource", "ui"}}, destination))
}

func TestCheckTarball_BackendMissingBinary(t *testing.T) {
	path := writeTestTarball(t, []tarEntry{
		{name: "plugin.yaml", mode: 0644, body: backendYaml},
	})
	err := checkTarball(path)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "missing required binary")
}

func TestCheckTarball_BinaryNotExecutable(t *testing.T) {
	path := writeTestTarball(t, []tarEntry{
		{name: "plugin.yaml", mode: 0644, body: backendYaml},
		{name: "bin/plugin", mode: 0644, body: "data"},
	})
	err := checkTarballForPlatform(path, "plugin", true)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not executable")
}

func TestCheckTarball_MissingPluginYaml(t *testing.T) {
	path := writeTestTarball(t, []tarEntry{
		{name: "bin/plugin", mode: 0755, body: "#!/bin/sh\n"},
	})
	err := checkTarball(path)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "missing required plugin.yaml")
}

func TestInstallPluginFromPath_UIOnly(t *testing.T) {
	pm := newTestManager(t)
	path := writeTestTarball(t, []tarEntry{
		{name: "plugin.yaml", mode: 0644, body: uiOnlyYaml},
		{name: "assets/", mode: 0755, dir: true},
		{name: "assets/entry.js", mode: 0644, body: "export default {}"},
		{name: "bin/", mode: 0755, dir: true},
	})

	meta, err := pm.InstallPluginFromPath(path)
	require.NoError(t, err)
	assert.Equal(t, "flux", meta.ID)
	assert.FileExists(t, filepath.Join(pm.pluginsRoot.ResolvePath("flux"), "assets", "entry.js"))
	assert.FileExists(t, path, "install must preserve the caller-owned archive")
}

// truncatedManifestTarball is a download cut off inside plugin.yaml: a valid
// gzip stream whose tar entry ends before its declared size.
func truncatedManifestTarball(t *testing.T) string {
	t.Helper()
	manifest := uiOnlyYaml + "description: " + strings.Repeat("x", 4096) + "\n"
	path := filepath.Join(t.TempDir(), "plugin.tar.gz")
	f, err := os.Create(path)
	require.NoError(t, err)
	defer f.Close()

	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	require.NoError(t, tw.WriteHeader(&tar.Header{
		Name: pluginMetaFile, Mode: 0644, Size: int64(len(manifest)), Typeflag: tar.TypeReg,
	}))
	_, err = tw.Write([]byte(manifest[:len(manifest)/2]))
	require.NoError(t, err)
	require.NoError(t, gz.Close())
	return path
}

func TestLocalInstallManifestRefusal(t *testing.T) {
	pm := newTestManager(t)
	const invalid = "id: flux\nauthor:\n  nick: private-value\n"
	folder := devSourceFixture(t, invalid)
	archive := writeTestTarball(t, []tarEntry{{name: pluginMetaFile, mode: 0644, body: invalid}})
	_, folderErr := pm.previewLocalPlugin(folder)
	_, fileErr := pm.installPickedFile(t.Context(), archive, nil)
	for _, err := range []error{folderErr, fileErr} {
		var problem *apperror.AppError
		require.ErrorAs(t, err, &problem)
		require.Equal(t, "INVALID_PLUGIN_MANIFEST", problem.Code)
		require.Contains(t, problem.Detail, "line 3")
		require.Contains(t, problem.Detail, "author.nick")
		require.NotContains(t, problem.Detail, "private-value")
	}
}

func TestInstallPluginFromPath_ManifestErrorIsNotCorruption(t *testing.T) {
	retiredKey := writeTestTarball(t, []tarEntry{
		{name: "plugin.yaml", mode: 0644, body: uiOnlyYaml + "theme:\n  colors:\n    primary: \"#112233\"\n"},
		{name: "assets/", mode: 0755, dir: true},
		{name: "assets/entry.js", mode: 0644, body: "export default {}"},
	})
	for _, tc := range []struct {
		name, archive, title, detail, suggestion string
	}{
		{
			name: "manifest uses a retired key", archive: retiredKey, title: registry.NoVersionYet,
			detail: `plugin manifest key "theme" has been renamed to "accent"`, suggestion: "built for this Omniview release",
		},
		{
			name: "archive ends inside plugin.yaml", archive: truncatedManifestTarball(t), title: "Corrupt plugin package",
			detail: "unexpected EOF", suggestion: "Re-download",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pm := newTestManager(t)
			_, err := pm.InstallPluginFromPath(tc.archive)

			var problem *apperror.AppError
			require.ErrorAs(t, err, &problem)
			assert.Equal(t, apperror.TypeValidation, problem.Type)
			assert.Equal(t, http.StatusUnprocessableEntity, problem.Status)
			assert.Equal(t, tc.title, problem.Title)
			assert.Contains(t, problem.Detail, tc.detail)
			require.Len(t, problem.Suggestions, 1)
			assert.Contains(t, problem.Suggestions[0], tc.suggestion)
			assert.NoDirExists(t, pm.pluginsRoot.ResolvePath("flux"))
		})
	}
}
