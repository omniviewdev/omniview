package plugin

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	"github.com/omniviewdev/plugin-sdk/pkg/types/capability"
)

// What a recovery sets aside is a person's: they are told where it is, it goes when they say, and it goes with the plugin's uninstall.

// removed is a host on which a person has removed a held-back plugin, beside what was set aside of another plugin whose id begins the same.
func removed(t *testing.T) (*cutHost, string) {
	t.Helper()
	h, recovery := updateWithDataMoved(t)
	require.NoError(t, h.pm.pluginsRoot.RemoveAll(filepath.Join(recovery.Stage, "previous")))
	require.NoError(t, h.start())
	_, err := h.pm.ResolveInterruptedInstall(cutPlugin, false)
	require.NoError(t, err)
	other := keptPrefix + cutPlugin + "-extra-AAAA"
	require.NoError(t, h.pm.pluginsRoot.MkdirAll(other, 0o700))
	return h, other
}

func keptIDs(t *testing.T, h *cutHost) []string {
	t.Helper()
	kept, err := h.pm.ListKeptPluginFiles()
	require.NoError(t, err)
	ids := []string{}
	for _, files := range kept {
		ids = append(ids, files.PluginID)
	}
	return ids
}

func TestAPersonIsToldWhereTheFilesWereKeptAndCanDeleteThem(t *testing.T) {
	h, other := removed(t)

	kept, err := h.pm.ListKeptPluginFiles()

	require.NoError(t, err)
	require.Len(t, kept, 2)
	require.Equal(t, cutPlugin, kept[0].PluginID)
	assert.Equal(t, "Acme", kept[0].Name, "a plugin that is no longer listed is still named")
	require.Len(t, kept[0].Folders, 1)
	assert.FileExists(t, filepath.Join(kept[0].Folders[0], "installed", theirs()[0]))
	require.NoError(t, h.pm.DeleteKeptPluginFiles(cutPlugin))
	assert.NoDirExists(t, kept[0].Folders[0])
	assert.Equal(t, []string{cutPlugin + "-extra"}, keptIDs(t, h))
	assert.True(t, h.exists(other))
}

// An install, an update and an uninstall of a plugin can still move files aside: its kept files are deleted after them.
func TestKeptFilesAreDeletedOnceNothingInstallsThePlugin(t *testing.T) {
	pm := newTestManager(t)
	folder := keptPrefix + "alpha-AAAA"
	require.NoError(t, pm.pluginsRoot.MkdirAll(folder, 0o700))
	installing := pm.installOpsLock("alpha")
	installing.Lock()
	deleted := make(chan error, 1)
	go func() { deleted <- pm.DeleteKeptPluginFiles("alpha") }()
	select {
	case err := <-deleted:
		t.Errorf("the files were deleted while an install runs: %v", err)
	case <-time.After(50 * time.Millisecond):
		assert.DirExists(t, pm.pluginsRoot.ResolvePath(folder))
	}
	installing.Unlock()
	if !t.Failed() {
		require.NoError(t, <-deleted)
	}
	assert.NoDirExists(t, pm.pluginsRoot.ResolvePath(folder))
}

func TestAnUninstallDeletesWhatWasKeptOfThePlugin(t *testing.T) {
	h, other := removed(t)
	require.NoError(t, h.install("3.0.0"))

	_, err := h.pm.UninstallPlugin(cutPlugin)

	require.NoError(t, err)
	assert.Equal(t, []string{cutPlugin + "-extra"}, keptIDs(t, h))
	assert.True(t, h.exists(other))
}

func TestOnlyThePersonsOwnWindowEndsAnInterruptedInstallOrSeesWhatWasKept(t *testing.T) {
	h, recovery := updateWithDataMoved(t)
	h.anotherStage(recovery)
	require.NoError(t, h.start())
	require.NoError(t, h.pm.pluginsRoot.MkdirAll(keptPrefix+cutPlugin+"-AAAA", 0o700))
	elsewhere := &ServiceWrapper{Mgr: h.pm, AuthorizePrivateRegistry: func(context.Context) bool { return false },
		AuthorizeLocalInstall: func(context.Context) bool { return true }}

	_, resolveErr := elsewhere.ResolveInterruptedInstall(t.Context(), cutPlugin, false)
	_, listErr := elsewhere.ListKeptPluginFiles(t.Context())
	deleteErr := elsewhere.DeleteKeptPluginFiles(t.Context(), cutPlugin)

	require.ErrorIs(t, resolveErr, errPersonOnly)
	require.ErrorIs(t, listErr, errPersonOnly)
	require.ErrorIs(t, deleteErr, errPersonOnly)
	assert.True(t, h.exists(keptPrefix+cutPlugin+"-AAAA"))
	assert.Len(t, h.pm.ListPlugins(), 1)

	own := &ServiceWrapper{Mgr: h.pm, AuthorizePrivateRegistry: func(context.Context) bool { return true }}
	_, err := own.ResolveInterruptedInstall(t.Context(), cutPlugin, true)
	require.NoError(t, err)
}

// The guards that keep the start and a person's choice from moving what they must not.

func TestAMarkerThatWasNeverPutInPlaceIsRemoved(t *testing.T) {
	h := newCutHost(t)
	half := archiveRecoveryName(cutPlugin) + unpublished
	require.NoError(t, h.pm.stateRoot.WriteFile(half, []byte("{"), 0o600))

	require.NoError(t, h.start())

	entries, err := h.pm.stateRoot.ReadDir(".")
	require.NoError(t, err)
	for _, entry := range entries {
		assert.NotContains(t, entry.Name(), archiveRecoveryPrefix)
	}
}

func TestNothingOfACommittedUpdateIsDisposedOfWithoutTheNewVersionInPlace(t *testing.T) {
	h, recovery := cutWhere(t, "1.0.0", "2.0.0", func(h *cutHost, recovery *archiveRecovery) bool {
		return recovery.committed && h.exists(recovery.Stage, "previous")
	})
	require.NoError(t, h.pm.pluginsRoot.Rename(cutPlugin, "moved-away"))

	require.NoError(t, h.start())

	assert.True(t, h.exists(recovery.Stage, "previous"))
}

func TestARecoveryWhoseStateCannotBeWrittenIsNotEnded(t *testing.T) {
	h, recovery := updateWithDataMoved(t)
	require.NoError(t, h.pm.stateRoot.MkdirAll(stateFileName+".tmp", 0o700))

	_ = h.start()

	left, err := h.pm.readArchiveRecovery(cutPlugin)
	require.NoError(t, err)
	require.NotNil(t, left, "the marker stays until the inventory says what is installed")
	assert.True(t, h.exists(recovery.Stage, "candidate"))
	require.NoError(t, h.pm.stateRoot.Remove(stateFileName+".tmp"))
	require.NoError(t, h.start())
	h.requireWhole("1.0.0", true)
}

type shutdownRefusing struct{ trackingController }

func (*shutdownRefusing) OnPluginShutdown(string, config.PluginMeta) error {
	return errors.New("the plugin cannot be stopped")
}

func TestAPersonsChoiceMovesNothingWhileThePluginCannotBeStopped(t *testing.T) {
	for name, restore := range map[string]bool{"put back": true, "remove": false} {
		t.Run(name, func(t *testing.T) {
			h, recovery := updateWithDataMoved(t)
			h.anotherStage(recovery)
			require.NoError(t, h.start())
			h.pm.connfullControllers[capability.Resource] = &shutdownRefusing{}
			backend, err := h.pm.backendFactory(config.PluginMeta{}, "")
			require.NoError(t, err)
			h.pm.records[cutPlugin].Backend = backend

			_, err = h.pm.ResolveInterruptedInstall(cutPlugin, restore)

			require.Error(t, err)
			assert.Equal(t, "2.0.0", h.installedVersion())
			assert.True(t, h.exists(recovery.Stage, "previous"))
			assert.Empty(t, h.erased.ids)
		})
	}
}

func TestACommittedUpdateAndAFirstInstallationCanOnlyBeRemoved(t *testing.T) {
	t.Run("committed update", func(t *testing.T) {
		h, recovery := cutWhere(t, "1.0.0", "2.0.0", func(h *cutHost, recovery *archiveRecovery) bool {
			return recovery.committed && h.exists(recovery.Stage, "previous")
		})
		h.anotherStage(recovery)
		h.heldBack(plugintypes.InterruptedRemovable)
	})
	t.Run("first installation", func(t *testing.T) {
		h, _ := refusedFinish(t, func(h *cutHost, recovery *archiveRecovery) bool { return !recovery.committed && h.listedInState() })
		h.heldBack(plugintypes.InterruptedRemovable)
	})
}

func TestPuttingBackDoesNotOverwriteWhatTheVersionBeforeHas(t *testing.T) {
	h, recovery := updateWithDataMoved(t)
	h.anotherStage(recovery)
	own := filepath.Join(recovery.Stage, "previous", "data")
	require.NoError(t, h.pm.pluginsRoot.MkdirAll(own, 0o700))
	require.NoError(t, h.pm.pluginsRoot.WriteFile(filepath.Join(own, "own"), []byte("own"), 0o600))
	require.NoError(t, h.start())

	_, err := h.pm.ResolveInterruptedInstall(cutPlugin, true)

	require.NoError(t, err)
	data, err := h.pm.pluginsRoot.ReadFile(filepath.Join(cutPlugin, "data", "own"))
	require.NoError(t, err)
	assert.Equal(t, "own", string(data))
	assert.Equal(t, theirs()[0], h.kept(theirs()[0]), "the other data is kept")
}
