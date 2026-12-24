package plugin

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
)

func TestNewLocalSelectionDoesNotReplaceAnInstalledPlugin(t *testing.T) {
	pm := newTestManager(t)
	archive := extensionPackage(t, "flux", "")
	folder := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(folder, "plugin.yaml"), []byte(uiOnlyYaml), 0600))
	selection, err := pm.previewLocalPlugin(folder)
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
}
