package plugin

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/lifecycle"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/networker"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
	"github.com/omniviewdev/plugin-sdk/pkg/types/capability"
	lc "github.com/omniviewdev/plugin-sdk/pkg/v1/lifecycle"
	sdknetworker "github.com/omniviewdev/plugin-sdk/pkg/v1/networker"
)

func TestAHandshakeLineThatNeverEndsIsBoundedByTheStartTimeoutAndTheProcessEnds(t *testing.T) {
	for name, raw := range map[string]string{
		"a handshake line with no end":     "1|1|unix|/tmp/nowhere|grpc",
		"a handshake line with no content": "",
	} {
		t.Run(name, func(t *testing.T) {
			pm := newTestManager(t)
			recorder := &testRecordingEmitter{}
			pm.emitter = recorder
			pm.startTimeout = 500 * time.Millisecond
			fixture := installProtocolPlugin(t, pm, "acme", 1, modeRaw)
			t.Setenv(protocolChildRawEnv, raw)
			loaded := make(chan error, 1)
			started := time.Now()
			go func() {
				_, err := pm.LoadPlugin("acme", nil)
				loaded <- err
			}()

			select {
			case err := <-loaded:
				require.Error(t, err)
			case <-time.After(10 * time.Second):
				for _, pid := range pidsIn(t, fixture.pids) {
					killProcess(pid)
				}
				require.FailNow(t, "the load did not answer: a handshake line that never ends held it past the start timeout")
			}

			assert.Less(t, time.Since(started), 5*time.Second, "bounded by the start timeout, which this manager has lowered to 500 ms")
			assert.Equal(t, []string{"timeout"}, causesOf(toldUnloaded(t, recorder.getEvents())), "the window was told: %v", names(recorder.getEvents()))
			processEnds(t, fixture.pids)
		})
	}
}

const (
	modeForward     = "forward"
	modeHangForward = "hang-forward"
)

type shutdownForwards struct{ sdknetworker.Provider }

func (shutdownForwards) ListPortForwardSessions(*sdktypes.PluginContext) ([]*sdknetworker.PortForwardSession, error) {
	return []*sdknetworker.PortForwardSession{{ID: "one"}, {ID: "two"}}, nil
}

func (shutdownForwards) ClosePortForwardSession(_ *sdktypes.PluginContext, id string) (*sdknetworker.PortForwardSession, error) {
	protocolChildHeard("closed:" + id)
	return &sdknetworker.PortForwardSession{ID: id}, nil
}

func pendingInfoCall(t *testing.T, backend plugintypes.PluginBackend, fixture protocolFixture) <-chan error {
	t.Helper()
	raw, err := backend.Dispense("lifecycle")
	require.NoError(t, err)
	client, ok := raw.(*lc.Client)
	require.True(t, ok)
	pending := make(chan error, 1)
	go func() {
		_, callErr := client.GetInfo(context.Background())
		pending <- callErr
	}()
	require.Eventually(t, func() bool {
		return strings.Contains(strings.Join(heardBy(t, fixture), " "), "/GetInfo")
	}, 3*time.Second, 10*time.Millisecond)
	return pending
}

func TestQuitRetiresRemoteForwardsAndReleasesPendingCalls(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{modeForward, modeHangForward} {
		t.Run(mode, func(t *testing.T) {
			pm := newTestManager(t)
			fixture := installShutdownPlugin(t, pm, mode)
			backend, _, err := createWithin(t, pm, fixture, 10*time.Second)
			require.NoError(t, err)
			t.Cleanup(backend.Kill)
			meta := config.PluginMeta{ID: "acme", Capabilities: []string{"networker"}}
			pm.records["acme"] = &plugintypes.PluginRecord{ID: "acme", Metadata: meta, Phase: lifecycle.PhaseRunning, Backend: backend}
			ctrl := networker.NewController(pm.logger, nil, nil)
			pm.connlessControllers[capability.Networker] = ctrl
			ctrl.OnPluginInit("acme", meta)
			require.NoError(t, ctrl.OnPluginStart("acme", meta, backend))
			require.Contains(t, strings.Join(sessionFiles(t, pm, "acme"), " "), ".running")

			var pending <-chan error
			if mode == modeHangForward {
				pending = pendingInfoCall(t, backend, fixture)
			}

			started := time.Now()
			pm.Shutdown()
			t.Logf("manager quit: %v", time.Since(started))
			require.Less(t, time.Since(started), 4*time.Second)
			require.True(t, backend.Exited())
			processEnds(t, fixture.pids)
			require.False(t, ctrl.HasPlugin("acme"))
			require.NotContains(t, strings.Join(sessionFiles(t, pm, "acme"), " "), ".running")
			heard := heardBy(t, fixture)
			require.Contains(t, strings.Join(heard, " "), "/ListPortForwardSessions")
			if mode == modeForward {
				require.Contains(t, heard, "closed:one")
				require.Contains(t, heard, "closed:two")
				require.Contains(t, heard, controllerShutdown)
			} else {
				require.NotContains(t, heard, controllerShutdown)
				select {
				case callErr := <-pending:
					require.Error(t, callErr)
				case <-time.After(time.Second):
					t.Fatal("pending provider request survived quit")
				}
			}
		})
	}
}

// The main loop can be draining other quit hooks before bootstrap calls
// Shutdown. A pending RPC must release its caller even in that interval.
func TestQuitDeadlineReleasesPendingCallBeforeServiceShutdown(t *testing.T) {
	t.Parallel()
	pm := newTestManager(t)
	fixture := installShutdownPlugin(t, pm, modeHangForward)
	backend, _, err := createWithin(t, pm, fixture, 10*time.Second)
	require.NoError(t, err)
	t.Cleanup(backend.Kill)
	app, quit := context.WithCancel(t.Context())
	defer quit()
	pm.Run(app)
	pending := pendingInfoCall(t, backend, fixture)
	quit()
	select {
	case callErr := <-pending:
		require.Error(t, callErr)
	case <-time.After(remoteQuitBudget + 2*time.Second):
		t.Fatal("quit blocked before bootstrap shutdown")
	}
	processEnds(t, fixture.pids)
	require.NotContains(t, heardBy(t, fixture), controllerShutdown)
	pm.Shutdown()
}

func TestQuitFencesHealthAndLateCrashReports(t *testing.T) {
	pm := newTestManager(t)
	hc := NewHealthChecker(pm.logger, pm)
	pm.healthChecker = hc
	backend := plugintypes.NewInProcessBackend(plugintypes.InProcessBackendConfig{
		HealthCheck: func() bool {
			t.Error("probed a retiring generation")
			return true
		},
	})
	record := &plugintypes.PluginRecord{ID: "acme", Phase: lifecycle.PhaseRunning, Backend: backend}
	pm.records["acme"] = record
	pm.quit.begin()
	hc.checkAll()
	pm.handleProbedCrash("acme", record, backend)
	require.Equal(t, lifecycle.PhaseRunning, record.Phase)
	pm.Shutdown()
	require.True(t, backend.Exited())
	_, err := pm.LoadPlugin("acme", nil)
	require.ErrorIs(t, err, context.Canceled)
}

func TestAcceptedPluginCloseDoesNotWaitForUnresponsiveShutdown(t *testing.T) {
	t.Parallel()
	for name, stop := range map[string]func(backend plugintypes.PluginBackend){
		"Stop": func(backend plugintypes.PluginBackend) { _ = backend.Stop() },
		"Kill": func(backend plugintypes.PluginBackend) { backend.Kill() },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			pm := newTestManager(t)
			fixture := installShutdownPlugin(t, pm, modeHangShutdown)
			backend, _, err := createWithin(t, pm, fixture, 10*time.Second)
			require.NoError(t, err)
			stopped := make(chan struct{})
			go func() {
				stop(backend)
				close(stopped)
			}()
			select {
			case <-stopped:
			case <-time.After(4 * time.Second):
				for _, pid := range pidsIn(t, fixture.pids) {
					killProcess(pid)
				}
				t.Fatal("go-plugin close blocked on an unanswered controller request")
			}
			backend.Kill()
			processEnds(t, fixture.pids)
			require.Contains(t, heardBy(t, fixture), controllerShutdown)
		})
	}
}
