package plugin

import (
	"context"
	"errors"
	"runtime"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/credentialhost"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/lifecycle"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/internal/credentialstore"
	"github.com/omniviewdev/omniview/internal/keycustody"
	logging "github.com/omniviewdev/plugin-sdk/log"
)

// The host can die at any point of a first installation. What it leaves is the recovery marker, which says that the installation
// never committed, and the next start undoes the installation from it (finishArchiveRecoveries). Where the start cannot, the ID
// stays blocked on the marker. What the start does about the plugin's credential records is the rule of eraseFailedInstall for a plugin that is not installed,
// and these tests run it from each point at which the host can die, with the real manager, the real files and a real store: the
// records are erased or owed at that start, and a plugin installed under the ID afterwards is served nothing of them.

// killOn is an emitter that ends the process, as a crash does, when it is given the event: the panic unwinds the stack, so that
// nothing after the event runs. What the dead host still had running, such as the watch over a plugin's process, ends at its next event.
type killOn struct {
	event string
	dead  atomic.Bool
}

func newKillOn(event string) *killOn {
	k := new(killOn)
	k.event = event
	return k
}

func (k *killOn) Emit(event string, _ ...any) {
	if k.dead.Load() {
		runtime.Goexit()
	}
	if event == k.event && k.dead.CompareAndSwap(false, true) {
		panic(processKilled{})
	}
}

// installingUntilKilled runs the install of the archive on a goroutine of its own, and says whether the simulated kill ended it.
func (h *rollbackHost) installingUntilKilled(archive string) <-chan bool {
	killed := make(chan bool, 1)
	go func() { killed <- runUntilKilled(func() { _, _ = h.pm.InstallPluginFromPath(archive) }) }()
	return killed
}

// restart is a start of the host over the same state root: the manager is new and runs Initialize, the store is opened again with
// the custody the host has, and the host has no fault in front of it but what before puts there, once the new records exist and
// before the start runs. What the old manager held in memory is gone.
func (h *rollbackHost) restart(before ...func()) {
	t := h.t
	t.Helper()
	pm := newTestManager(t)
	pm.stateRoot, pm.pluginsRoot = h.pm.stateRoot, h.pm.pluginsRoot
	pm.pidTracker = NewPIDTracker(pm.stateRoot)
	pm.logger = h.pm.logger
	pm.backendFactory = h.pm.backendFactory
	// The process of the host that died may still be ending: the start waits for it, however long that takes, and so does the test.
	pm.leftoverBound = context.WithCancel
	h.mu.Lock()
	h.front = &hookedStore{Store: h.f.open(t, h.custody)}
	h.mu.Unlock()
	h.pm = pm
	h.records = recordsOver(pm.stateRoot, h.source, h.custody.Kind(), pm.logger)
	pm.AddUninstallObserver(h.records)
	pm.SetCredentialRecords(h.records)
	for _, arrange := range before {
		arrange()
	}
	require.NoError(t, pm.Initialize(context.Background()))
	pm.leftoverWaits.Wait()
}

// recoverByHand is what a person does to an installation that the host died in, once they have decided that it is not to be
// completed: the staging, the plugin's directory, the recovery marker and the plugin's entry in the inventory go.
func (h *rollbackHost) recoverByHand() {
	t := h.t
	t.Helper()
	marker, err := h.pm.readArchiveRecovery(credentialPluginID)
	require.NoError(t, err)
	require.NotNil(t, marker, "precondition: the installation left its recovery marker")
	require.NoError(t, h.pm.pluginsRoot.RemoveAll(marker.Stage))
	require.NoError(t, h.pm.pluginsRoot.RemoveAll(credentialPluginID))
	require.NoError(t, h.pm.stateRoot.Remove(archiveRecoveryName(credentialPluginID)))
	h.pm.recordsMu.Lock()
	delete(h.pm.records, credentialPluginID)
	h.pm.recordsMu.Unlock()
	require.NoError(t, h.pm.writePluginStateJSON())
}

// requireBlockedByTheMarker requires what the start leaves of an installation that the host died in: the plugin is listed as
// failed, the ID cannot be installed, and no file of the installation was removed.
func (h *rollbackHost) requireBlockedByTheMarker(archive string) {
	t := h.t
	t.Helper()
	record, listed := h.listed()
	require.True(t, listed)
	assert.Equal(t, lifecycle.PhaseFailed, record.Phase)
	assert.Contains(t, record.LastError, "pending archive replacement")
	marker, err := h.pm.readArchiveRecovery(credentialPluginID)
	require.NoError(t, err)
	require.NotNil(t, marker)
	assert.False(t, marker.committed)
	_, err = h.pm.InstallPluginFromPath(archive)
	var appErr *apperror.AppError
	require.ErrorAs(t, err, &appErr)
	assert.Equal(t, "Plugin archive replacement requires recovery", appErr.Title, "the ID cannot be installed")
}

// requireUndone requires that the start undid the installation: the plugin is not listed, and neither its directory nor the marker is left.
func (h *rollbackHost) requireUndone() {
	t := h.t
	t.Helper()
	_, listed := h.listed()
	assert.False(t, listed)
	marker, err := h.pm.readArchiveRecovery(credentialPluginID)
	require.NoError(t, err)
	assert.Nil(t, marker)
	assert.NoDirExists(t, h.pm.pluginsRoot.ResolvePath(credentialPluginID))
}

// requireInstalledAgain installs the plugin again, and requires that nothing is bound for it and that nothing of its record is left
// under the state root.
func (h *rollbackHost) requireInstalledAgain(archive string, id credentialhost.CredentialID, owed []string) {
	t := h.t
	t.Helper()
	_, err := h.pm.InstallPluginFromPath(archive)
	require.NoError(t, err, "the plugin is installed again")
	h.requireServedNothing()
	h.requireNothingOf(id, owed)
}

// requireInstalledAfterRecovery recovers the installation by hand and installs the plugin again, and requires that nothing is bound for
// it and that nothing of its record is left under the state root.
func (h *rollbackHost) requireInstalledAfterRecovery(archive string, id credentialhost.CredentialID, owed []string) {
	t := h.t
	t.Helper()
	h.recoverByHand()
	_, err := h.pm.InstallPluginFromPath(archive)
	require.NoError(t, err, "the plugin is installed again")
	h.requireServedNothing()
	h.requireNothingOf(id, owed)
}

func TestAHostThatDiesDuringAFirstInstallationHasItsPluginsRecordsErasedByTheNextStart(t *testing.T) {
	refused := errors.New("the plugin refuses to start")
	rows := []struct {
		name string
		// err is how the load ends: nil is a load that succeeds, and the host dies after it.
		err error
		// arrange puts the point at which the host dies in the way of the installation.
		arrange func(h *rollbackHost)
		// erased says that the erase was made before the host died.
		erased bool
	}{
		{"after the plugin loaded, before the commit", nil, func(h *rollbackHost) { h.pm.emitter = newKillOn(EventStateChange) }, false},
		{"after the candidate was unloaded, before the erase", refused, func(h *rollbackHost) { h.pm.emitter = newKillOn(EventUnloaded) }, false},
		{"inside the store's erase, before it", refused, func(h *rollbackHost) {
			h.holding().hookErase(func(string, func() error) error { panic(processKilled{}) })
		}, false},
		{"inside the store's erase, after it", refused, func(h *rollbackHost) {
			h.holding().hookErase(func(_ string, next func() error) error {
				_ = next()
				panic(processKilled{})
			})
		}, true},
		{"after the erase, as the files are moved", refused, func(h *rollbackHost) {
			h.pm.SetPluginStateReleaser(func(string) { panic(processKilled{}) })
		}, true},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			h := newRollbackHost(t)
			h.useFake()
			archive := h.archive("1.0.0")
			row.arrange(h)
			stage := h.holdLoad("start", row.err)

			killed := h.installingUntilKilled(archive)
			receive(t, stage.entered, "the plugin is loading, with its bind in place")
			id := h.mustOwn("secret-" + rollbackSentinel)
			stage.let()
			require.True(t, receive(t, killed, "the installation"), "the host must have died at the point")

			// What the dead host left: the proof of the installation that never committed, and no inventory entry.
			marker, err := h.pm.readArchiveRecovery(credentialPluginID)
			require.NoError(t, err)
			require.NotNil(t, marker)
			assert.False(t, marker.committed)
			assert.Nil(t, marker.Previous, "it was a first installation")
			states, err := h.pm.readPluginStateJSON()
			require.NoError(t, err)
			assert.Empty(t, states)
			stillThere := recordIDs(t, h.f.open(t, h.f.custody), credentialPluginID)
			if row.erased {
				assert.Empty(t, stillThere, "the records were erased before the host died")
			} else {
				assert.Equal(t, []string{string(id)}, stillThere, "the records were still in the store when the host died")
			}

			h.restart()

			h.requireUndone()
			h.requireNothingOf(id, nil)
			h.requireInstalledAgain(archive, id, nil)
		})
	}
}

// A real process, killed with the host: the realistic form of the first row.
func TestAHostThatDiesWhileARealPluginLoadsHasItsRecordsErasedByTheNextStart(t *testing.T) {
	h := newRollbackHost(t)
	pids := h.useChild()
	archive := h.archive("1.0.0")
	h.pm.emitter = newKillOn(EventStateChange)
	stage := h.holdLoad("start", nil)

	killed := h.installingUntilKilled(archive)
	receive(t, stage.entered, "the plugin is loading, with its bind in place")
	id := h.mustOwn("secret-" + rollbackSentinel)
	stage.let()
	require.True(t, receive(t, killed, "the installation"), "the host must have died after the plugin loaded")
	// The process dies with the host. The old manager is let go of first, so that it does not recover what is no longer its own.
	h.pm.retireCredential(credentialPluginID)
	h.pm.credentialBinds.stopping.Wait()
	for _, pid := range pidsIn(t, pids) {
		killProcess(pid)
	}
	require.Equal(t, []string{string(id)}, recordIDs(t, h.f.open(t, h.f.custody), credentialPluginID), "precondition: the record is in the store")

	h.restart()

	h.requireUndone()
	h.requireNothingOf(id, nil)
	h.requireInstalledAgain(archive, id, nil)
}

// The host dies while the erasure of a store that only a person can open is recorded, at each step of the record: after the
// start that follows, the erasure is on the list, and after the one that has the store readable again it is erased.
func TestAHostThatDiesWhileAnErasureIsRecordedLeavesItOwedByTheNextStart(t *testing.T) {
	row := unreadableStoreRows()[1] // The key is missing.
	for _, step := range []string{owedStepCreate, owedStepWrite, owedStepSync, owedStepRename, owedStepDirSync} {
		t.Run(step, func(t *testing.T) {
			h := newRollbackHost(t)
			h.useFake()
			archive := h.archive("1.0.0")
			stage := h.holdLoad("start", errors.New("the plugin refuses to start"))
			killed := h.installingUntilKilled(archive)
			receive(t, stage.entered, "the plugin is loading, with its bind in place")
			id := h.mustOwn("secret-" + rollbackSentinel)
			custody, restore := row.damage(t, h.f)
			h.records.custody = custody.Kind()
			h.reopening(custody)
			h.records.owed.fault = killAt(step)
			stage.let()
			require.True(t, receive(t, killed, "the installation"), "the host must have died at the step")

			h.restart()

			h.requireUndone()
			assert.Equal(t, []string{credentialPluginID}, owedOnDisk(t, h.root()), "the start owes the erasure, whatever the host had done of it")
			assert.Equal(t, []string{credentialStoreFile}, filesHolding(t, h.root(), string(id)), "and the records are as they were")
			_, err := h.pm.CredentialBindings(t.Context(), credentialPluginID, "")
			require.Equal(t, StoredReasonErasureOwed, unavailableOf(t, err), "nothing hands them to anyone")

			custody = restore()
			h.reopening(custody)
			h.restart()

			h.requireNothingOf(id, nil)
			h.requireInstalledAgain(archive, id, nil)
		})
	}
}

// What the start does not erase: the records of a plugin that may be installed. The marker alone does not say that an installation
// never committed: the commit is the inventory and a committed marker, and the start erases only for a plugin that has neither.
// One that the inventory already lists is finished rather than undone.
func TestTheStartKeepsTheRecordsOfAPluginWhoseInstallationMayHaveCommitted(t *testing.T) {
	rows := []struct {
		name string
		// arrange makes what the dead host left say that the installation may have committed.
		arrange func(h *rollbackHost)
	}{
		{"the inventory lists the plugin", func(h *rollbackHost) {
			h.pm.recordsMu.RLock()
			record := h.pm.records[credentialPluginID].ToStateRecord()
			h.pm.recordsMu.RUnlock()
			stateMu.Lock()
			defer stateMu.Unlock()
			require.NoError(h.t, h.pm.writePluginStateRecords([]plugintypes.PluginStateRecord{record}))
		}},
		{"the marker says committed", func(h *rollbackHost) {
			marker, err := h.pm.readArchiveRecovery(credentialPluginID)
			require.NoError(h.t, err)
			require.NoError(h.t, h.pm.markArchiveCommitted(marker))
		}},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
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
			row.arrange(h)

			h.restart()

			assert.Equal(t, []string{string(id)}, recordIDs(t, h.f.open(t, h.f.custody), credentialPluginID), "the records are kept")
			assert.Empty(t, owedOnDisk(t, h.root()), "and nothing is owed")
			record, listed := h.listed()
			require.True(t, listed)
			assert.Equal(t, lifecycle.PhaseRunning, record.Phase, "the start finishes the installation that may have committed")
			marker, err := h.pm.readArchiveRecovery(credentialPluginID)
			require.NoError(t, err)
			assert.Nil(t, marker)
		})
	}
}

// An update that the host dies in has a plugin to go back to, whose records are the user's: the start erases none, whatever the
// inventory says, because the marker holds the proof that the plugin was installed.
func TestTheStartKeepsTheRecordsOfAPluginWhoseUpdateTheHostDiedIn(t *testing.T) {
	for name, unlist := range map[string]bool{"the inventory lists the plugin": false, "the inventory does not": true} {
		t.Run(name, func(t *testing.T) {
			h := newRollbackHost(t)
			h.useFake()
			_, err := h.pm.InstallPluginFromPath(h.archive("1.0.0"))
			require.NoError(t, err)
			id := h.mustOwn("secret-" + rollbackSentinel)
			stage := h.holdLoad("start", nil)

			killed := h.installingUntilKilled(h.archive("1.1.0"))
			receive(t, stage.entered, "the candidate is loading")
			// The host dies once the candidate is running, and not as it stops the original, which tells the window its state changed.
			h.pm.emitter = newKillOn(EventStateChange)
			stage.let()
			require.True(t, receive(t, killed, "the update"), "the host must have died after the candidate loaded")
			marker, err := h.pm.readArchiveRecovery(credentialPluginID)
			require.NoError(t, err)
			require.NotNil(t, marker)
			require.NotNil(t, marker.Previous, "precondition: it was an update")
			if unlist {
				stateMu.Lock()
				require.NoError(t, h.pm.writePluginStateRecords(nil))
				stateMu.Unlock()
			}

			h.restart()

			assert.Equal(t, []string{string(id)}, recordIDs(t, h.f.open(t, h.f.custody), credentialPluginID), "the records are kept")
			assert.Empty(t, owedOnDisk(t, h.root()))
			_, listed := h.listed()
			assert.True(t, listed)
		})
	}
}

// What the start cannot settle is not lost: an erase that fails, in a store that can be read, is owed.
func TestTheStartOwesWhatItCannotEraseForAnInstallationTheHostDiedIn(t *testing.T) {
	h := newRollbackHost(t)
	h.useFake()
	archive := h.archive("1.0.0")
	h.pm.emitter = newKillOn(EventStateChange)
	stage := h.holdLoad("start", nil)
	killed := h.installingUntilKilled(archive)
	receive(t, stage.entered, "the plugin is loading, with its bind in place")
	id := h.mustOwn("secret-" + rollbackSentinel)
	stage.let()
	require.True(t, receive(t, killed, "the installation"))
	h.f.custody.fail(keycustody.ErrLocked)

	h.restart()

	assert.Equal(t, []string{credentialPluginID}, owedOnDisk(t, h.root()), "the erasure is owed")
	h.f.custody.fail(nil)
	h.requireUndone()
	h.requireInstalledAgain(archive, id, nil)
}

// What the start can neither erase nor record is said, once, with the class of the error and nothing of the records, and stays as
// it was: the plugin is blocked on its marker, and a person recovers it.
func TestTheStartSaysWhatItCanNeitherEraseNorOweForAnInstallationTheHostDiedIn(t *testing.T) {
	h := newRollbackHost(t)
	h.useFake()
	archive := h.archive("1.0.0")
	h.pm.emitter = newKillOn(EventStateChange)
	stage := h.holdLoad("start", nil)
	killed := h.installingUntilKilled(archive)
	receive(t, stage.entered, "the plugin is loading, with its bind in place")
	id := h.mustOwn("secret-" + rollbackSentinel)
	stage.let()
	require.True(t, receive(t, killed, "the installation"))
	h.storeUnavailable(credentialstore.ErrIO)

	h.restart(func() { h.records.owed.fault = failAt(owedStepCreate, errors.New("disk full at /private/state")) })

	var said []string
	for _, entry := range h.f.sink.Records() {
		if entry.Message == failedInstallNotSettled {
			assert.Equal(t, logging.LevelWarn, entry.Level)
			assert.Equal(t, credentialPluginID, entry.ToMap()["pluginID"])
			assert.NotContains(t, toText(entry.ToMap()), "disk full")
			said = append(said, entry.Message)
		}
	}
	assert.Len(t, said, 1, "the start says so once")
	assert.Empty(t, owedOnDisk(t, h.root()))
	h.storeUnavailable(nil)
	assert.Equal(t, []string{string(id)}, recordIDs(t, h.f.open(t, h.f.custody), credentialPluginID), "the records are as they were")
	h.requireBlockedByTheMarker(archive)
}
