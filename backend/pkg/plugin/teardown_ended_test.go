package plugin

import (
	"os"
	"runtime"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/omniviewdev/plugin-sdk/pkg/config"
	"github.com/omniviewdev/plugin-sdk/pkg/types/capability"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/lifecycle"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
)

// unreapedBackend is a plugin process that is gone and that the host has not reaped: it answers no probe.
type unreapedBackend struct{ capDetectingBackend }

func (*unreapedBackend) Healthy() bool { return false }

// A crashed plugin is turned off also while its process is not reaped yet: what it held of the process cannot be closed,
// and the process answers nothing. A process that answers and refuses to stop is still a failure.
func TestACrashedPluginThatIsNotReapedIsTurnedOff(t *testing.T) {
	for _, tc := range []struct {
		name    string
		phase   lifecycle.PluginPhase
		backend plugintypes.PluginBackend
		refused bool
	}{
		{"before the crash is noticed", lifecycle.PhaseRunning, &unreapedBackend{}, false},
		{"while the host recovers it", lifecycle.PhaseRecovering, &unreapedBackend{}, false},
		{"a process that answers", lifecycle.PhaseRunning, &capDetectingBackend{}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pm := newTestManager(t)
			// What a provider's close answers once its connection is gone.
			gone := status.Error(codes.Unavailable, "resource transport failed")
			pm.connlessControllers[capability.Resource] = &lifecycleFailureController{stop: gone, shutdown: gone}
			pm.records["acme"] = &plugintypes.PluginRecord{
				ID: "acme", Enabled: true, Phase: tc.phase, Backend: tc.backend,
				Metadata: config.PluginMeta{ID: "acme", Capabilities: []string{"resource"}}, Capabilities: []capability.Capability{capability.Resource},
			}

			info, err := pm.SetPluginEnabled("acme", false)

			require.False(t, info.Enabled)
			if tc.refused {
				require.ErrorIs(t, err, gone)
				return
			}
			require.NoError(t, err)
			require.Equal(t, lifecycle.PhaseInstalled, pm.records["acme"].Phase)
		})
	}
}

// A crashed plugin whose output something it started holds open is never reaped while that runs, and go-plugin's Kill
// waits for it: turning the plugin off returns all the same, and so does everything that waits for the plugin's lock.
func TestAPluginWhoseChildHoldsItsOutputIsTurnedOff(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fixture starts a sleep")
	}
	t.Parallel()
	pm := newTestManager(t)
	fixture := installShutdownPlugin(t, pm, modeHoldsOutput)
	backend, _, err := createWithin(t, pm, fixture, 10*time.Second)
	require.NoError(t, err)
	t.Cleanup(func() {
		endHelper(fixture)
		backend.Kill()
	})
	gone := status.Error(codes.Unavailable, "resource transport failed")
	pm.connlessControllers[capability.Resource] = &lifecycleFailureController{stop: gone, shutdown: gone}
	pm.records["acme"] = &plugintypes.PluginRecord{
		ID: "acme", Enabled: true, Phase: lifecycle.PhaseRecovering, Backend: backend,
		Metadata: config.PluginMeta{ID: "acme", Capabilities: []string{"resource"}}, Capabilities: []capability.Capability{capability.Resource},
	}
	pids := pidsIn(t, fixture.pids)
	require.Len(t, pids, 1)
	crashed, err := os.FindProcess(pids[0])
	require.NoError(t, err)
	require.NoError(t, crashed.Kill())

	done := make(chan error, 1)
	go func() {
		_, turnedOff := pm.SetPluginEnabled("acme", false)
		done <- turnedOff
	}()

	select {
	case err = <-done:
		require.NoError(t, err)
		require.Equal(t, lifecycle.PhaseInstalled, pm.records["acme"].Phase)
		require.False(t, backend.Exited(), "the case under test: the process is gone and not reaped")
	case <-time.After(killBound + 10*time.Second):
		t.Fatal("turning the plugin off waited for the child that holds the plugin's output")
	}
}

// endHelper ends what the child of a fixture started to hold its output.
func endHelper(fixture protocolFixture) {
	helper, err := os.ReadFile(fixture.heard + ".helper")
	if err != nil {
		return
	}
	if pid, parseErr := strconv.Atoi(string(helper)); parseErr == nil {
		if process, findErr := os.FindProcess(pid); findErr == nil {
			_ = process.Kill()
		}
	}
}

// A plugin that ends without a word to the host, with its output held open, fails its load within the bounds: the
// plugin's lock is not held for as long as what it started lives.
func TestALoadThatFailsWithTheOutputHeldReturns(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fixture starts a sleep")
	}
	t.Parallel()
	pm := newTestManager(t)
	pm.startTimeout = 2 * time.Second
	fixture := installShutdownPlugin(t, pm, modeHoldsOutputAndLeaves)
	t.Cleanup(func() { endHelper(fixture) })

	_, _, err := createWithin(t, pm, fixture, pm.startTimeout+killBound+10*time.Second)

	require.Error(t, err)
}

// A process that was reaped between two quick probes is recovered at once: its exit needs no further failure.
func TestAReapedProcessIsRecoveredByAQuickProbe(t *testing.T) {
	pm := newTestManager(t)
	fixture := installShutdownPlugin(t, pm, "")
	backend, _, err := createWithin(t, pm, fixture, 10*time.Second)
	require.NoError(t, err)
	t.Cleanup(backend.Kill)
	external, ok := backend.(*plugintypes.ExternalBackend)
	require.True(t, ok)
	hc := NewHealthChecker(testLogger(t), pm)
	pm.healthChecker = hc
	hc.retryInterval = 5 * time.Millisecond
	record := &plugintypes.PluginRecord{
		ID: "acme", Phase: lifecycle.PhaseRunning, Backend: backend,
		StateMachine: lifecycle.NewPluginStateMachine("acme", lifecycle.PhaseRunning),
	}
	pm.records["acme"] = record
	pids := pidsIn(t, fixture.pids)
	require.Len(t, pids, 1)
	crashed, err := os.FindProcess(pids[0])
	require.NoError(t, err)
	require.NoError(t, crashed.Kill())
	require.Eventually(t, external.ProcessExited, 5*time.Second, 10*time.Millisecond)

	hc.probeAgainSoon("acme", record, external)

	require.Eventually(t, func() bool { return hc.IsInCrashCycle("acme") }, 5*time.Second, 10*time.Millisecond)
	hc.CancelRecovery("acme")
}
