package plugin

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/lifecycle"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/internal/devcontract"
	"github.com/omniviewdev/omniview/internal/devsession"
)

// A release build has no workspace. It records its plugins' processes all the same, so that the start after a host that was killed knows of the process that the host left behind.

// asRelease is the environment of a release build.
func asRelease(t *testing.T) {
	t.Helper()
	t.Setenv("OMNIVIEW_WORKSPACE_ID", "")
	t.Setenv(devcontract.WorkspaceEnvironment, "")
}

func (h *cutHost) processRecord() (devcontract.ProcessIdentity, bool) {
	t := h.t
	t.Helper()
	var record devcontract.ProcessIdentity
	data, err := h.pm.stateRoot.ReadFile(pluginPIDFileName)
	if errors.Is(err, os.ErrNotExist) {
		return record, false
	}
	require.NoError(t, err)
	records := map[string]devcontract.ProcessIdentity{}
	require.NoError(t, json.Unmarshal(data, &records))
	record, found := records[cutPlugin]
	return record, found
}

// processRecordGone is the question that a start asks of a record (MayRun). A process that is ending is not gone yet: the system takes its executable away before
// it says that the process has ended, so what verifies a record to signal it says "gone" too early for a start that does not wait.
func processRecordGone(record devcontract.ProcessIdentity) bool {
	live, err := devsession.ProcessRecordLive(record)
	return err == nil && !live
}

const (
	orphanDirectory = "OMNIVIEW_TEST_ORPHAN_DIRECTORY"
	orphanSockets   = "OMNIVIEW_TEST_ORPHAN_SOCKETS"
)

// pluginArchive is a package whose executable is a real plugin process.
func pluginArchive(t *testing.T, version, sockets string) string {
	t.Helper()
	binary, err := os.Executable()
	require.NoError(t, err)
	literal := func(value string) *string {
		escaped := strings.ReplaceAll(value, "$", "$$")
		return &escaped
	}
	behaviour := &pluginFixtureBehaviour{
		Run: []string{*literal(binary), "-test.run=^TestProtocolChildProcess$"},
		Env: map[string]*string{protocolChildEnv: literal(strconv.Itoa(plugintypes.CurrentProtocolVersion)), protocolChildModeEnv: literal(modeOutlivesHost), "TMPDIR": literal(sockets), "TMP": literal(sockets), "TEMP": literal(sockets)},
	}
	manifest := tarEntry{name: "plugin.yaml", mode: 0o644, body: "id: " + cutPlugin + "\nname: Acme\nversion: " + version + "\ncapabilities: [resource]\n"}
	return writeTestTarball(t, append([]tarEntry{manifest}, pluginFixtureArchiveEntries(t, behaviour)...))
}

// holdTheSecondStart holds the host at the start of the second plugin process, until the test that runs it ends it.
func holdTheSecondStart() credentialProbeManager {
	starts := 0
	return credentialProbeManager{onStart: func(string) error {
		if starts++; starts == 2 {
			_, _ = os.Stdout.WriteString("\n" + killedUpdateLoading + "\n")
			_, _ = os.Stdin.Read(make([]byte, 1))
			os.Exit(1)
		}
		return nil
	}}
}

// TestHostThatLeavesAPluginProcessHelper is the host of the test below. It does nothing in a normal run.
func TestHostThatLeavesAPluginProcessHelper(t *testing.T) {
	dir := os.Getenv(orphanDirectory)
	if dir == "" {
		t.Skip("helper process of TestNothingMovesWhileThePluginProcessOfAKilledReleaseHostRuns")
	}
	h := sharedHost(t, dir)
	require.NoError(t, h.start())
	h.pm.backendFactory = nil
	h.pm.managers[rollbackProbe] = holdTheSecondStart()
	_, err := h.pm.InstallPluginFromPath(pluginArchive(t, "1.0.0", os.Getenv(orphanSockets)))
	require.NoError(t, err)
	h.use()
	_, err = h.pm.InstallPluginFromPath(pluginArchive(t, "2.0.0", os.Getenv(orphanSockets)))
	t.Fatalf("the update returned: %v", err)
}

// leftByAKilledHost is what a release host leaves when it is killed while the new version of an update loads: the old version's files moved aside, the plugin's data with the new one, and the new one's process still running.
func leftByAKilledHost(t *testing.T) (*cutHost, devcontract.ProcessIdentity) {
	t.Helper()
	asRelease(t)
	dir := filepath.Join(t.TempDir(), "state")
	host := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestHostThatLeavesAPluginProcessHelper$", "-test.count=1")
	host.Env = append(os.Environ(), orphanDirectory+"="+dir, orphanSockets+"="+shortSocketRoot(t, "or-"))
	held, err := host.StdinPipe()
	require.NoError(t, err)
	defer func() { _ = held.Close() }()
	output, err := host.StdoutPipe()
	require.NoError(t, err)
	require.NoError(t, host.Start())
	lines := bufio.NewScanner(output)
	loading := false
	for !loading && lines.Scan() {
		loading = lines.Text() == killedUpdateLoading
	}
	require.True(t, loading, "the host ended before the new version loaded")
	require.NoError(t, host.Process.Kill())
	_ = host.Wait()

	h := sharedHost(t, dir)
	h.pm = newTestManager(t)
	h.pm.stateRoot, h.pm.pluginsRoot = h.svc.RootDir(), h.svc.Plugins()
	record, found := h.processRecord()
	require.True(t, found, "a release host records the process it starts")
	t.Cleanup(func() { killProcess(record.PID) })
	require.False(t, processRecordGone(record), "precondition: the plugin's process outlived its host")

	return h, record
}

// A release host is killed while the new version of an update loads: its process lives on, with the plugin's data in the new version's directory.
func TestNothingMovesWhileThePluginProcessOfAKilledReleaseHostRuns(t *testing.T) {
	h, record := leftByAKilledHost(t)

	require.NoError(t, h.start())

	assert.Equal(t, "2.0.0", h.installedVersion(), "nothing moved")
	listed := h.pm.ListPlugins()
	require.Len(t, listed, 1)
	assert.Equal(t, string(lifecycle.PhaseFailed), listed[0].Phase)
	require.NotNil(t, listed[0].InterruptedProcess)
	assert.Equal(t, record.PID, listed[0].InterruptedProcess.PID, "the person is told which process")
	assert.Equal(t, record.Executable, listed[0].InterruptedProcess.Path)
	_, err := h.pm.ResolveInterruptedInstall(cutPlugin, true)
	require.Error(t, err)
	assert.Contains(t, err.Error(), strconv.Itoa(record.PID))
	assert.Contains(t, err.Error(), record.Executable)

	killProcess(record.PID)
	require.Eventually(t, func() bool { return processRecordGone(record) }, time.Minute, 10*time.Millisecond)
	require.NoError(t, h.start())
	h.requireWhole("1.0.0", true)
}

// A person who opens the host again at once meets the process of the one that died while it is still there: the start waits for that process, and recovers when it ends.
func TestAStartWaitsForThePluginProcessOfAKilledHostAndThenRecovers(t *testing.T) {
	h, record := leftByAKilledHost(t)
	h.bound = context.WithCancel // A bound that does not run out.

	require.NoError(t, h.start())

	assert.Equal(t, "2.0.0", h.installedVersion(), "nothing moved")
	listed := h.pm.ListPlugins()
	require.Len(t, listed, 1, "and the start does not wait for it")
	assert.Equal(t, string(lifecycle.PhaseStarting), listed[0].Phase)
	assert.Empty(t, listed[0].Interrupted, "nothing is asked of the person yet")

	killProcess(record.PID)
	h.pm.leftoverWaits.Wait()

	h.requireWhole("1.0.0", true)
}

func TestAPluginIsHeldOnceTheWaitForItsLeftProcessRunsOut(t *testing.T) {
	h, _ := updateWithDataMoved(t)
	h.backendRecord()
	var runOut context.CancelFunc
	h.bound = func(parent context.Context) (context.Context, context.CancelFunc) {
		ctx, cancel := context.WithCancel(parent)
		runOut = cancel
		return ctx, cancel
	}
	require.NoError(t, h.start())
	require.Equal(t, string(lifecycle.PhaseStarting), h.pm.ListPlugins()[0].Phase)
	require.NotNil(t, runOut)

	runOut()
	h.pm.leftoverWaits.Wait()

	listed := h.pm.ListPlugins()[0]
	assert.Equal(t, string(lifecycle.PhaseFailed), listed.Phase)
	assert.Equal(t, plugintypes.InterruptedRestorable, listed.Interrupted)
	require.NotNil(t, listed.InterruptedProcess)
	assert.Equal(t, "2.0.0", h.installedVersion(), "nothing moved")
}

func TestAPluginProcessIsRecordedBeforeItAnswersTheHost(t *testing.T) {
	asRelease(t)
	h := newCutHost(t)
	require.NoError(t, h.start())
	h.pm.backendFactory = nil
	installPluginFixture(t, h.pm, cutPlugin, []string{"resource"}, false)
	writePluginFixture(t, filepath.Join(h.pm.pluginsRoot.ResolvePath(cutPlugin), "bin"), &pluginFixtureBehaviour{SleepSeconds: 60})
	loaded := make(chan error, 1)
	go func() {
		_, err := h.pm.LoadPlugin(cutPlugin, nil)
		loaded <- err
	}()
	var record devcontract.ProcessIdentity
	require.Eventually(t, func() bool {
		recorded, found := h.processRecord()
		record = recorded
		return found
	}, 30*time.Second, 10*time.Millisecond, "a process that has said nothing is recorded")

	killProcess(record.PID)

	require.Error(t, <-loaded)
	_, found := h.processRecord()
	assert.False(t, found, "a process that ended with the load is not kept")
}

// recordWithAnotherStart leaves the record of a process that had the id of one that runs now, and started at another time.
func (h *cutHost) recordWithAnotherStart() {
	t := h.t
	t.Helper()
	h.backendRecord()
	record, found := h.processRecord()
	require.True(t, found)
	record.StartIdentity += "0"
	var err error
	record.WorkspaceID, err = h.pm.pidTracker.releaseID()
	require.NoError(t, err)
	data, err := json.Marshal(map[string]devcontract.ProcessIdentity{cutPlugin: record})
	require.NoError(t, err)
	require.NoError(t, h.pm.stateRoot.WriteFile(pluginPIDFileName, data, 0o600))
}

func TestAProcessIDThatAnotherProcessHasNowHoldsNothingBack(t *testing.T) {
	asRelease(t)
	h, _ := updateWithDataMoved(t)
	h.recordWithAnotherStart()

	require.NoError(t, h.start())

	h.requireWhole("1.0.0", true)
}

// The id a release records under is for knowing what an interrupted installation left, and for nothing else: a plugin whose earlier process lives on still starts.
func TestAReleaseStartsAPluginWhoseEarlierProcessLivesOn(t *testing.T) {
	asRelease(t)
	h := newCutHost(t)
	require.NoError(t, h.install("1.0.0"))
	id, err := h.pm.pidTracker.releaseID()
	require.NoError(t, err)
	require.NoError(t, h.pm.pidTracker.RecordOwned(cutPlugin, os.Getpid(), devsession.ProcessOwner{WorkspaceID: id, Generation: "1", Role: "plugin-backend", Source: "test"}))
	require.NoError(t, h.pm.pidTracker.Save())

	require.NoError(t, h.start())

	listed := h.pm.ListPlugins()
	require.Len(t, listed, 1)
	assert.Equal(t, string(lifecycle.PhaseRunning), listed[0].Phase, listed[0].LastError)
}

// recordOfARunningProcess leaves a release host's record of a process of the plugin that runs: this one.
func (h *cutHost) recordOfARunningProcess() {
	t := h.t
	t.Helper()
	id, err := h.pm.pidTracker.releaseID()
	require.NoError(t, err)
	require.NoError(t, h.pm.pidTracker.RecordOwned(cutPlugin, os.Getpid(), devsession.ProcessOwner{WorkspaceID: id, Generation: "1", Role: "plugin-backend", Source: "test"}))
	require.NoError(t, h.pm.pidTracker.Save())
}

// idLosses are what can happen to the file that holds a release's id.
func idLosses() map[string]func(t *testing.T, h *cutHost) {
	write := func(content string) func(t *testing.T, h *cutHost) {
		return func(t *testing.T, h *cutHost) {
			require.NoError(t, h.pm.stateRoot.WriteFile(releaseIDFileName, []byte(content), 0o600))
		}
	}
	return map[string]func(t *testing.T, h *cutHost){
		"deleted": func(t *testing.T, h *cutHost) { require.NoError(t, h.pm.stateRoot.Remove(releaseIDFileName)) },
		"emptied": write(""),
		"changed": write("31069001-b5a4-4f44-91e4-c95fa77d5439"),
	}
}

func TestAReleaseThatLostItsIDStillStartsItsPlugins(t *testing.T) {
	for name, lose := range idLosses() {
		t.Run(name, func(t *testing.T) {
			asRelease(t)
			h := newCutHost(t)
			require.NoError(t, h.install("1.0.0"))
			h.recordOfARunningProcess()
			lose(t, h)

			require.NoError(t, h.start())

			listed := h.pm.ListPlugins()
			require.Len(t, listed, 1)
			assert.Equal(t, string(lifecycle.PhaseRunning), listed[0].Phase, listed[0].LastError)
		})
	}
}

func TestAReleaseThatLostItsIDStillHoldsBackWhatALiveProcessUses(t *testing.T) {
	for name, lose := range idLosses() {
		t.Run(name, func(t *testing.T) {
			asRelease(t)
			h, _ := updateWithDataMoved(t)
			h.recordOfARunningProcess()
			lose(t, h)

			require.NoError(t, h.start())

			assert.Equal(t, "2.0.0", h.installedVersion(), "nothing moved")
			require.NotNil(t, h.pm.ListPlugins()[0].InterruptedProcess)
		})
	}
}

func TestAReleaseDropsTheRecordOfAProcessThatIsGoneWhateverItsID(t *testing.T) {
	asRelease(t)
	h := newCutHost(t)
	require.NoError(t, h.start())
	h.recordWithAnotherStart()
	require.NoError(t, h.pm.stateRoot.Remove(releaseIDFileName))

	require.NoError(t, h.start())

	_, found := h.processRecord()
	assert.False(t, found)
}

// Several plugins load at once, and on the first start each of them asks for the id.
func TestEveryPluginThatLoadsAtOnceIsRecordedUnderOneID(t *testing.T) {
	h := newCutHost(t)
	for range 20 {
		tracker := NewPIDTracker(h.pm.stateRoot)
		ids := make([]string, 8)
		start := make(chan struct{})
		var done sync.WaitGroup
		for i := range ids {
			done.Go(func() {
				<-start
				id, err := tracker.releaseID()
				assert.NoError(t, err)
				ids[i] = id
			})
		}
		close(start)
		done.Wait()
		kept, err := h.pm.stateRoot.ReadFile(releaseIDFileName)
		require.NoError(t, err)
		for _, id := range ids {
			require.Equal(t, string(kept), id)
		}
		require.NoError(t, h.pm.stateRoot.Remove(releaseIDFileName))
	}
}
