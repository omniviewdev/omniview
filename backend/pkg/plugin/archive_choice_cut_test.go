package plugin

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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
