package plugin

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
)

func TestNewLocalSelectionDoesNotReplaceAnInstalledPlugin(t *testing.T) {
	for _, dev := range []bool{false, true} {
		name := "archive"
		if dev {
			name = "folder"
		}
		t.Run(name, func(t *testing.T) {
			pm := newTestManager(t)
			archive := extensionPackage(t, "flux", "")
			path := archive
			if dev {
				path = t.TempDir()
				require.NoError(t, os.WriteFile(filepath.Join(path, "plugin.yaml"), []byte(uiOnlyYaml), 0600))
			}
			selection, err := pm.previewLocalPlugin(path, dev)
			require.NoError(t, err)
			// A normal install completed in a different window after the preview.
			_, err = pm.InstallPluginFromPath(archive)
			require.NoError(t, err)
			before, err := pm.SetPluginEnabled("flux", false)
			require.NoError(t, err)

			err = pm.InstallNewLocalPlugin(selection.Token)
			var problem *apperror.AppError
			require.ErrorAs(t, err, &problem)
			require.Equal(t, apperror.TypePluginSelectionChanged, problem.Type)
			after, err := pm.GetPlugin("flux")
			require.NoError(t, err)
			require.Equal(t, before.Revision, after.Revision)
			require.False(t, after.Enabled)
		})
	}
}

func TestNewLocalArchiveRejectsChangedBytesAndLeavesOtherSelectionValid(t *testing.T) {
	pm := newTestManager(t)
	original := extensionPackage(t, "flux", "")
	before, err := pm.previewLocalPlugin(original, false)
	require.NoError(t, err)
	other, err := pm.previewLocalPlugin(extensionPackage(t, "delta", ""), false)
	require.NoError(t, err)

	changed := extensionPackage(t, "flux", "", tarEntry{name: "assets/changed.js", mode: 0644, body: "different package"})
	data, err := os.ReadFile(changed)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(original, data, 0600))
	var problem *apperror.AppError
	require.ErrorAs(t, pm.InstallNewLocalPlugin(before.Token), &problem)
	require.Equal(t, apperror.TypePluginSelectionChanged, problem.Type)
	_, err = pm.GetPlugin("flux")
	require.Error(t, err)
	require.NoError(t, pm.InstallNewLocalPlugin(other.Token))
	_, err = pm.GetPlugin("delta")
	require.NoError(t, err)
	require.ErrorContains(t, pm.InstallNewLocalPlugin(other.Token), "Local plugin selection changed")
}
