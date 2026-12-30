package plugin

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/credentialhost"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/lifecycle"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/internal/credentialstore"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
)

// A plugin that is not installed owns no credential record, and the plugin installed under its ID next must not be served one. A
// first installation that fails erases what was entered while it loaded, and where it cannot (its candidate cannot be stopped) the
// erasure is owed, without erasing, because the store may not be readable and an installation looks at the store only for an ID that
// is owed; settleOwedBeforeInstall then settles it before the ID is installed again. These tests run the real archive install and
// the real start over a real credential store, and pin what is owed and when, what is left where the erasure cannot be recorded,
// that a plugin that is installed is never owed anything, and that a plugin whose files are away from the plugins directory is not
// treated as uninstalled: the host adopts the directory that comes back.

// refusesToStart is a manager of the host that has the plugin's first start fail, and lets the starts after it, such as that of the
// original plugin when an update is rolled back, go through.
func refusesToStart() credentialProbeManager {
	var refused atomic.Bool
	return credentialProbeManager{onStart: func(string) error {
		if refused.CompareAndSwap(false, true) {
			return errors.New("the plugin refuses to start")
		}
		return nil
	}}
}

// stopRefusing is a manager of the host whose plugin cannot be stopped while refuse is set.
type stopRefusing struct {
	credentialProbeManager
	refuse *atomic.Bool
}

func (m stopRefusing) stop() error {
	if m.refuse.Load() {
		return errors.New("the plugin cannot be stopped")
	}
	return nil
}

func (m stopRefusing) OnPluginStop(context.Context, string, config.PluginMeta) error { return m.stop() }
func (m stopRefusing) OnPluginShutdown(context.Context, string, config.PluginMeta) error {
	return m.stop()
}

// installedWithACredential installs the plugin and has a credential entered and bound to it, as a user does once it runs.
func (h *rollbackHost) installedWithACredential() credentialhost.CredentialID {
	h.t.Helper()
	_, err := h.pm.InstallPluginFromPath(h.archive("1.0.0"))
	require.NoError(h.t, err)
	return h.mustOwn("secret-" + rollbackSentinel)
}

// requireKeeps requires that the record of the plugin is in the store where it was, and that nothing is owed.
func (h *rollbackHost) requireKeeps(id credentialhost.CredentialID) {
	t := h.t
	t.Helper()
	assert.Equal(t, []string{string(id)}, recordIDs(t, h.f.open(t, h.f.custody), credentialPluginID), "the binding is kept")
	assert.Empty(t, owedOnDisk(t, h.root()), "and nothing is owed")
}

// requireServed requires that the plugin, which runs, is served the credential.
func (h *rollbackHost) requireServed(id credentialhost.CredentialID) {
	t := h.t
	t.Helper()
	lease, err := h.pm.StoredCredentials().Lease(t.Context(), who(credentialPluginID), h.credentialOf(id))
	require.NoError(t, err, "the plugin is served the credential")
	assert.Equal(t, "secret-"+rollbackSentinel, string(lease.Material["token"]))
	h.pm.StoredCredentials().Release(lease)
}

// failsToStopItsCandidate arms the host for a first installation whose start fails and whose candidate then cannot be stopped, and
// returns the load that it holds, with the switch that lets the plugin be stopped again.
func (h *rollbackHost) failsToStopItsCandidate() (*loadStage, *atomic.Bool) {
	h.t.Helper()
	refuse := new(atomic.Bool)
	refuse.Store(true)
	stage := h.holdLoad("start", errors.New("the plugin refuses to start"))
	probe, isProbe := h.pm.managers[rollbackProbe].(credentialProbeManager)
	require.True(h.t, isProbe)
	h.pm.managers[rollbackProbe] = stopRefusing{credentialProbeManager: probe, refuse: refuse}
	return stage, refuse
}

// The candidate of a first installation that fails cannot be stopped: the rollback ends as one that requires recovery, and nothing
// erases what was entered while the plugin loaded. The erasure is owed, which needs neither the store nor the process, so that the
// installation that follows the recovery settles it before it reads, and is served nothing. The inventory lists the plugin as failed, so a
// start of the host leaves it to a person, and in whichever order the host is started again, the failure recovered, and the plugin installed.
func TestARollbackThatCannotStopItsCandidateOwesTheErasureAndTheInstallationThatFollowsItsRecoveryHasNothingBound(t *testing.T) {
	orders := []struct {
		name string
		// startHolds says that the host is started again while the installation is as the rollback left it, and a person then removes it.
		startHolds bool
		// afterRecovery is what happens between a person's recovery and the installation that follows.
		afterRecovery func(h *rollbackHost)
	}{
		{"the installation is tried again at once", false, func(*rollbackHost) {}},
		{"the host is started again before a person removes it", true, nil},
		{"the host is started again after the recovery", false, func(h *rollbackHost) { h.restart() }},
	}
	for _, order := range orders {
		t.Run(order.name, func(t *testing.T) {
			h := newRollbackHost(t)
			h.useFake()
			archive := h.archive("1.0.0")
			stage, refuse := h.failsToStopItsCandidate()

			installed := h.installing(archive)
			receive(t, stage.entered, "the plugin is loading, with its bind in place")
			id := h.mustOwn("secret-" + rollbackSentinel)
			stage.let()

			err := receive(t, installed, "the installation")
			var appErr *apperror.AppError
			require.ErrorAs(t, err, &appErr)
			require.Equal(t, "Plugin archive rollback requires recovery", appErr.Title, "precondition: the rollback could not stop the candidate")
			assert.Equal(t, []string{credentialPluginID}, owedOnDisk(t, h.root()), "the erasure is owed")
			assert.Equal(t, []string{string(id)}, recordIDs(t, h.f.open(t, h.f.custody), credentialPluginID), "and the record is where it was")
			assert.Len(t, owedRollbackLogs(h.f.sink, credentialPluginID), 1, "the rollback says so once")

			if order.startHolds {
				refuse.Store(false)
				h.restart()
				record, listed := h.listed()
				require.True(t, listed)
				require.Equal(t, plugintypes.InterruptedRemovable, record.Interrupted, "the start leaves it to a person")
				_, err = h.pm.ResolveInterruptedInstall(credentialPluginID, false)
				require.NoError(t, err)
			} else {
				_, err = h.pm.InstallPluginFromPath(archive)
				require.ErrorAs(t, err, &appErr)
				assert.Equal(t, "Plugin archive replacement requires recovery", appErr.Title, "the ID cannot be installed until it is recovered")
				refuse.Store(false)
				h.recoverByHand()
				order.afterRecovery(h)
			}
			delete(h.pm.managers, rollbackProbe)
			_, err = h.pm.InstallPluginFromPath(archive)
			require.NoError(t, err, "the plugin is installed again, with the erasure settled first")
			h.requireServedNothing()
			h.requireNothingOf(id, nil)
		})
	}
}

// A rollback that cannot stop its candidate and cannot record the erasure either leaves exactly this: the plugin's directory where it
// was published, the recovery marker, a failed record of the plugin in the inventory, the process gone and the bind retired, and the
// credential in the store, neither erased nor owed. The ID cannot be installed, loaded or uninstalled while the marker is there.
func TestARollbackThatCannotStopItsCandidateAndCannotOweTheErasureLeavesTheRecordsNeitherErasedNorOwed(t *testing.T) {
	h := newRollbackHost(t)
	h.useFake()
	archive := h.archive("1.0.0")
	stage, _ := h.failsToStopItsCandidate()

	installed := h.installing(archive)
	receive(t, stage.entered, "the plugin is loading, with its bind in place")
	id := h.mustOwn("secret-" + rollbackSentinel)
	h.records.owed.fault = failAt(owedStepCreate, errors.New("disk full at /private/state"))
	stage.let()

	err := receive(t, installed, "the installation")
	var appErr *apperror.AppError
	require.ErrorAs(t, err, &appErr)
	assert.Equal(t, "Plugin archive rollback requires recovery", appErr.Title)
	require.ErrorIs(t, err, errOwedNotWritten, "the cause that is told is the one that could not be recorded")
	record, listed := h.listed()
	require.True(t, listed, "the plugin stays listed, failed")
	assert.Equal(t, lifecycle.PhaseFailed, record.Phase)
	assert.NotContains(t, record.LastError+err.Error(), "disk full", "no cause text of the file system")
	marker, readErr := h.pm.readArchiveRecovery(credentialPluginID)
	require.NoError(t, readErr)
	require.NotNil(t, marker, "the recovery marker stays")
	assert.False(t, marker.committed, "and says that the installation never committed")
	assert.DirExists(t, h.pm.pluginsRoot.ResolvePath(credentialPluginID))
	_, bound := boundCredentialOf(h.pm, credentialPluginID)
	assert.False(t, bound, "the plugin has no bind")
	h.requireKeeps(id)
	assert.Empty(t, owedRollbackLogs(h.f.sink, credentialPluginID), "nothing was owed, and nothing says so")
	_, installErr := h.pm.InstallPluginFromPath(archive)
	require.ErrorAs(t, installErr, &appErr)
	assert.Equal(t, "Plugin archive replacement requires recovery", appErr.Title, "the ID cannot be installed")
}

// The candidate of an update cannot be stopped either: the rollback ends as one that requires recovery, and it owes nothing, because
// the plugin is installed and its records are the user's.
func TestARollbackOfAnUpdateThatCannotStopItsCandidateOwesNothing(t *testing.T) {
	h := newRollbackHost(t)
	h.useFake()
	_, err := h.pm.InstallPluginFromPath(h.archive("1.0.0"))
	require.NoError(t, err)
	id := h.mustOwn("secret-" + rollbackSentinel)
	refuse := new(atomic.Bool)
	stage := h.holdLoad("start", errors.New("the plugin refuses to start"))
	probe, isProbe := h.pm.managers[rollbackProbe].(credentialProbeManager)
	require.True(t, isProbe)
	h.pm.managers[rollbackProbe] = stopRefusing{credentialProbeManager: probe, refuse: refuse}

	installed := h.installing(h.archive("1.1.0"))
	receive(t, stage.entered, "the candidate is loading")
	refuse.Store(true)
	stage.let()

	err = receive(t, installed, "the update")
	var appErr *apperror.AppError
	require.ErrorAs(t, err, &appErr)
	require.Equal(t, "Plugin archive rollback requires recovery", appErr.Title, "precondition: the rollback could not stop the candidate")
	h.requireKeeps(id)
}

// rollbackConnection is the connection that the tests of the host's table of bindings bind to a credential.
const rollbackConnection = "conn-1"

// entersAndBinds has a credential entered, and the connection of the plugin, which is loading with its bind in place, bound to it
// through the host's binding API, which puts the binding in the records of the store and in the host's table of bindings. It returns the
// record of the binding.
func (h *rollbackHost) entersAndBinds() credentialhost.CredentialID {
	h.t.Helper()
	id := h.mustOwnOn(rollbackConnection, "secret-"+rollbackSentinel)
	require.True(h.t, h.pm.BindsCredentialSources(credentialPluginID, rollbackConnection), "precondition: the table holds the binding")
	return id
}

// A binding that a user makes while a first installation loads is in the host's table of bindings as well as in the store. The
// rollback erases the records, or owes their erasure, and drops the table with them, as an uninstall does, so that the plugin
// installed under the ID next, in the same run, reads its own bindings: a connection of it starts with nothing bound, and is not
// refused for a credential that is gone. It holds for each way the rollback ends: it erases; it owes the erasure because no store
// can be had; and it owes it because the candidate cannot be stopped, which is tried again at once and then recovered by hand.
func TestABindingMadeWhileAFirstInstallationLoadsIsNotLeftToTheInstallationThatFollowsItInTheSameRun(t *testing.T) {
	routes := []struct {
		name string
		// fail runs the first installation, which loads with a credential entered and bound, and has it end as the route says, with
		// the ID free for another installation. It returns the credential.
		fail func(h *rollbackHost, archive string) credentialhost.CredentialID
	}{
		{"the rollback erases", func(h *rollbackHost, archive string) credentialhost.CredentialID {
			stage := h.holdLoad("start", errors.New("the plugin refuses to start"))
			installed := h.installing(archive)
			receive(t, stage.entered, "the plugin is loading, with its bind in place")
			id := h.entersAndBinds()
			stage.let()
			require.Error(t, receive(t, installed, "the first installation"), "the installation fails and is rolled back")
			h.requireRolledBack()
			return id
		}},
		{"the rollback owes the erasure because no store can be had", func(h *rollbackHost, archive string) credentialhost.CredentialID {
			stage := h.holdLoad("start", errors.New("the plugin refuses to start"))
			installed := h.installing(archive)
			receive(t, stage.entered, "the plugin is loading, with its bind in place")
			id := h.entersAndBinds()
			h.storeUnavailable(credentialstore.ErrIO)
			stage.let()
			require.Error(t, receive(t, installed, "the first installation"), "the installation fails and is rolled back")
			h.requireRolledBack()
			require.Equal(t, []string{credentialPluginID}, owedOnDisk(t, h.root()), "precondition: the erasure is owed")
			h.storeUnavailable(nil)
			return id
		}},
		{"the candidate cannot be stopped, and the failure is recovered by hand", func(h *rollbackHost, archive string) credentialhost.CredentialID {
			stage, refuse := h.failsToStopItsCandidate()
			installed := h.installing(archive)
			receive(t, stage.entered, "the plugin is loading, with its bind in place")
			id := h.entersAndBinds()
			stage.let()
			var appErr *apperror.AppError
			require.ErrorAs(t, receive(t, installed, "the first installation"), &appErr)
			require.Equal(t, "Plugin archive rollback requires recovery", appErr.Title, "precondition: the rollback could not stop the candidate")
			require.Equal(t, []string{credentialPluginID}, owedOnDisk(t, h.root()), "precondition: the erasure is owed")
			_, err := h.pm.InstallPluginFromPath(archive)
			require.ErrorAs(t, err, &appErr)
			require.Equal(t, "Plugin archive replacement requires recovery", appErr.Title, "precondition: the ID cannot be installed yet")
			refuse.Store(false)
			h.recoverByHand()
			return id
		}},
	}
	for _, route := range routes {
		t.Run(route.name, func(t *testing.T) {
			h := newRollbackHost(t)
			h.useFake()
			archive := h.archive("1.0.0")
			id := route.fail(h, archive)

			delete(h.pm.managers, rollbackProbe)
			_, err := h.pm.InstallPluginFromPath(archive)
			require.NoError(t, err, "the plugin is installed again in the same run, with an erasure that is owed settled first")
			require.NoError(t, h.pm.LoadCredentialBindings(t.Context(), credentialPluginID, rollbackConnection),
				"the start of its connection is not refused")
			assert.False(t, h.pm.BindsCredentialSources(credentialPluginID, rollbackConnection), "and nothing is bound to the connection")
			bound, err := h.pm.CredentialBindings(t.Context(), credentialPluginID, rollbackConnection)
			require.NoError(t, err)
			assert.Empty(t, bound, "and the store lists no binding of it")
			h.requireServedNothing()
			h.requireNothingOf(id, nil)
		})
	}
}

// A plugin whose directory is away from the plugins directory at one start and back at the next is not an uninstalled plugin: the
// host adopts a directory that reappears, as it always did, and the plugin is served the credentials that its bindings name. The start that did not
// find it dropped its entry from the inventory and owed nothing, as it always did.
func TestAPluginWhoseDirectoryIsAbsentAtOneStartAndBackAtTheNextKeepsItsBindingsAndIsServedTheirCredentials(t *testing.T) {
	h := newRollbackHost(t)
	h.useFake()
	id := h.installedWithACredential()
	away := h.pm.stateRoot.ResolvePath("away-" + credentialPluginID)
	require.NoError(t, os.Rename(h.pm.pluginsRoot.ResolvePath(credentialPluginID), away), "a person moves the plugin's directory away")

	h.restart()

	_, listed := h.listed()
	require.False(t, listed, "precondition: the start does not find the plugin")
	states, err := h.pm.readPluginStateJSON()
	require.NoError(t, err)
	require.Empty(t, states, "precondition: the start dropped its entry")
	h.requireKeeps(id)

	require.NoError(t, os.Rename(away, h.pm.pluginsRoot.ResolvePath(credentialPluginID)), "and puts it back")
	h.restart()

	record, listed := h.listed()
	require.True(t, listed, "the start adopts the directory that is back")
	assert.Equal(t, lifecycle.PhaseRunning, record.Phase)
	h.requireKeeps(id)
	h.requireServed(id)
}

// A plugin whose files a person removed outside the application is not owed an erasure by the start that finds them gone: the
// installation under the ID that follows is the installation of an ID that is not installed, and keeps the bindings when it
// succeeds. When it fails, its rollback erases the ID's bindings, as any rollback of a first installation does: it leaves nothing
// behind, and the host cannot tell which records predate the attempt.
func TestAnInstallationOfAnIDWhoseFilesWereRemovedOutsideTheHostKeepsItsBindingsWhenItSucceedsAndErasesThemWhenItFails(t *testing.T) {
	for _, row := range []struct {
		name  string
		fails bool
	}{{"the installation succeeds", false}, {"the installation fails", true}} {
		t.Run(row.name, func(t *testing.T) {
			h := newRollbackHost(t)
			h.useFake()
			id := h.installedWithACredential()
			require.NoError(t, h.pm.pluginsRoot.RemoveAll(credentialPluginID), "a person removes the plugin's files outside the application")

			h.restart()

			_, listed := h.listed()
			require.False(t, listed, "precondition: the start no longer lists the plugin")
			states, err := h.pm.readPluginStateJSON()
			require.NoError(t, err)
			require.Empty(t, states, "precondition: the start dropped its entry")
			h.requireKeeps(id)

			archive := h.archive("1.0.0")
			if row.fails {
				h.pm.managers[rollbackProbe] = refusesToStart()
				_, err = h.pm.InstallPluginFromPath(archive)
				require.Error(t, err)
				h.requireRolledBack()
				h.requireNothingOf(id, nil)
				delete(h.pm.managers, rollbackProbe)
				_, err = h.pm.InstallPluginFromPath(archive)
				require.NoError(t, err, "the plugin is installed again")
				h.requireServedNothing()
				return
			}
			_, err = h.pm.InstallPluginFromPath(archive)
			require.NoError(t, err)
			h.requireKeeps(id)
			h.requireServed(id)
		})
	}
}

// ghostStartTranscript installs a plugin over a host with a real credential store that holds nothing, has its files removed outside
// the host, and starts the host again, which drops the plugin's entry from the inventory. It returns what that start emitted and
// logged, the entries the inventory has left and the files that it left, with the part of each that differs from run to run (paths,
// times, ids) left out. The credential records are registered with the managers when wired is true.
func ghostStartTranscript(t *testing.T, wired bool) []string {
	t.Helper()
	f := newCredentialStoreFixtureFor(t)
	wire := func(pm *pluginManager) {
		if wired {
			records := NewCredentialRecords(f.svc.RootDir(), storeOf(f.store), f.custody.Kind(), pm.logger)
			pm.AddUninstallObserver(records)
			pm.SetCredentialRecords(records)
		}
	}
	first := f.pm
	wire(first)
	first.backendFactory = fakeBackends()
	_, err := first.InstallPluginFromPath(rollbackArchiveOf(t, "1.0.0", false))
	require.NoError(t, err)
	require.NoError(t, first.pluginsRoot.RemoveAll(credentialPluginID))

	next := newTestManager(t)
	next.stateRoot, next.pluginsRoot = first.stateRoot, first.pluginsRoot
	next.pidTracker = NewPIDTracker(next.stateRoot)
	next.logger = first.logger
	next.backendFactory = first.backendFactory
	recorder := &testRecordingEmitter{}
	next.emitter = recorder
	wire(next)
	logs := len(f.sink.Records())
	require.NoError(t, next.Initialize(context.Background()))

	var lines []string
	for _, event := range recorder.getEvents() {
		lines = append(lines, "event: "+event.event)
	}
	for _, record := range f.sink.Records()[logs:] {
		lines = append(lines, "log: "+record.Level.String()+" "+record.Message)
	}
	states, err := next.readPluginStateJSON()
	require.NoError(t, err)
	lines = append(lines, fmt.Sprintf("inventory entries: %d", len(states)))
	return append(lines, "files: "+strings.Join(filesOf(t, f.svc.Root()), " "))
}

// A start that finds the files of a plugin gone drops its entry and says what it said, and the credential records registered with
// the manager change nothing of it: the same events, the same log lines, the same files, with no owed list and no store file.
func TestAStartThatDropsTheEntryOfAPluginWhoseFilesAreGoneIsTheSameWithTheCredentialRecordsRegistered(t *testing.T) {
	unwired := ghostStartTranscript(t, false)
	require.Contains(t, unwired, "inventory entries: 0", "the transcript is not vacuous: the start dropped the entry")

	wired := ghostStartTranscript(t, true)

	require.Equal(t, unwired, wired, "the start emits, logs and leaves what it did")
	for _, line := range wired {
		require.NotContains(t, line, owedFile, "nothing is owed")
		require.NotContains(t, line, credentialStoreFile+" ", "no store file is made")
	}
}

// A plugin that is installed is never treated as one that is not, in any state its record can be in: the update that fails and the
// one that succeeds keep its bindings, and nothing is owed. Installed is that the manager holds a record of the plugin, whatever
// its phase, which the transaction's marker keeps as Previous (archiveRecovery.firstInstall); a plugin with no record and a directory
// is refused before anything is touched, and so is the ID of an uninstall that is not complete.
func TestEveryStateOfAnInstalledPluginKeepsItsBindingsAcrossAFailedAndASuccessfulUpdate(t *testing.T) {
	rows := []struct {
		name string
		// arrange puts the plugin, which is installed and has a credential, in the state of the row.
		arrange func(h *rollbackHost)
		// refused says that the install is refused before it begins, which leaves the plugin as it is.
		refused bool
		// served says that the plugin runs once it is updated, and is served its credential.
		served bool
	}{
		{"running", func(*rollbackHost) {}, false, true},
		{"running, after the host started again", func(h *rollbackHost) { h.restart() }, false, true},
		{"disabled", func(h *rollbackHost) {
			info, err := h.pm.SetPluginEnabled(credentialPluginID, false)
			require.NoError(h.t, err)
			require.False(h.t, info.Enabled)
		}, false, false},
		{"failed: its binary is gone when the host starts", func(h *rollbackHost) {
			require.NoError(h.t, h.pm.pluginsRoot.Remove(filepath.Join(credentialPluginID, "bin", plugintypes.BinaryName())))
			h.restart()
		}, false, true},
		{"its inventory cannot be read when the host starts", func(h *rollbackHost) {
			require.NoError(h.t, os.WriteFile(h.pm.stateRoot.ResolvePath(stateFileName), []byte("{"), 0o600))
			h.restart()
		}, false, true},
		{"unloaded, and still on disk", func(h *rollbackHost) { require.NoError(h.t, h.pm.UnloadPlugin(credentialPluginID)) }, true, false},
		{"an uninstall of it could not erase", func(h *rollbackHost) {
			h.holding().hookErase(func(string, func() error) error { return credentialstore.ErrIO })
			_, err := h.pm.UninstallPlugin(credentialPluginID)
			require.Error(h.t, err, "the uninstall stays incomplete")
		}, true, false},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			h := newRollbackHost(t)
			h.useFake()
			_, err := h.pm.InstallPluginFromPath(h.archive("1.0.0"))
			require.NoError(t, err)
			id := h.mustOwn("secret-" + rollbackSentinel)
			row.arrange(h)

			original, installed := h.listed()
			disabled := !row.refused && installed && !original.Enabled
			h.pm.managers[rollbackProbe] = refusesToStart()
			if disabled {
				// The disabled candidate still commits its files and inventory, but never starts.
				h.failCommit()
			}
			_, err = h.pm.InstallPluginFromPath(h.archive("1.1.0"))
			if disabled {
				h.fixCommit()
				require.ErrorContains(t, err, "Failed to persist plugin state")
			} else {
				require.Error(t, err, "the update fails")
			}
			h.requireKeeps(id)
			if row.refused {
				return
			}
			restored, listed := h.listed()
			require.True(t, listed, "the plugin is still installed")
			require.Equal(t, "1.0.0", restored.Metadata.Version)
			require.Equal(t, row.served, restored.Enabled)

			if !disabled {
				delete(h.pm.managers, rollbackProbe)
			}
			_, err = h.pm.InstallPluginFromPath(h.archive("1.2.0"))
			require.NoError(t, err, "the update that succeeds")
			h.requireKeeps(id)
			updated, listed := h.listed()
			require.True(t, listed)
			require.Equal(t, "1.2.0", updated.Metadata.Version)
			require.Equal(t, row.served, updated.Enabled)
			if row.served {
				h.requireServed(id)
			}
		})
	}
}

// An installation that the host died in, whose inventory cannot be read at the next start, keeps its plugin's records: an inventory
// that cannot be read says nothing of what is installed, and what is not known is not erased, nor owed, because an owed erasure
// would erase the records of a plugin that did commit. The ID stays blocked on its marker, for a person to recover.
func TestTheStartKeepsTheRecordsOfAnInterruptedInstallationWhenTheInventoryCannotBeRead(t *testing.T) {
	h := newRollbackHost(t)
	h.useFake()
	archive := h.archive("1.0.0")
	h.pm.emitter = newKillOn(EventStateChange)
	stage := h.holdLoad("start", nil)
	killed := h.installingUntilKilled(archive)
	receive(t, stage.entered, "the plugin is loading, with its bind in place")
	id := h.mustOwn("secret-" + rollbackSentinel)
	stage.let()
	require.True(t, receive(t, killed, "the installation"), "the host must have died after the plugin loaded")
	require.NoError(t, os.WriteFile(h.pm.stateRoot.ResolvePath(stateFileName), []byte("{"), 0o600))

	h.restart()

	h.requireKeeps(id)
	h.requireBlockedByTheMarker(archive)
}

// The start's erase for an installation that the host died in is bounded by the budget of the start, so that a store that is held
// does not hold the start.
func TestTheStartSettlesAnInterruptedInstallationWithinABudget(t *testing.T) {
	h := newRollbackHost(t)
	h.useFake()
	h.pm.emitter = newKillOn(EventStateChange)
	stage := h.holdLoad("start", nil)
	killed := h.installingUntilKilled(h.archive("1.0.0"))
	receive(t, stage.entered, "the plugin is loading, with its bind in place")
	h.mustOwn("secret-" + rollbackSentinel)
	stage.let()
	require.True(t, receive(t, killed, "the installation"), "the host must have died after the plugin loaded")

	var bounded []bool
	h.restart(func() {
		h.pm.AddUninstallObserver(observerFunc(func(ctx context.Context, _ string) error {
			_, has := ctx.Deadline()
			bounded = append(bounded, has)
			return nil
		}))
	})

	assert.Equal(t, []bool{true}, bounded, "the observers were told once, with a deadline")
}
