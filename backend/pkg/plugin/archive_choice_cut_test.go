package plugin

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
)

// A person's choice to remove a plugin erases its credentials, which cannot be taken back. These tests cut that choice off at every change it makes, and the start that follows it, and require the plugin whole with its
// credentials or gone with them.

// heldUpdate is a host that holds back an update whose files the start could move, and whose process has ended since: a start would now put the version before back.
func heldUpdate(t *testing.T) *cutHost {
	t.Helper()
	h, _ := updateWithDataMoved(t)
	h.backendRecord()
	require.NoError(t, h.start())
	require.NoError(t, h.pm.stateRoot.Remove(pluginPIDFileName))
	return h
}

// heldCopy is a host that holds back an update recorded in another copy of the home.
func heldCopy(t *testing.T) *cutHost {
	t.Helper()
	h, _ := updateWithDataMoved(t)
	h.rewriteMarker(archiveRecoveryName(cutPlugin), otherFiles(t))
	require.NoError(t, h.start())
	return h
}

// uncut ends the cutting of a host's changes.
func (h *cutHost) uncut() {
	h.svc.InterruptChanges(nil)
	h.erased.gone = false
}

// requireRemovedOrWhole requires, after a start, that the plugin is gone with its credentials, or has them and is as it was before the choice.
func (h *cutHost) requireRemovedOrWhole() {
	t := h.t
	t.Helper()
	recovery, err := h.pm.readArchiveRecovery(cutPlugin)
	require.NoError(t, err)
	if len(h.erased.ids) != 0 {
		require.Nil(t, recovery, "the removal is finished")
		require.Empty(t, h.pm.ListPlugins(), "a plugin whose credentials are erased is removed")
		require.False(t, h.listedInState())
		require.False(t, h.exists(cutPlugin))
		for _, name := range theirs() {
			assert.Equal(t, name, h.kept(name), "what a person had is kept")
		}
		return
	}
	if recovery != nil {
		listed := h.pm.ListPlugins()
		require.Len(t, listed, 1)
		require.NotEmpty(t, listed[0].Interrupted, "the person chooses again")
		_, err = h.pm.ResolveInterruptedInstall(cutPlugin, true)
		require.NoError(t, err)
	}
	require.Empty(t, h.erased.ids)
	h.requireWhole("1.0.0", true)
}

func TestARemovalCutOffAtAnyChangeKeepsTheCredentialsOrRemovesThePlugin(t *testing.T) {
	for name, strand := range map[string]func(t *testing.T) *cutHost{"held for a process that ended": heldUpdate, "another copy of the home": heldCopy} {
		counted := strand(t)
		changes := counted.cutAfter(-1)
		_, err := counted.pm.ResolveInterruptedInstall(cutPlugin, false)
		require.NoError(t, err)
		for n := range *changes {
			t.Run(fmt.Sprintf("%s/%d changes", name, n), func(t *testing.T) {
				h := strand(t)
				h.cutAfter(n)
				_, _ = h.pm.ResolveInterruptedInstall(cutPlugin, false)
				h.uncut()

				require.NoError(t, h.start())

				h.requireRemovedOrWhole()
			})
		}
	}
}

// The start that finishes a removal can be cut off too.
func TestTheFinishingOfARemovalCutOffAtAnyChangeIsFinishedByTheStartAfter(t *testing.T) {
	strand := func(t *testing.T) *cutHost {
		h := heldUpdate(t)
		// The host is cut off at the change after the one that erased.
		for n := 0; len(h.erased.ids) == 0; n++ {
			h = heldUpdate(t)
			h.cutAfter(n)
			_, _ = h.pm.ResolveInterruptedInstall(cutPlugin, false)
			h.uncut()
		}
		return h
	}
	counted := strand(t)
	changes := counted.cutAfter(-1)
	require.NoError(t, counted.start())
	for m := range *changes {
		t.Run(fmt.Sprintf("%d changes", m), func(t *testing.T) {
			h := strand(t)
			h.cutAfter(m)
			_ = h.start()
			h.uncut()

			require.NoError(t, h.start())

			h.requireRemovedOrWhole()
		})
	}
}

// foreignUninstall is a host that holds back an uninstall of another copy of the home, of a plugin whose files that copy had staged.
func foreignUninstall(t *testing.T) *cutHost {
	t.Helper()
	h := cutUninstall(t)
	h.rewriteMarker(uninstallRecoveryName(cutPlugin), otherFiles(t))
	h.erased.ids = nil
	require.NoError(t, h.start())
	return h
}

// requireUninstalledOrWhole requires, after a start, that the plugin is gone with its credentials, or that it has both its files and its credentials and still waits for the person.
func (h *cutHost) requireUninstalledOrWhole() {
	t := h.t
	t.Helper()
	recovery, err := h.pm.readUninstallRecovery(cutPlugin)
	require.NoError(t, err)
	if len(h.erased.ids) == 0 {
		require.NotNil(t, recovery, "the files are gone or aside, and the credentials were never erased")
		assert.True(t, h.exists(recovery.Stage, "plugin"), "the files are where the person can still have them removed")
		_, err = h.pm.UninstallPlugin(cutPlugin)
		require.NoError(t, err)
		recovery = nil
	}
	require.Nil(t, recovery, "the uninstall is finished")
	require.NotEmpty(t, h.erased.ids)
	require.Empty(t, h.pm.ListPlugins())
	require.NoError(t, h.install("3.0.0"))
}

func TestAnUninstallOverAnotherCopysMarkerCutOffAtAnyChangeKeepsTheCredentialsOrRemovesThePlugin(t *testing.T) {
	counted := foreignUninstall(t)
	changes := counted.cutAfter(-1)
	_, err := counted.pm.UninstallPlugin(cutPlugin)
	require.NoError(t, err)
	for n := range *changes {
		t.Run(fmt.Sprintf("%d changes", n), func(t *testing.T) {
			h := foreignUninstall(t)
			h.cutAfter(n)
			_, _ = h.pm.UninstallPlugin(cutPlugin)
			h.uncut()

			require.NoError(t, h.start())

			h.requireUninstalledOrWhole()
		})
	}
}

// A copy of the home need not bring the staging as the other host left it.
func TestAnUninstallOverAnotherCopysStagingThatIsNotAsItWasLeft(t *testing.T) {
	for name, change := range map[string]func(h *cutHost, stage string){
		"with a file that was added": func(h *cutHost, stage string) {
			require.NoError(h.t, h.pm.pluginsRoot.WriteFile(filepath.Join(stage, ".DS_Store"), []byte("x"), 0o600))
		},
		"open to others": func(h *cutHost, stage string) {
			require.NoError(h.t, os.Chmod(h.pm.pluginsRoot.ResolvePath(stage), 0o755))
		},
		"missing": func(h *cutHost, stage string) {
			require.NoError(h.t, h.pm.pluginsRoot.RemoveAll(stage))
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := foreignUninstall(t)
			recovery, err := h.pm.readUninstallRecovery(cutPlugin)
			require.NoError(t, err)
			change(h, recovery.Stage)

			_, err = h.pm.UninstallPlugin(cutPlugin)

			require.NoError(t, err)
			h.requireUninstalledOrWhole()
		})
	}
}

func TestAnEraseThatFailsOverAnotherCopysUninstallIsOwedToTheNextStart(t *testing.T) {
	h := foreignUninstall(t)
	h.erased.gone = true
	_, err := h.pm.UninstallPlugin(cutPlugin)
	require.Error(t, err)
	h.erased.gone = false

	require.NoError(t, h.start())

	assert.NotEmpty(t, h.erased.ids, "the start erases what is owed")
	h.requireUninstalledOrWhole()
}

// A removal chosen in one copy of the home is not a choice of another: there the marker holds the plugin back until a person chooses there.
func TestARemovalChosenInAnotherCopyOfTheHomeIsNotFinishedByItself(t *testing.T) {
	h := heldUpdate(t)
	h.erased.gone = true
	_, err := h.pm.ResolveInterruptedInstall(cutPlugin, false)
	require.Error(t, err)
	h.erased.gone = false
	h.rewriteMarker(archiveRecoveryName(cutPlugin), otherFiles(t))

	require.NoError(t, h.start())

	assert.Empty(t, h.erased.ids, "nothing is erased for a choice made elsewhere")
	listed := h.pm.ListPlugins()
	require.Len(t, listed, 1)
	assert.Equal(t, plugintypes.InterruptedRemovable, listed[0].Interrupted)
	assert.True(t, h.exists(cutPlugin), "nothing moved")

	h.erased.gone = true
	_, err = h.pm.ResolveInterruptedInstall(cutPlugin, false)
	require.Error(t, err)
	h.erased.gone = false
	require.NoError(t, h.start())

	assert.NotEmpty(t, h.erased.ids, "the choice made here is finished here")
	h.requireRemovedOrWhole()
}

// keptListed are the folders the host lists as kept of the plugin that hold the file at path.
func (h *cutHost) keptListed(path ...string) []string {
	t := h.t
	t.Helper()
	listed, err := h.pm.ListKeptPluginFiles()
	require.NoError(t, err)
	var holding []string
	for _, files := range listed {
		for _, folder := range files.Folders {
			if _, statErr := os.Stat(filepath.Join(append([]string{folder}, path...)...)); statErr == nil {
				holding = append(holding, folder)
			}
		}
	}
	return holding
}

// foreignUninstallBesideAnInstallation is foreignUninstall where something is in the plugin's place as well, so that what the other copy had staged is moved out of the way.
func foreignUninstallBesideAnInstallation(t *testing.T) *cutHost {
	t.Helper()
	h := foreignUninstall(t)
	require.NoError(t, h.pm.pluginsRoot.MkdirAll(cutPlugin, 0o700))
	return h
}

func TestWhatAnUninstallSetsAsideStaysAndIsListed(t *testing.T) {
	t.Run("what was added to the staging", func(t *testing.T) {
		h := foreignUninstall(t)
		recovery, err := h.pm.readUninstallRecovery(cutPlugin)
		require.NoError(t, err)
		require.NoError(t, h.pm.pluginsRoot.WriteFile(filepath.Join(recovery.Stage, "added"), []byte("x"), 0o600))

		_, err = h.pm.UninstallPlugin(cutPlugin)

		require.NoError(t, err)
		assert.Len(t, h.keptListed("added"), 1)
	})

	t.Run("what was staged beside an installation, however the uninstall is cut", func(t *testing.T) {
		counted := foreignUninstallBesideAnInstallation(t)
		changes := counted.cutAfter(-1)
		_, err := counted.pm.UninstallPlugin(cutPlugin)
		require.NoError(t, err)
		for n := range *changes {
			h := foreignUninstallBesideAnInstallation(t)
			h.cutAfter(n)
			_, _ = h.pm.UninstallPlugin(cutPlugin)
			h.uncut()
			require.NoError(t, h.start())
			if recovery, readErr := h.pm.readUninstallRecovery(cutPlugin); recovery != nil || len(h.erased.ids) == 0 {
				require.NoError(t, readErr)
				_, err = h.pm.UninstallPlugin(cutPlugin)
				require.NoError(t, err, "cut after %d changes", n)
			}

			require.NotEmpty(t, h.erased.ids, "cut after %d changes", n)
			assert.Len(t, h.keptListed("plugin", "plugin.yaml"), 1, "cut after %d changes", n)
		}
	})
}

// What the page lists as kept says which folders the uninstall under way leaves, so that its confirm does not say that they are deleted.
func TestTheKeptListSaysWhichFoldersAPendingUninstallLeaves(t *testing.T) {
	h := foreignUninstall(t)
	recovery, err := h.pm.readUninstallRecovery(cutPlugin)
	require.NoError(t, err)
	require.NoError(t, h.pm.pluginsRoot.WriteFile(filepath.Join(recovery.Stage, "added"), []byte("x"), 0o600))
	require.NoError(t, h.pm.pluginsRoot.MkdirAll(filepath.Join(keptPrefix+cutPlugin+"-EARLIER", "installed"), 0o700))
	h.erased.gone = true
	_, err = h.pm.UninstallPlugin(cutPlugin)
	require.Error(t, err)

	listed, err := h.pm.ListKeptPluginFiles()

	require.NoError(t, err)
	require.Len(t, listed, 1)
	assert.Len(t, listed[0].Folders, 2)
	assert.Equal(t, h.keptListed("added"), listed[0].Stays)
}

// A failed plugin with nothing installed owes its erasure all the same, to the next start too.
func TestAnUninstallWithNothingInstalledOwesItsErasureToTheNextStart(t *testing.T) {
	h := newCutHost(t)
	require.NoError(t, h.install("1.0.0"))
	require.NoError(t, h.pm.pluginsRoot.RemoveAll(cutPlugin))
	_, err := h.pm.ReloadPlugin(cutPlugin)
	require.Error(t, err)
	h.erased.gone = true
	_, err = h.pm.UninstallPlugin(cutPlugin)
	require.Error(t, err)
	h.erased.gone = false

	require.NoError(t, h.start())

	assert.NotEmpty(t, h.erased.ids)
	assert.Empty(t, h.pm.ListPlugins())
	require.NoError(t, h.install("3.0.0"))
}

// leftovers are the files and folders of the state folder and the plugins folder whose names begin with prefix.
func (h *cutHost) leftovers(prefix string) []string {
	t := h.t
	t.Helper()
	var names []string
	for _, root := range []string{h.pm.stateRoot.ResolvePath(""), h.pm.pluginsRoot.ResolvePath("")} {
		entries, err := os.ReadDir(root)
		require.NoError(t, err)
		for _, entry := range entries {
			if strings.HasPrefix(entry.Name(), prefix) {
				names = append(names, entry.Name())
			}
		}
	}
	return names
}

func TestAStartRemovesWhatACutBeforeTheUninstallMarkerLeft(t *testing.T) {
	installed := func() *cutHost {
		h := newCutHost(t)
		require.NoError(t, h.install("1.0.0"))
		return h
	}
	counted := installed()
	changes := counted.cutAfter(-1)
	_, err := counted.pm.UninstallPlugin(cutPlugin)
	require.NoError(t, err)
	for n := range *changes {
		h := installed()
		h.cutAfter(n)
		_, _ = h.pm.UninstallPlugin(cutPlugin)
		h.uncut()

		require.NoError(t, h.start())

		if recovery, readErr := h.pm.readUninstallRecovery(cutPlugin); recovery == nil {
			require.NoError(t, readErr)
			assert.Empty(t, h.leftovers(".uninstall-"), "cut after %d changes", n)
		}
	}
}

// A removal that moves nothing keeps no folder: the page lists what is kept, and a press that is made again would add another.
func TestARemovalThatFailsKeepsNoEmptyFolder(t *testing.T) {
	counted := heldUpdate(t)
	changes := counted.cutAfter(-1)
	_, err := counted.pm.ResolveInterruptedInstall(cutPlugin, false)
	require.NoError(t, err)
	for m := range *changes {
		h := heldUpdate(t)
		asked := 0
		h.svc.InterruptChanges(func() error {
			if asked++; asked == m+1 {
				return errCut
			}
			return nil
		})
		_, _ = h.pm.ResolveInterruptedInstall(cutPlugin, false)
		h.uncut()

		for _, name := range h.leftovers(keptPrefix) {
			entries, readErr := h.pm.pluginsRoot.ReadDir(name)
			require.NoError(t, readErr)
			assert.NotEmpty(t, entries, "change %d failed", m)
		}
	}
}

// A host that dies between making a kept folder and moving into it leaves the folder empty.
func TestAStartRemovesAKeptFolderThatHoldsNothing(t *testing.T) {
	h := newCutHost(t)
	require.NoError(t, h.pm.pluginsRoot.MkdirAll(keptPrefix+cutPlugin+"-AAAA", 0o700))
	require.NoError(t, h.pm.pluginsRoot.MkdirAll(filepath.Join(keptPrefix+cutPlugin+"-BBBB", "installed"), 0o700))

	require.NoError(t, h.start())

	assert.Equal(t, []string{keptPrefix + cutPlugin + "-BBBB"}, h.leftovers(keptPrefix))
}
