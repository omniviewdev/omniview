package plugin

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/lifecycle"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/internal/devsession"
)

// What the start must not do to an installation that was cut off, and what it must still do when the directories look different from how they were recorded.

// erasures is what the host was told to erase of its plugins' credentials.
type erasures struct {
	ids []string
	// gone says that the process that would erase is no more: it erases nothing.
	gone bool
}

func (e *erasures) OnPluginUninstalled(_ context.Context, id string) error {
	if e.gone {
		return errCut
	}
	e.ids = append(e.ids, id)
	return nil
}

// stateEntry is the plugin's entry in the state file as it is written there, or nil.
func (h *cutHost) stateEntry() []byte {
	t := h.t
	t.Helper()
	data, err := h.pm.stateRoot.ReadFile(stateFileName)
	require.NoError(t, err)
	var entries []json.RawMessage
	require.NoError(t, json.Unmarshal(data, &entries))
	for _, entry := range entries {
		if bytes.Contains(entry, []byte(`"`+cutPlugin+`"`)) {
			return entry
		}
	}
	return nil
}

// recordedIdentities are the members of a recovery marker that name a directory.
func recordedIdentities() []string {
	return []string{"profileIdentity", "pluginsIdentity", "stageIdentity", "previousIdentity", "candidateIdentity", "ownedIdentity"}
}

// rewriteMarker changes what a recovery marker records. The marker is of an install or update, or of an uninstall: both hold their record beside one phase byte.
func (h *cutHost) rewriteMarker(name string, change func(record map[string]any)) {
	t := h.t
	t.Helper()
	data, err := h.pm.stateRoot.ReadFile(name)
	require.NoError(t, err)
	header, rest, found := bytes.Cut(data, []byte(`"record":`))
	require.True(t, found)
	decoder := json.NewDecoder(bytes.NewReader(rest))
	decoder.UseNumber()
	var record map[string]any
	require.NoError(t, decoder.Decode(&record))
	change(record)
	encoded, err := json.Marshal(record)
	require.NoError(t, err)
	written := append(append(append(header, `"record":`...), encoded...), "}\n"...)
	require.NoError(t, h.pm.stateRoot.WriteFile(name, written, 0o600))
}

// otherVolume records every directory on another volume number, as a reboot of macOS can leave them.
func otherVolume(t *testing.T) func(record map[string]any) {
	return func(record map[string]any) {
		for _, name := range recordedIdentities() {
			identity, found := record[name].(map[string]any)
			if !found {
				continue
			}
			number, isNumber := identity["volume"].(json.Number)
			require.True(t, isNumber)
			volume, err := number.Int64()
			require.NoError(t, err)
			if volume != 0 {
				identity["volume"] = volume + 7
			}
		}
	}
}

// otherFiles records every directory as another file, as the marker of a home that was copied holds them.
func otherFiles(t *testing.T) func(record map[string]any) {
	return func(record map[string]any) {
		for _, name := range recordedIdentities() {
			identity, found := record[name].(map[string]any)
			if !found {
				continue
			}
			file, isList := identity["file"].([]any)
			require.True(t, isList)
			number, isNumber := file[7].(json.Number)
			require.True(t, isNumber)
			if identity["volume"] != json.Number("0") {
				last, err := number.Int64()
				require.NoError(t, err)
				file[7] = (last + 1) % 256
			}
		}
	}
}

// refusedFinish cuts the installation off and then leaves in its staging what the start does not know, so that it cannot finish it.
func refusedFinish(t *testing.T, holds func(h *cutHost, recovery *archiveRecovery) bool) (*cutHost, string) {
	t.Helper()
	h, recovery := cutWhere(t, "", "1.0.0", holds)
	litter := filepath.Join(recovery.Stage, ".DS_Store")
	require.NoError(t, h.pm.pluginsRoot.WriteFile(litter, []byte("x"), 0o600))
	return h, litter
}

func TestAFinishThatFailedIsNeverTakenForAnInstallationThatDidNotHappen(t *testing.T) {
	h, litter := refusedFinish(t, func(h *cutHost, recovery *archiveRecovery) bool { return !recovery.committed && h.listedInState() })
	before := h.stateEntry()

	require.NoError(t, h.start())
	assert.JSONEq(t, string(before), string(h.stateEntry()), "the saved entry of a plugin that is held back is not rewritten")
	require.NoError(t, h.start())

	assert.Empty(t, h.erased.ids, "the credentials of a plugin the inventory lists are not erased")
	assert.Equal(t, "1.0.0", h.installedVersion())
	require.NoError(t, h.pm.pluginsRoot.Remove(litter))
	require.NoError(t, h.start())
	assert.Empty(t, h.erased.ids)
	h.requireWhole("1.0.0", false)
}

func TestAFirstInstallationListedAsFailedIsHeldForThePerson(t *testing.T) {
	h, _ := cutWhere(t, "", "1.0.0", func(h *cutHost, recovery *archiveRecovery) bool { return !recovery.committed && h.listedInState() })
	states, err := h.pm.readPluginStateJSON()
	require.NoError(t, err)
	states[0].Phase = lifecycle.PhaseFailed
	require.NoError(t, h.pm.writePluginStateRecords(states))

	h.heldBack(plugintypes.InterruptedRemovable)

	assert.Empty(t, h.erased.ids)
	assert.Equal(t, "1.0.0", h.installedVersion())
}

func TestAHeldBackPluginTheInventoryDoesNotListStaysUnlisted(t *testing.T) {
	h, litter := refusedFinish(t, func(h *cutHost, recovery *archiveRecovery) bool {
		return !recovery.committed && !h.listedInState() && h.exists(cutPlugin)
	})

	require.NoError(t, h.start())
	require.NoError(t, h.pm.writePluginStateJSON())

	assert.False(t, h.listedInState(), "holding a plugin back does not install it")
	require.NoError(t, h.pm.pluginsRoot.Remove(litter))
	require.NoError(t, h.start())
	assert.Empty(t, h.pm.ListPlugins())
}

func TestARemovedPluginLeavesNoCredentialForTheNextPluginOfItsID(t *testing.T) {
	h := newRollbackHost(t)
	h.useFake()
	require.NoError(t, func() error { _, err := h.pm.InstallPluginFromPath(h.archive("1.0.0")); return err }())
	id := h.mustOwn("secret-" + rollbackSentinel)
	stage := h.holdLoad("start", nil)
	killed := h.installingUntilKilled(h.archive("2.0.0"))
	receive(t, stage.entered, "the new version is loading")
	h.pm.emitter = newKillOn(EventStateChange)
	stage.let()
	require.True(t, receive(t, killed, "the update"), "the host must have died before the commit")
	marker, err := h.pm.readArchiveRecovery(credentialPluginID)
	require.NoError(t, err)
	require.NotNil(t, marker)
	require.NoError(t, h.pm.pluginsRoot.RemoveAll(filepath.Join(marker.Stage, "previous")))
	h.restart()

	_, err = h.pm.ResolveInterruptedInstall(credentialPluginID, false)
	require.NoError(t, err)

	h.requireInstalledAgain(h.archive("3.0.0"), id, nil)
}

// backendRecord leaves the record of a backend process of the plugin that nothing can prove gone.
func (h *cutHost) backendRecord() {
	t := h.t
	t.Helper()
	tracker := NewPIDTracker(h.pm.stateRoot)
	require.NoError(t, tracker.RecordOwned(cutPlugin, os.Getpid(), devsession.ProcessOwner{WorkspaceID: "6ba7b810-9dad-11d1-80b4-00c04fd430c8", Generation: "1", Role: "plugin-backend", Source: "test"}))
	require.NoError(t, tracker.Save())
}

func TestNothingMovesWhileAProcessOfThePluginMayRun(t *testing.T) {
	h, recovery := updateWithDataMoved(t)
	h.backendRecord()

	h.heldBack(plugintypes.InterruptedRestorable)

	untouched := func() {
		t.Helper()
		assert.Equal(t, "2.0.0", h.installedVersion())
		assert.True(t, h.exists(recovery.Stage, "previous"))
		assert.True(t, h.exists(cutPlugin, theirs()[0]))
		assert.Empty(t, h.erased.ids)
	}
	untouched()
	assert.Contains(t, h.pm.ListPlugins()[0].LastError, "may still be running")
	require.NotNil(t, h.pm.ListPlugins()[0].InterruptedProcess)
	_, restoreErr := h.pm.ResolveInterruptedInstall(cutPlugin, true)
	_, removeErr := h.pm.ResolveInterruptedInstall(cutPlugin, false)
	require.Error(t, restoreErr)
	require.Error(t, removeErr)
	untouched()
	require.NoError(t, h.pm.stateRoot.Remove(pluginPIDFileName))
	require.NoError(t, h.start())
	h.requireWhole("1.0.0", true)
}

func TestACutFirstInstallationWhoseProcessMayRunKeepsItsCredentials(t *testing.T) {
	h, _ := cutWhere(t, "", "1.0.0", func(h *cutHost, _ *archiveRecovery) bool { return h.exists(cutPlugin) && !h.listedInState() })
	h.backendRecord()

	require.NoError(t, h.start())

	assert.Empty(t, h.erased.ids)
	assert.Equal(t, "1.0.0", h.installedVersion())
}

func TestARecoveryIsFinishedOnAVolumeThatHasAnotherNumber(t *testing.T) {
	for _, scenario := range cutScenarios() {
		t.Run(scenario.name, func(t *testing.T) {
			h, _ := cutWhere(t, scenario.from, scenario.to, func(h *cutHost, recovery *archiveRecovery) bool {
				return !recovery.committed && !h.listedInState() == (scenario.from == "") && h.exists(cutPlugin) && h.installedVersion() == scenario.to
			})
			h.rewriteMarker(archiveRecoveryName(cutPlugin), otherVolume(t))

			require.NoError(t, h.start())
			require.NoError(t, h.start())

			h.requireWhole(scenario.from, scenario.from != "")
		})
	}
}

func TestAMarkerOfAnotherCopyOfTheHomeHoldsThePluginBack(t *testing.T) {
	h, _ := updateWithDataMoved(t)
	h.rewriteMarker(archiveRecoveryName(cutPlugin), otherFiles(t))

	h.heldBack(plugintypes.InterruptedRestorable)
	h.heldBack(plugintypes.InterruptedRestorable)

	recovery, err := h.pm.readArchiveRecovery(cutPlugin)
	require.NoError(t, err)
	require.NotNil(t, recovery, "the marker is not moved aside")
	_, err = h.pm.ResolveInterruptedInstall(cutPlugin, true)
	require.NoError(t, err)
	h.requireWhole("1.0.0", true)
}

func TestAPuttingBackInACopyOfTheHomeCutOffAtAnyChangeCanBeFinished(t *testing.T) {
	strand := func() *cutHost {
		h, _ := updateWithDataMoved(t)
		h.rewriteMarker(archiveRecoveryName(cutPlugin), otherFiles(t))
		require.NoError(t, h.start())
		return h
	}
	counted := strand()
	changes := counted.cutAfter(-1)
	_, err := counted.pm.ResolveInterruptedInstall(cutPlugin, true)
	require.NoError(t, err)
	for n := range *changes {
		h := strand()
		h.cutAfter(n)
		_, _ = h.pm.ResolveInterruptedInstall(cutPlugin, true)
		h.uncut()

		require.NoError(t, h.start())
		if listed := h.pm.ListPlugins(); len(listed) == 1 && listed[0].Interrupted != "" {
			_, err = h.pm.ResolveInterruptedInstall(cutPlugin, true)
			require.NoError(t, err, "cut after %d changes", n)
		}

		h.requireWhole("1.0.0", true)
	}
}

// cutUninstall cuts an uninstall off at the first change after which its marker is there and the installation is staged.
func cutUninstall(t *testing.T) *cutHost {
	t.Helper()
	for n := range 100 {
		h := newCutHost(t)
		require.NoError(t, h.install("1.0.0"))
		h.use()
		h.cutAfter(n)
		_, _ = h.pm.UninstallPlugin(cutPlugin)
		h.uncut()
		recovery, err := h.pm.readUninstallRecovery(cutPlugin)
		require.NoError(t, err)
		if recovery != nil && h.exists(recovery.Stage, "plugin") {
			return h
		}
	}
	t.Fatal("no cut leaves a staged uninstall")
	return nil
}

func TestAPendingUninstallIsReadOnAVolumeThatHasAnotherNumber(t *testing.T) {
	h := cutUninstall(t)
	h.rewriteMarker(uninstallRecoveryName(cutPlugin), otherVolume(t))

	require.NoError(t, h.start())

	recovery, err := h.pm.readUninstallRecovery(cutPlugin)
	require.NoError(t, err)
	require.NotNil(t, recovery, "the marker is not moved aside")
	_, err = h.pm.UninstallPlugin(cutPlugin)
	require.NoError(t, err)
	assert.False(t, h.exists(recovery.Stage))
	require.NoError(t, h.install("3.0.0"))
}

func TestAPendingUninstallOfAnotherCopyOfTheHomeWaitsForThePerson(t *testing.T) {
	h := cutUninstall(t)
	h.rewriteMarker(uninstallRecoveryName(cutPlugin), otherFiles(t))

	require.NoError(t, h.start())
	require.NoError(t, h.start())

	recovery, err := h.pm.readUninstallRecovery(cutPlugin)
	require.NoError(t, err)
	require.NotNil(t, recovery, "the marker is not moved aside")
	assert.True(t, h.exists(recovery.Stage, "plugin"), "nothing is removed by itself")
	assert.Empty(t, h.erased.ids)
	_, err = h.pm.UninstallPlugin(cutPlugin)
	require.NoError(t, err)
	assert.Empty(t, h.pm.ListPlugins())
	require.NoError(t, h.install("3.0.0"))
}

// A filesystem such as ext4 gives the number of a removed directory to the next one that is made. The marker here records the person's own directory as if it had taken the candidate's number: the candidate was
// made before it. The times are set here and not read from two directories made one after the other, which a filesystem that stamps them coarsely can give the same one.
func TestADirectoryThatTookTheNumberOfARemovedOneIsNotTheTransactions(t *testing.T) {
	h, _ := cutWhere(t, "1.0.0", "2.0.0", func(h *cutHost, recovery *archiveRecovery) bool {
		return h.exists(recovery.Stage, "previous", theirs()[0]) && h.exists(cutPlugin)
	})
	require.NoError(t, h.pm.pluginsRoot.Rename(cutPlugin, "moved-away"))
	require.NoError(t, h.pm.pluginsRoot.MkdirAll(cutPlugin, 0o700))
	require.NoError(t, h.pm.pluginsRoot.WriteFile(filepath.Join(cutPlugin, "mine"), []byte("mine"), 0o600))
	theirsNow, err := h.pm.pluginsRoot.DirectoryIdentity(cutPlugin)
	require.NoError(t, err)
	if theirsNow.Born == 0 {
		t.Skip("the filesystem of this test does not keep when a directory was made")
	}
	h.rewriteMarker(archiveRecoveryName(cutPlugin), func(record map[string]any) {
		file := make([]any, len(theirsNow.File))
		for i, b := range theirsNow.File {
			file[i] = b
		}
		candidate, isIdentity := record["candidateIdentity"].(map[string]any)
		require.True(t, isIdentity)
		candidate["file"], candidate["born"] = file, theirsNow.Born-int64(time.Second)
	})

	h.heldBack(plugintypes.InterruptedRestorable)

	data, err := h.pm.pluginsRoot.ReadFile(filepath.Join(cutPlugin, "mine"))
	require.NoError(t, err)
	assert.Equal(t, "mine", string(data))
}

func TestTheStartRemovesWhatACutUnpackingLeft(t *testing.T) {
	h := newCutHost(t)
	leave := func(stage string, path ...string) string {
		full := filepath.Join(append([]string{stage}, path...)...)
		require.NoError(t, h.pm.pluginsRoot.MkdirAll(full, 0o700))
		return stage
	}
	unpacked := leave(".archive-"+cutPlugin+"-AAAA", "candidate", "bin")
	empty := leave(".archive-" + cutPlugin + "-BBBB")
	replaced := leave(".archive-"+cutPlugin+"-CCCC", "previous")
	wrote := leave(".archive-"+cutPlugin+"-DDDD", "candidate", "data")

	require.NoError(t, h.start())

	assert.False(t, h.exists(unpacked), "a package that was never installed")
	assert.False(t, h.exists(empty))
	assert.True(t, h.exists(replaced), "an installation that was replaced is a person's")
	assert.True(t, h.exists(wrote), "and so is what a plugin wrote")
}

func TestAMarkerThatNamesAStagingOfAnotherPluginIsNotBelieved(t *testing.T) {
	other := cutPlugin + "-extra"
	h, recovery := updateWithDataMoved(t)
	h.rewriteMarker(archiveRecoveryName(cutPlugin), func(record map[string]any) {
		record["stage"] = strings.Replace(recovery.Stage, cutPlugin, other, 1)
	})
	_, err := h.pm.readArchiveRecovery(cutPlugin)
	require.Error(t, err)

	uninstalling := cutUninstall(t)
	staged, err := uninstalling.pm.readUninstallRecovery(cutPlugin)
	require.NoError(t, err)
	uninstalling.rewriteMarker(uninstallRecoveryName(cutPlugin), func(record map[string]any) {
		record["stage"] = strings.Replace(staged.Stage, cutPlugin, other, 1)
	})
	_, err = uninstalling.pm.readUninstallRecovery(cutPlugin)
	require.Error(t, err)
}

// A link or a file where the plugin's directory belongs is moved aside as it is, and nothing follows it.
func TestALinkOrAFileInThePluginsPlaceIsMovedAsideByEitherChoice(t *testing.T) {
	for _, occupant := range []string{"link", "file"} {
		for name, restore := range map[string]bool{"put back": true, "remove": false} {
			t.Run(occupant+"/"+name, func(t *testing.T) {
				h, _ := cutWhere(t, "1.0.0", "2.0.0", func(h *cutHost, recovery *archiveRecovery) bool {
					return h.exists(recovery.Stage, "previous", theirs()[0]) && h.exists(cutPlugin)
				})
				outside := t.TempDir()
				require.NoError(t, os.WriteFile(filepath.Join(outside, "outside"), []byte("outside"), 0o600))
				require.NoError(t, h.pm.pluginsRoot.Rename(cutPlugin, "moved-away"))
				if occupant == "link" {
					if runtime.GOOS == "windows" {
						t.Skip("directory symlink creation requires additional Windows privileges")
					}
					require.NoError(t, os.Symlink(outside, h.pm.pluginsRoot.ResolvePath(cutPlugin)))
				} else {
					require.NoError(t, h.pm.pluginsRoot.WriteFile(cutPlugin, []byte("a file"), 0o600))
				}
				h.heldBack(plugintypes.InterruptedRestorable)

				_, err := h.pm.ResolveInterruptedInstall(cutPlugin, restore)

				require.NoError(t, err)
				assert.FileExists(t, filepath.Join(outside, "outside"), "the link was not followed")
				if restore {
					h.requireWhole("1.0.0", true)
				} else {
					require.NoError(t, h.install("3.0.0"))
				}
			})
		}
	}
}
