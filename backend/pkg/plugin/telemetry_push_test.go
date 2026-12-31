package plugin

import (
	"context"
	"errors"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/internal/telemetry"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/live"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/privacy"
	sdklifecycle "github.com/omniviewdev/plugin-sdk/pkg/v1/lifecycle"
	lifecyclepb "github.com/omniviewdev/plugin-sdk/proto/v1/lifecycle"
)

// inProcessLifecycle answers SetTelemetryConfig with the SDK's own lifecycle server, so the
// test sees what a plugin does with each send.
type inProcessLifecycle struct {
	server *sdklifecycle.Server
	mu     sync.Mutex
	sends  []*lifecyclepb.TelemetryConfig
}

func newInProcessLifecycle(state *live.State) *inProcessLifecycle {
	return &inProcessLifecycle{server: &sdklifecycle.Server{Telemetry: state}}
}

func (c *inProcessLifecycle) SetTelemetryConfig(
	ctx context.Context, cfg *lifecyclepb.TelemetryConfig,
) (*lifecyclepb.TelemetryConfigAck, error) {
	c.mu.Lock()
	c.sends = append(c.sends, cfg)
	c.mu.Unlock()
	return c.server.SetTelemetryConfig(ctx, cfg)
}

func (c *inProcessLifecycle) sent() []*lifecyclepb.TelemetryConfig {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]*lifecyclepb.TelemetryConfig(nil), c.sends...)
}

type lifecycleBackend struct {
	plugintypes.PluginBackend
	client any
	err    error
}

func (b *lifecycleBackend) Dispense(name string) (interface{}, error) {
	if name != "lifecycle" {
		return nil, errors.New("unexpected capability " + name)
	}
	return b.client, b.err
}

func newTelemetryPushManager(t *testing.T) *pluginManager {
	t.Helper()
	return joined(&pluginManager{logger: testLogger(t)})
}

func requireLevel(t *testing.T, state *live.State, want privacy.Level) {
	t.Helper()
	require.Eventually(t, func() bool { return state.Level() == want }, 2*time.Second, 5*time.Millisecond,
		"plugin level is %q, want %q", state.Level(), want)
}

func TestRunningPluginFollowsTheLevelWithNoRestart(t *testing.T) {
	pm := newTelemetryPushManager(t)
	state := live.New(privacy.LevelAll)
	client := newInProcessLifecycle(state)
	pm.attachTelemetryConfig("k8s", &lifecycleBackend{client: client})
	require.Empty(t, client.sent(), "before the host sets a level, the plugin keeps its launch level")

	// Plan 03 acceptance 2.1: all, then off, then all again, on a running plugin.
	for _, level := range []privacy.Level{privacy.LevelAll, privacy.LevelOff, privacy.LevelAll} {
		SetTelemetryLevel(pm, string(level))
		requireLevel(t, state, level)
	}
	require.Equal(t, uint64(3), state.Generation())

	// The same level again is not a change.
	pm.setTelemetryLevel("all")
	time.Sleep(20 * time.Millisecond)
	require.Len(t, client.sent(), 3)
}

func TestPluginStartedAfterAChangeGetsTheCurrentLevelBeforeConnections(t *testing.T) {
	pm := newTelemetryPushManager(t)
	pm.setTelemetryLevel("crash")
	pm.setTelemetryLevel("off")

	state := live.New(privacy.LevelAll)
	pm.attachTelemetryConfig("k8s", &lifecycleBackend{client: newInProcessLifecycle(state)})
	// attach sends before it returns, so the plugin is at the level before connections start.
	require.Equal(t, privacy.LevelOff, state.Level())
	require.Equal(t, uint64(2), state.Generation())
}

func TestAnOlderSendNeverUndoesANewerOne(t *testing.T) {
	pm := newTelemetryPushManager(t)
	state := live.New(privacy.LevelAll)
	client := newInProcessLifecycle(state)
	pm.sendTelemetryConfig("k8s", client, 2, privacy.LevelOff)
	pm.sendTelemetryConfig("k8s", client, 1, privacy.LevelAll)
	require.Equal(t, privacy.LevelOff, state.Level())
}

func TestLegacyPluginIsAskedOnceAndThenLeftAlone(t *testing.T) {
	pm := newTelemetryPushManager(t)
	pm.setTelemetryLevel("all")
	legacy := newInProcessLifecycle(nil) // no telemetry state: the SDK answers Unimplemented
	pm.attachTelemetryConfig("old", &lifecycleBackend{client: legacy})
	require.Len(t, legacy.sent(), 1)

	current := live.New(privacy.LevelAll)
	pm.attachTelemetryConfig("new", &lifecycleBackend{client: newInProcessLifecycle(current)})
	pm.setTelemetryLevel("off")
	requireLevel(t, current, privacy.LevelOff)
	require.Len(t, legacy.sent(), 1, "a plugin that answered Unimplemented is not sent changes")
}

func TestStoppedPluginIsNotSentChanges(t *testing.T) {
	pm := newTelemetryPushManager(t)
	pm.setTelemetryLevel("all")
	state := live.New(privacy.LevelAll)
	client := newInProcessLifecycle(state)
	pm.attachTelemetryConfig("k8s", &lifecycleBackend{client: client})
	pm.detachTelemetryConfig("k8s")
	pm.setTelemetryLevel("off")
	time.Sleep(20 * time.Millisecond)
	require.Len(t, client.sent(), 1)
	require.Equal(t, privacy.LevelAll, state.Level())
}

func TestPluginWithoutTheLifecycleCapabilityIsSkipped(t *testing.T) {
	pm := newTelemetryPushManager(t)
	pm.setTelemetryLevel("all")
	pm.attachTelemetryConfig("data-only", nil)
	pm.attachTelemetryConfig("in-process", &lifecycleBackend{err: errors.New("no lifecycle")})
	pm.attachTelemetryConfig("odd", &lifecycleBackend{client: struct{}{}})
	require.Empty(t, pm.telemetry.clients)
}

func TestInvalidLevelChangesNothing(t *testing.T) {
	pm := newTelemetryPushManager(t)
	pm.setTelemetryLevel("all")
	pm.setTelemetryLevel("loud")
	pm.setTelemetryLevel("")
	require.Equal(t, uint64(1), pm.telemetry.gen)
	require.Equal(t, privacy.LevelAll, pm.telemetry.level)
}

func TestEveryHostLevelHasAWireLevel(t *testing.T) {
	for _, level := range []privacy.Level{
		privacy.LevelOff, privacy.LevelLocal, privacy.LevelCrash, privacy.LevelError, privacy.LevelAll,
	} {
		wire, ok := telemetryLevelToProto(level)
		require.True(t, ok, level)
		require.NotEqual(t, lifecyclepb.TelemetryLevel_TELEMETRY_LEVEL_UNSPECIFIED, wire)
	}
	_, ok := telemetryLevelToProto("loud")
	require.False(t, ok)
}

// The host grants the schema 2 budget it enforces, so a plugin serves what the host accepts.
func TestHostGrantsTheDiagnosticsSchemaAndBudgetItEnforces(t *testing.T) {
	pm := newTelemetryPushManager(t)
	state := live.New(privacy.LevelAll)
	client := newInProcessLifecycle(state)
	pm.sendTelemetryConfig("k8s", client, 1, privacy.LevelAll)

	cfg := state.Config()
	require.EqualValues(t, telemetry.PluginDiagnosticsSchema, cfg.DiagSchemaVersion)
	require.EqualValues(t, telemetry.PluginDiagnosticsMetricBudget, cfg.DiagMetricBudget)
}

// A window grant reaches the plugin as a WINDOW grant with mutex and block sampling that ends at its deadline; the
// level survives it, and a later level change does not bring back a window that is over.
func TestWindowGrantReachesThePluginAndEndsByItself(t *testing.T) {
	pm := newTelemetryPushManager(t)
	pm.setTelemetryLevel("all")
	state := live.New(privacy.LevelAll)
	pm.attachTelemetryConfig("k8s", &lifecycleBackend{client: newInProcessLifecycle(state)})
	require.False(t, state.Config().Profiling.Active(time.Now()), "no grant before the host asks")

	deadline := time.Now().Add(30 * time.Second)
	require.NoError(t, GrantProfilingWindow(context.Background(), pm, "k8s", deadline))
	grant := state.Config().Profiling
	require.Equal(t, live.ProfilingWindow, grant.Mode)
	require.True(t, grant.MutexBlock)
	require.False(t, grant.SpanIDLabels)
	require.WithinDuration(t, deadline, grant.Deadline, time.Millisecond)
	require.True(t, grant.Active(time.Now()))
	require.False(t, grant.Active(deadline.Add(time.Millisecond)), "the grant ends at its deadline with no message")
	require.Equal(t, privacy.LevelAll, state.Level())

	// An expired window is not sent again with the next change.
	pm.telemetry.mu.Lock()
	pm.telemetry.windows["k8s"] = time.Now().Add(-time.Second)
	pm.telemetry.mu.Unlock()
	pm.setTelemetryLevel("local")
	requireLevel(t, state, privacy.LevelLocal)
	require.Equal(t, live.ProfilingOff, state.Config().Profiling.Mode)
}

func TestWindowGrantFailsForAPluginThatCannotTakeIt(t *testing.T) {
	pm := newTelemetryPushManager(t)
	require.ErrorIs(t, GrantProfilingWindow(context.Background(), pm, "k8s", time.Now().Add(time.Minute)), ErrNoTelemetryClient,
		"not running")
	pm.setTelemetryLevel("all")
	pm.attachTelemetryConfig("old", &lifecycleBackend{client: newInProcessLifecycle(nil)})
	require.ErrorIs(t, GrantProfilingWindow(context.Background(), pm, "old", time.Now().Add(time.Minute)), ErrNoTelemetryClient,
		"an SDK with no telemetry settings")
}

func TestCohortGrantFollowsTheHostToEveryPlugin(t *testing.T) {
	pm := newTelemetryPushManager(t)
	pm.setTelemetryLevel("all")
	running := live.New(privacy.LevelAll)
	pm.attachTelemetryConfig("k8s", &lifecycleBackend{client: newInProcessLifecycle(running)})

	SetTelemetryProfilingCohort(pm, true)
	require.Eventually(t, func() bool { return running.Config().Profiling.Mode == live.ProfilingCohort }, 2*time.Second, 5*time.Millisecond)
	require.False(t, running.Config().Profiling.MutexBlock, "mutex and block only in a window")

	later := live.New(privacy.LevelAll)
	pm.attachTelemetryConfig("helm", &lifecycleBackend{client: newInProcessLifecycle(later)})
	require.Equal(t, live.ProfilingCohort, later.Config().Profiling.Mode, "a plugin started later joins")

	SetTelemetryProfilingCohort(pm, false)
	require.Eventually(t, func() bool { return !running.Config().Profiling.Active(time.Now()) }, 2*time.Second, 5*time.Millisecond)
}

type silentClient struct{}

func (silentClient) SetTelemetryConfig(ctx context.Context, _ *lifecyclepb.TelemetryConfig) (*lifecyclepb.TelemetryConfigAck, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

func TestWindowGrantToASilentPluginEndsAtTheTimeout(t *testing.T) {
	synctest.Test(t, checkSilentWindowGrant)
}

func checkSilentWindowGrant(t *testing.T) {
	pm := newTelemetryPushManager(t)
	pm.setTelemetryLevel("all")
	pm.telemetry.mu.Lock()
	pm.telemetry.clients = map[string]telemetryConfigClient{"slow": silentClient{}}
	pm.telemetry.mu.Unlock()
	start := time.Now()
	err := GrantProfilingWindow(context.Background(), pm, "slow", time.Now().Add(time.Minute))
	require.Error(t, err)
	require.Less(t, time.Since(start), telemetryPushTimeout+2*time.Second)
}

func TestCohortGrantComesBackAfterAWindow(t *testing.T) {
	pm := newTelemetryPushManager(t)
	pm.setTelemetryLevel("all")
	state := live.New(privacy.LevelAll)
	pm.attachTelemetryConfig("k8s", &lifecycleBackend{client: newInProcessLifecycle(state)})
	SetTelemetryProfilingCohort(pm, true)
	require.Eventually(t, func() bool { return state.Config().Profiling.Mode == live.ProfilingCohort }, 2*time.Second, 5*time.Millisecond)

	// The deadline is far away, so the window cannot end by itself while the test checks it; the test ends it.
	deadline := time.Now().Add(time.Hour)
	require.NoError(t, GrantProfilingWindow(context.Background(), pm, "k8s", deadline))
	require.Equal(t, live.ProfilingWindow, state.Config().Profiling.Mode)
	pm.telemetry.mu.Lock()
	client := pm.telemetry.clients["k8s"]
	pm.telemetry.mu.Unlock()
	pm.endWindow("k8s", client, deadline)
	require.Eventually(t, func() bool { return state.Config().Profiling.Mode == live.ProfilingCohort }, 3*time.Second, 10*time.Millisecond,
		"the window is over and the host is still a member")
}

func TestWindowGrantIsTakenBackWhenTheLevelDropsAndNotRestored(t *testing.T) {
	pm := newTelemetryPushManager(t)
	pm.setTelemetryLevel("local")
	state := live.New(privacy.LevelLocal)
	pm.attachTelemetryConfig("k8s", &lifecycleBackend{client: newInProcessLifecycle(state)})
	require.NoError(t, GrantProfilingWindow(context.Background(), pm, "k8s", time.Now().Add(time.Minute)))
	require.Equal(t, live.ProfilingWindow, state.Config().Profiling.Mode)

	pm.setTelemetryLevel("off")
	requireLevel(t, state, privacy.LevelOff)
	require.Equal(t, live.ProfilingOff, state.Config().Profiling.Mode, "no grant goes out with level off")
	pm.setTelemetryLevel("local")
	requireLevel(t, state, privacy.LevelLocal)
	require.Equal(t, live.ProfilingOff, state.Config().Profiling.Mode, "the old window does not come back")
	require.ErrorIs(t, func() error {
		pm.setTelemetryLevel("off")
		return GrantProfilingWindow(context.Background(), pm, "k8s", time.Now().Add(time.Minute))
	}(), ErrNoTelemetryClient, "no window is granted at level off")
}
