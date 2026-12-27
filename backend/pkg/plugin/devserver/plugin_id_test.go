package devserver

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/internal/testexec"
)

// A dev server for `acme` must not start while `Acme` is installed: on a file system that ignores case they are one directory, and the watcher would overwrite the installed manifest and remove its binary. Every start
// ends in startDevServer, which looks at the installed names before it reads or builds anything.
func TestDevServerIsNeverStartedForAnIDThatOnlyDiffersInCaseFromAnInstalledPlugin(t *testing.T) {
	ran := filepath.Join(t.TempDir(), "ran")
	tools := t.TempDir()
	for _, tool := range []string{"pnpm", "node", "go", "vite"} {
		require.NoError(t, testexec.WriteFile(filepath.Join(tools, tool), []byte("#!/bin/sh\ntouch "+ran+"\nexit 1\n"), 0700))
	}
	t.Setenv("PATH", tools+string(os.PathListSeparator)+os.Getenv("PATH"))
	mgr := newTestManager(t)
	installed := mgr.pluginsRoot.ResolvePath("Acme")
	require.NoError(t, os.MkdirAll(filepath.Join(installed, "bin"), 0700))
	manifest := []byte("id: Acme\nname: Installed\nversion: 1.0.0\ncapabilities:\n  - ui\n")
	require.NoError(t, os.WriteFile(filepath.Join(installed, "plugin.yaml"), manifest, 0600))
	require.NoError(t, os.WriteFile(filepath.Join(installed, "bin", "plugin"), []byte("binary"), 0700))
	source := managedSourceFixture(t, "acme")
	mgr.pluginRef = &mockPluginRef{devMode: true, devPath: source}

	_, err := mgr.StartDevServerForPath("acme", source)
	require.ErrorContains(t, err, "Another installed plugin uses this folder name. Uninstall it first.")
	_, err = mgr.StartDevServer("acme")
	require.ErrorContains(t, err, "Another installed plugin uses this folder name.")

	after, readErr := os.ReadFile(filepath.Join(installed, "plugin.yaml"))
	require.NoError(t, readErr)
	require.Equal(t, manifest, after, "the installed manifest is as it was")
	require.FileExists(t, filepath.Join(installed, "bin", "plugin"))
	require.NoFileExists(t, ran)
	require.False(t, mgr.IsManaged("acme"))
}

// Every way to start a dev server (a link, a saved link at startup, the start and restart buttons, the CLI's load) ends in startDevServer. It refuses a plugin id that
// breaks the id rule before it reads the source, builds it or starts Vite or a watcher: a plugin of an earlier release that is linked under such an id is listed as failed
// and nothing of it runs.
func TestDevServerIsNeverStartedForAPluginIDTheRuleRefuses(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX executable fixture")
	}
	for id, sentence := range map[string]string{
		"acme_widgets":          "plugin id must not contain an underscore",
		"omniview":              "plugin id is reserved for the host",
		strings.Repeat("a", 64): "plugin id must be at most 63 bytes",
		"Acme":                  "plugin id must be lower case letters",
	} {
		t.Run(id, func(t *testing.T) {
			ran := filepath.Join(t.TempDir(), "ran")
			tools := t.TempDir()
			for _, tool := range []string{"pnpm", "node", "go", "vite"} {
				require.NoError(t, testexec.WriteFile(filepath.Join(tools, tool), []byte("#!/bin/sh\ntouch "+ran+"\nexit 1\n"), 0700))
			}
			t.Setenv("PATH", tools+string(os.PathListSeparator)+os.Getenv("PATH"))
			mgr := newTestManager(t)
			source := managedSourceFixture(t, id)
			mgr.pluginRef = &mockPluginRef{devMode: true, devPath: source}

			_, err := mgr.StartDevServerForPath(id, source)
			require.ErrorContains(t, err, sentence)
			_, err = mgr.StartDevServer(id)
			require.ErrorContains(t, err, sentence)
			_, err = mgr.RestartDevServer(id)
			require.ErrorContains(t, err, sentence)

			require.False(t, mgr.IsManaged(id))
			require.NoFileExists(t, ran, "no build tool, Vite or watcher was started")
			require.NotContains(t, err.Error(), id, "an id error never holds the id")
		})
	}
}
