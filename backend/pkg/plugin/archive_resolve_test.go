package plugin

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/lifecycle"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
)

// Where the start cannot judge what an installation that was cut off left, it moves nothing: the plugin stays held back, and a person ends it, by putting the version before back or by removing the plugin.

// cutWhere cuts the installation off at the first change after which what is left is what holds asks for.
func cutWhere(t *testing.T, from, to string, holds func(h *cutHost, recovery *archiveRecovery) bool) (*cutHost, *archiveRecovery) {
	t.Helper()
	_, changes := cutInstall(t, from, to, -1)
	for n := range changes {
		h, _ := cutInstall(t, from, to, n)
		recovery, err := h.pm.readArchiveRecovery(cutPlugin)
		require.NoError(t, err)
		if recovery != nil && holds(h, recovery) {
			return h, recovery
		}
	}
	t.Fatal("no cut leaves what is asked for")
	return nil, nil
}

func (h *cutHost) exists(path ...string) bool {
	_, err := h.pm.pluginsRoot.Stat(filepath.Join(path...))
	if err != nil {
		require.ErrorIs(h.t, err, os.ErrNotExist)
	}
	return err == nil
}

// updateWithDataMoved is an update cut off with the replaced installation staged and the person's files already in the new one.
func updateWithDataMoved(t *testing.T) (*cutHost, *archiveRecovery) {
	t.Helper()
	return cutWhere(t, "1.0.0", "2.0.0", func(h *cutHost, recovery *archiveRecovery) bool {
		return h.exists(recovery.Stage, "previous") && h.exists(cutPlugin, theirs()[0]) && h.exists(cutPlugin, theirs()[1])
	})
}

// anotherStage replaces the transaction's staging directory with one that holds the same: the start cannot prove that it is the transaction's.
func (h *cutHost) anotherStage(recovery *archiveRecovery) {
	t := h.t
	t.Helper()
	moved := recovery.Stage + "-moved"
	require.NoError(t, h.pm.pluginsRoot.Rename(recovery.Stage, moved))
	require.NoError(t, h.pm.pluginsRoot.MkdirAll(recovery.Stage, 0o700))
	entries, err := h.pm.pluginsRoot.ReadDir(moved)
	require.NoError(t, err)
	for _, entry := range entries {
		require.NoError(t, h.pm.pluginsRoot.Rename(filepath.Join(moved, entry.Name()), filepath.Join(recovery.Stage, entry.Name())))
	}
	require.NoError(t, h.pm.pluginsRoot.Remove(moved))
}

// anotherPlugin replaces the directory in the plugin's place with one that no installation made. The one that was there is moved and not removed: a removed directory's number may be given to the next one that is made.
func (h *cutHost) anotherPlugin() {
	t := h.t
	t.Helper()
	require.NoError(t, h.pm.pluginsRoot.Rename(cutPlugin, "moved-away"))
	require.NoError(t, h.pm.pluginsRoot.MkdirAll(cutPlugin, 0o700))
	require.NoError(t, h.pm.pluginsRoot.WriteFile(filepath.Join(cutPlugin, "mine"), []byte("mine"), 0o600))
}

// kept is the content of the one file of that path among what was set aside, or "".
func (h *cutHost) kept(path string) string {
	t := h.t
	t.Helper()
	matches, err := filepath.Glob(filepath.Join(h.pm.pluginsRoot.ResolvePath(""), keptPrefix+cutPlugin+"-*", "*", path))
	require.NoError(t, err)
	if len(matches) == 0 {
		return ""
	}
	require.Len(t, matches, 1)
	data, err := os.ReadFile(matches[0])
	require.NoError(t, err)
	return string(data)
}

// heldBack starts the host and requires that it holds the plugin back and offers a person the choice.
func (h *cutHost) heldBack(choice string) {
	t := h.t
	t.Helper()
	require.NoError(t, h.start())
	listed := h.pm.ListPlugins()
	require.Len(t, listed, 1)
	require.Equal(t, string(lifecycle.PhaseFailed), listed[0].Phase)
	require.Equal(t, choice, listed[0].Interrupted)
	require.Error(t, h.install("3.0.0"), "nothing is installed over what is not judged")
}

func TestAPersonPutsBackTheVersionThatAnUnjudgedUpdateReplaced(t *testing.T) {
	rows := []struct {
		name string
		// make is what the start is left to judge.
		make func(t *testing.T) *cutHost
		// set is a file of what was set aside, or "".
		set string
	}{
		{"the staging is not the transaction's", func(t *testing.T) *cutHost {
			h, recovery := updateWithDataMoved(t)
			h.anotherStage(recovery)
			return h
		}, ""},
		{"another directory is in the plugin's place", func(t *testing.T) *cutHost {
			h, _ := cutWhere(t, "1.0.0", "2.0.0", func(h *cutHost, recovery *archiveRecovery) bool {
				return h.exists(recovery.Stage, "previous", theirs()[0]) && h.exists(cutPlugin)
			})
			h.anotherPlugin()
			return h
		}, "mine"},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			h := row.make(t)
			h.heldBack(plugintypes.InterruptedRestorable)

			_, err := h.pm.ResolveInterruptedInstall(cutPlugin, true)

			require.NoError(t, err)
			if row.set != "" {
				assert.Equal(t, "mine", h.kept(row.set), "what was in the way is kept")
			}
			h.requireWhole("1.0.0", true)
		})
	}
}

// A person's choice can be cut off too: the next start, or the person again, ends it.
func TestAPuttingBackCutOffAtAnyChangeCanBeFinished(t *testing.T) {
	strand := func() *cutHost {
		h, recovery := updateWithDataMoved(t)
		h.anotherStage(recovery)
		require.NoError(t, h.start())
		return h
	}
	counted := strand()
	changes := counted.cutAfter(-1)
	_, err := counted.pm.ResolveInterruptedInstall(cutPlugin, true)
	require.NoError(t, err)
	require.Positive(t, *changes)
	for n := range *changes {
		t.Run(fmt.Sprintf("%d changes", n), func(t *testing.T) {
			h := strand()
			h.cutAfter(n)
			_, _ = h.pm.ResolveInterruptedInstall(cutPlugin, true)
			h.svc.InterruptChanges(nil)

			require.NoError(t, h.start())
			if listed := h.pm.ListPlugins(); len(listed) == 1 && listed[0].Interrupted != "" {
				_, err = h.pm.ResolveInterruptedInstall(cutPlugin, true)
				require.NoError(t, err)
			}

			h.requireWhole("1.0.0", true)
		})
	}
}

func TestAPersonRemovesAPluginWhoseUnjudgedUpdateHasNothingToPutBack(t *testing.T) {
	h, recovery := updateWithDataMoved(t)
	require.NoError(t, h.pm.pluginsRoot.RemoveAll(filepath.Join(recovery.Stage, "previous")))
	h.heldBack(plugintypes.InterruptedRemovable)
	_, err := h.pm.ResolveInterruptedInstall(cutPlugin, true)
	require.Error(t, err)

	_, err = h.pm.ResolveInterruptedInstall(cutPlugin, false)

	require.NoError(t, err)
	assert.Empty(t, h.pm.ListPlugins())
	assert.False(t, h.listedInState())
	assert.False(t, h.exists(cutPlugin))
	for _, name := range theirs() {
		assert.Equal(t, name, h.kept(name), "what a person had is kept")
	}
	require.NoError(t, h.start())
	require.Empty(t, h.pm.ListPlugins())
	require.NoError(t, h.install("3.0.0"))
}

func TestAPluginWithNothingCutOffHasNothingToPutBackOrRemove(t *testing.T) {
	h := newCutHost(t)
	require.NoError(t, h.install("1.0.0"))

	_, restoreErr := h.pm.ResolveInterruptedInstall(cutPlugin, true)
	_, removeErr := h.pm.ResolveInterruptedInstall(cutPlugin, false)

	require.Error(t, restoreErr)
	require.Error(t, removeErr)
	assert.Equal(t, "1.0.0", h.installedVersion())
	assert.Equal(t, string(lifecycle.PhaseRunning), h.pm.ListPlugins()[0].Phase)
}

// What the plugin wrote while the installation that did not commit ran is not the package's: the start sets it aside.
func TestWhatACutFirstInstallationWroteIsSetAside(t *testing.T) {
	h, _ := cutWhere(t, "", "1.0.0", func(h *cutHost, _ *archiveRecovery) bool { return h.exists(cutPlugin) && !h.listedInState() })
	require.NoError(t, h.pm.pluginsRoot.MkdirAll(filepath.Join(cutPlugin, "data"), 0o700))
	require.NoError(t, h.pm.pluginsRoot.WriteFile(filepath.Join(cutPlugin, "data", "wrote"), []byte("wrote"), 0o600))

	require.NoError(t, h.start())

	assert.Empty(t, h.pm.ListPlugins())
	matches, err := filepath.Glob(filepath.Join(h.pm.pluginsRoot.ResolvePath(""), keptPrefix+cutPlugin+"-*", "data", "wrote"))
	require.NoError(t, err)
	assert.Len(t, matches, 1)
}
