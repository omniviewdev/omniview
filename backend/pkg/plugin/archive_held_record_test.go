package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/lifecycle"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/internal/devcontract"
	"github.com/omniviewdev/omniview/internal/devsession"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
)

// What is kept of a plugin, and of its process, while something else is done: the record of a process that runs, the entry in the state file of a plugin that is being started again, and what a held plugin says.

// stateVersion is the version the state file lists the plugin with, or "".
func (h *cutHost) stateVersion() string {
	states, err := h.pm.readPluginStateJSON()
	require.NoError(h.t, err)
	state, _ := stateOf(states, cutPlugin)
	return state.Metadata.Version
}

// releaseOwner is what a release build records a process under.
func (h *cutHost) releaseOwner() devsession.ProcessOwner {
	id, err := h.pm.pidTracker.releaseID()
	require.NoError(h.t, err)
	return devsession.ProcessOwner{WorkspaceID: id, Generation: "1", Role: "plugin-backend", Source: "test"}
}

// otherProcess starts a process that runs until it is ended, and answers its id and its end.
func otherProcess(t *testing.T) (int, func()) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("no sleep command")
	}
	child := exec.CommandContext(t.Context(), "sleep", "300")
	require.NoError(t, child.Start())
	ended := false
	end := func() {
		if !ended {
			ended = true
			require.NoError(t, child.Process.Kill())
			_ = child.Wait()
		}
	}
	t.Cleanup(end)
	return child.Process.Pid, end
}

func TestTheRecordOfAProcessThatRunsIsNotForgotten(t *testing.T) {
	asRelease(t)
	h := newCutHost(t)
	h.recordOfARunningProcess()

	// A load that ends forgets its process, and another plugin's load saves the records.
	h.pm.forgetBackendProcess(cutPlugin)
	require.NoError(t, h.pm.pidTracker.Save())

	require.Error(t, h.pm.processMayRun(cutPlugin), "the process still runs")
}

// A process is recorded as it starts and again once it has answered, when the program it runs may be another: the second record takes the first one's place with nothing forgotten in between.
func TestAProcessIsRecordedAgainOverItsOwnRecord(t *testing.T) {
	h := newCutHost(t)
	owner := devsession.ProcessOwner{WorkspaceID: "6ba7b810-9dad-11d1-80b4-00c04fd430c8", Generation: "1", Role: "plugin-backend", Source: "test"}
	record, err := devsession.CaptureProcess(os.Getpid(), owner)
	require.NoError(t, err)
	record.Executable += "-as-it-started"
	data, err := json.Marshal(map[string]devcontract.ProcessIdentity{cutPlugin: record})
	require.NoError(t, err)
	require.NoError(t, h.pm.stateRoot.WriteFile(pluginPIDFileName, data, 0o600))

	require.NoError(t, h.pm.pidTracker.RecordOwned(cutPlugin, os.Getpid(), owner))
}

// A release build starts a plugin beside a process of it that an earlier host left. The record of that one stays when the new one ends.
func TestAnEarlierProcessKeepsItsRecordWhenAnotherOfThePluginStarts(t *testing.T) {
	asRelease(t)
	h := newCutHost(t)
	pid, end := otherProcess(t)
	h.recordOfARunningProcess()
	h.pm.pidTracker = NewPIDTracker(h.pm.stateRoot) // Another host, which knows the earlier process from the file alone.
	require.NoError(t, h.pm.pidTracker.RecordOwned(cutPlugin, pid, h.releaseOwner()))
	require.NoError(t, h.pm.pidTracker.Save())

	end()
	h.pm.forgetBackendProcess(cutPlugin)
	require.NoError(t, h.start())

	require.Error(t, h.pm.processMayRun(cutPlugin), "the earlier process still runs")
}

// The system does not always say what a live process runs (Linux, of one that keeps its memory to itself; either system, of another user's). Its start says enough to know whether it is still there.
func TestAProcessWhoseProgramCannotBeReadIsStillRecorded(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("needs a live process that this user may not inspect")
	}
	h, _ := updateWithDataMoved(t)
	asRelease(t)

	assert.NoError(t, h.pm.recordBackendProcess(cutPlugin, h.pm.pluginsRoot.ResolvePath(cutPlugin), 1))
	require.NoError(t, h.start())

	assert.Equal(t, "2.0.0", h.installedVersion(), "nothing moved")
}

// writingMeanwhile makes the next load of the host have another plugin's write of the state file in the middle of it, and answers what the plugin's entry was then.
func (h *cutHost) writingMeanwhile(see func()) {
	load := h.pm.backendFactory
	h.pm.backendFactory = func(meta config.PluginMeta, location string) (plugintypes.PluginBackend, error) {
		require.NoError(h.t, h.pm.writePluginStateJSON())
		see()
		return load(meta, location)
	}
}

func TestAReloadKeepsThePluginInTheStateFileWhileItStarts(t *testing.T) {
	h := newCutHost(t)
	require.NoError(t, h.install("1.0.0"))
	seen := ""
	h.writingMeanwhile(func() { seen = h.stateVersion() })

	_, err := h.pm.ReloadPlugin(cutPlugin)

	require.NoError(t, err)
	assert.Equal(t, "1.0.0", seen)
}

// A recovery that waited for a process keeps the plugin's entry while it starts the version that it put back.
func TestARecoveryAfterAWaitKeepsThePluginInTheStateFileWhileItStarts(t *testing.T) {
	h, _ := updateWithDataMoved(t)
	pid, end := otherProcess(t)
	require.NoError(t, h.pm.pidTracker.RecordOwned(cutPlugin, pid, h.releaseOwner()))
	require.NoError(t, h.pm.pidTracker.Save())
	seen := ""
	h.bound = func(parent context.Context) (context.Context, context.CancelFunc) {
		h.writingMeanwhile(func() { seen = h.stateVersion() })
		end()
		return context.WithCancel(parent)
	}

	require.NoError(t, h.start())
	h.pm.leftoverWaits.Wait()

	assert.Equal(t, "1.0.0", seen)
}

// endedWithTheBound is a start over which the recorded process has ended by the time its wait does: the wait answers with its bound's error.
func (h *cutHost) endedWithTheBound() {
	h.backendRecord()
	h.bound = func(parent context.Context) (context.Context, context.CancelFunc) {
		require.NoError(h.t, h.pm.stateRoot.Remove(pluginPIDFileName))
		ctx, cancel := context.WithCancel(parent)
		cancel()
		return ctx, cancel
	}
}

func TestAProcessThatEndedAsTheWaitDidIsRecoveredAfter(t *testing.T) {
	h, _ := updateWithDataMoved(t)
	h.endedWithTheBound()

	require.NoError(t, h.start())
	h.pm.leftoverWaits.Wait()

	h.requireWhole("1.0.0", true)
}

func TestAPluginHeldAfterTheWaitSaysWhatHoldsItNow(t *testing.T) {
	h, recovery := updateWithDataMoved(t)
	h.anotherStage(recovery)
	h.endedWithTheBound()

	require.NoError(t, h.start())
	h.pm.leftoverWaits.Wait()

	listed := h.pm.ListPlugins()
	require.Len(t, listed, 1)
	assert.Nil(t, listed[0].InterruptedProcess)
	assert.NotContains(t, listed[0].LastError, "may still be running")
}

func TestAPersonPutsBackAPluginInASafeStart(t *testing.T) {
	h := heldUpdate(t)
	h.pm.safeStart.Store(true)

	info, err := h.pm.ResolveInterruptedInstall(cutPlugin, true)

	require.NoError(t, err)
	assert.Equal(t, string(lifecycle.PhaseStopped), info.Phase)
	assert.Equal(t, "1.0.0", info.Metadata.Version)
	assert.Equal(t, "1.0.0", h.installedVersion())
	require.NoError(t, h.pm.writePluginStateJSON())
	assert.Equal(t, "1.0.0", h.stateVersion())
}

// A choice that moved files and then failed still tells the window, which lists what was kept.
func TestAChoiceThatFailedAfterItMovedFilesTellsTheWindow(t *testing.T) {
	for name, restore := range map[string]bool{"put back": true, "remove": false} {
		t.Run(name, func(t *testing.T) {
			counted := heldUpdate(t)
			changes := counted.cutAfter(-1)
			_, err := counted.pm.ResolveInterruptedInstall(cutPlugin, restore)
			require.NoError(t, err)
			h := heldUpdate(t)
			events := &testRecordingEmitter{}
			h.pm.emitter = events
			h.cutAfter(*changes - 1)

			_, err = h.pm.ResolveInterruptedInstall(cutPlugin, restore)

			require.Error(t, err)
			told := false
			for _, event := range events.getEvents() {
				told = told || event.event == EventInventoryChanged
			}
			assert.True(t, told)
		})
	}
}

// A recovery that fails after it wrote the previous version's record leaves that record: what was read before it, the new version's, is neither loaded nor written back.
func TestARecoveryWhoseEndFailsNeverGivesTheOldVersionTheNewOnesRecord(t *testing.T) {
	uncommitted := func() *cutHost {
		h, _ := cutWhere(t, "1.0.0", "2.0.0", func(h *cutHost, recovery *archiveRecovery) bool {
			return !recovery.committed && h.stateVersion() == "2.0.0"
		})
		return h
	}
	// written is the version the state file holds, read without the host's lock: a change may be asked for under it.
	written := func(h *cutHost) string {
		data, err := os.ReadFile(h.pm.stateRoot.ResolvePath(stateFileName))
		require.NoError(t, err)
		var states []plugintypes.PluginStateRecord
		require.NoError(t, json.Unmarshal(data, &states))
		state, _ := stateOf(states, cutPlugin)
		return state.Metadata.Version
	}
	counted := uncommitted()
	changes := counted.cutAfter(-1)
	require.NoError(t, counted.start())
	restored := 0
	for m := range *changes {
		h := uncommitted()
		asked, atFailure := 0, ""
		h.svc.InterruptChanges(func() error {
			if asked++; asked != m+1 {
				return nil
			}
			atFailure = written(h)
			return errors.New("the disk is full")
		})
		_ = h.start()
		h.uncut()

		if atFailure == "1.0.0" {
			restored++
			assert.Equal(t, "1.0.0", h.stateVersion(), "change %d failed", m)
		}
	}
	require.Positive(t, restored, "no failure came after the record was restored")
}

// An entry that names no process, as far as it can be read, is not kept beside the new one, where it would hold recoveries back for good.
func TestAnEntryThatNamesNoProcessIsDroppedWhenTheNextStarts(t *testing.T) {
	asRelease(t)
	h := newCutHost(t)
	data, err := json.Marshal(map[string]devcontract.ProcessIdentity{cutPlugin: {PID: os.Getpid(), StartIdentity: "another", Role: "plugin-backend"}})
	require.NoError(t, err)
	require.NoError(t, h.pm.stateRoot.WriteFile(pluginPIDFileName, data, 0o600))
	pid, end := otherProcess(t)
	require.NoError(t, h.pm.pidTracker.RecordOwned(cutPlugin, pid, h.releaseOwner()))
	require.NoError(t, h.pm.pidTracker.Save())

	end()
	h.pm.forgetBackendProcess(cutPlugin)
	require.NoError(t, h.pm.pidTracker.Save())

	require.NoError(t, h.pm.processMayRun(cutPlugin))
}

// The system can say that a process ended before its process table drops it.
func TestAProcessTheSystemSaysEndedIsGoneWhileItsTableStillListsIt(t *testing.T) {
	h, _ := updateWithDataMoved(t)
	h.backendRecord() // This process: the table lists it throughout.
	h.bound = func(parent context.Context) (context.Context, context.CancelFunc) {
		h.pm.leftoverEnd = func(context.Context, devcontract.ProcessIdentity) error { return nil }
		return context.WithCancel(parent)
	}

	require.NoError(t, h.start())
	h.pm.leftoverWaits.Wait()

	h.requireWhole("1.0.0", true)
}

// The end of one process says nothing of another that the plugin has a record of.
func TestTheEndOfOneProcessKeepsTheRecordOfAnother(t *testing.T) {
	asRelease(t)
	h := newCutHost(t)
	pid, _ := otherProcess(t)
	h.recordOfARunningProcess()
	require.NoError(t, h.pm.pidTracker.RecordOwned(cutPlugin, pid, h.releaseOwner()))
	require.NoError(t, h.pm.pidTracker.Save())
	newest, found := h.processRecord()
	require.True(t, found)

	require.NoError(t, h.pm.pidTracker.Ended(newest))

	require.ErrorContains(t, h.pm.processMayRun(cutPlugin), strconv.Itoa(os.Getpid()))
}

// whenSaid runs do as the host says message.
type whenSaid struct {
	message string
	do      func()
}

func (w whenSaid) Write(_ context.Context, record logging.Record) error {
	if record.Message == w.message {
		w.do()
	}
	return nil
}

// A left process can end just after the start looked at it and held its plugin for it: that start still ends the installation, and nobody is asked to.
func TestAProcessThatEndsAsTheStartHoldsItsPluginIsRecoveredByThatStart(t *testing.T) {
	h, _ := updateWithDataMoved(t)
	pid, end := otherProcess(t)
	require.NoError(t, h.pm.pidTracker.RecordOwned(cutPlugin, pid, h.releaseOwner()))
	require.NoError(t, h.pm.pidTracker.Save())
	h.bound = context.WithCancel
	h.logger = logging.New(logging.Config{Name: "plugins", Backend: logging.NewSinkBackend(whenSaid{"interrupted installation was not recovered", end}),
		Level: logging.NewLevelController(logging.LevelDebug)})

	require.NoError(t, h.start())
	h.pm.leftoverWaits.Wait()

	h.requireWhole("1.0.0", true)
}

// asTheStartHolds has the next host do as it says that it could not recover the installation.
func (h *cutHost) asTheStartHolds(do func()) {
	h.logger = logging.New(logging.Config{Name: "plugins", Backend: logging.NewSinkBackend(whenSaid{"interrupted installation was not recovered", do}),
		Level: logging.NewLevelController(logging.LevelDebug)})
}

// A marker that cannot be read any more is moved aside, and there is then nothing to wait for.
func TestAPluginWhoseMarkerCannotBeReadAfterTheStartHeldItIsNotListedAsStarting(t *testing.T) {
	h, _ := updateWithDataMoved(t)
	h.backendRecord()
	h.asTheStartHolds(func() {
		require.NoError(t, h.pm.stateRoot.WriteFile(archiveRecoveryName(cutPlugin), []byte("{"), 0o600))
	})

	require.NoError(t, h.start())

	listed := h.pm.ListPlugins()
	require.Len(t, listed, 1)
	assert.Equal(t, string(lifecycle.PhaseFailed), listed[0].Phase)
	assert.Contains(t, listed[0].LastError, "moved aside")
}

// A process that could not be looked at as the start held its plugin may be gone a moment later: it is asked after once more.
func TestAProcessThatCouldNotBeLookedAtIsAskedAfterOnceMore(t *testing.T) {
	h, _ := updateWithDataMoved(t)
	data, err := json.Marshal(map[string]devcontract.ProcessIdentity{cutPlugin: {PID: os.Getpid(), StartIdentity: "unreadable", Role: "plugin-backend"}})
	require.NoError(t, err)
	require.NoError(t, h.pm.stateRoot.WriteFile(pluginPIDFileName, data, 0o600))
	h.asTheStartHolds(func() { require.NoError(t, h.pm.stateRoot.Remove(pluginPIDFileName)) })

	require.NoError(t, h.start())

	h.requireWhole("1.0.0", true)
}

// A plugin can have left more than one process: the one wait is for each of them.
func TestAStartWaitsForEveryProcessThatAPluginLeft(t *testing.T) {
	h, _ := updateWithDataMoved(t)
	ends := map[int]func(){}
	for range 2 {
		pid, end := otherProcess(t)
		ends[pid] = end
		require.NoError(t, h.pm.pidTracker.RecordOwned(cutPlugin, pid, h.releaseOwner()))
		require.NoError(t, h.pm.pidTracker.Save())
	}
	var waited []context.Context
	h.bound = func(parent context.Context) (context.Context, context.CancelFunc) {
		h.pm.leftoverEnd = func(ctx context.Context, process devcontract.ProcessIdentity) error {
			waited = append(waited, ctx)
			ends[process.PID]()
			return nil
		}
		return context.WithCancel(parent)
	}

	require.NoError(t, h.start())
	h.pm.leftoverWaits.Wait()

	require.Len(t, waited, 2)
	assert.Equal(t, waited[0], waited[1], "within the same bound")
	h.requireWhole("1.0.0", true)
}
