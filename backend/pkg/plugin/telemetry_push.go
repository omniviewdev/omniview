package plugin

import (
	"context"
	"errors"
	"maps"
	"sync"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	"github.com/omniviewdev/omniview/internal/telemetry"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/privacy"
	lifecyclepb "github.com/omniviewdev/plugin-sdk/proto/v1/lifecycle"
)

// telemetryPushTimeout bounds one SetTelemetryConfig call. A plugin that misses it keeps the
// level it had; the next change is sent again.
const telemetryPushTimeout = 2 * time.Second

// telemetryConfigClient is the part of the SDK lifecycle client that takes the host's
// telemetry settings.
type telemetryConfigClient interface {
	SetTelemetryConfig(context.Context, *lifecyclepb.TelemetryConfig) (*lifecyclepb.TelemetryConfigAck, error)
}

// telemetryPush keeps each running plugin's telemetry level in step with the host's, with no
// restart (plan 03 §2.4). Every change gets a new generation, so a plugin that receives two
// sends out of order keeps the newer one.
type telemetryPush struct {
	mu      sync.Mutex
	gen     uint64
	level   privacy.Level // empty until the host sets one; nothing is sent until then
	clients map[string]telemetryConfigClient
	// cohort is whether the host is in the profiling cohort: every plugin then runs its profiler.
	cohort bool
	// windows is the end of the profiling window granted to each plugin, until it passes.
	windows map[string]time.Time
}

// profiling is the profiling grant of plugin id at now: its window while one runs, else the cohort's,
// else none. Callers hold t.mu.
func (t *telemetryPush) profilingLocked(id string, now time.Time) *lifecyclepb.TelemetryProfiling {
	if deadline, ok := t.windows[id]; ok {
		// A window lives only at a level that allows profiling at all; below it the grant is not sent.
		if now.Before(deadline) && t.level.AtLeast(privacy.LevelLocal) {
			return &lifecyclepb.TelemetryProfiling{
				Mode:           lifecyclepb.TelemetryProfilingMode_TELEMETRY_PROFILING_MODE_WINDOW,
				DeadlineUnixMs: deadline.UnixMilli(),
				MutexBlock:     true,
				SpanIdLabels:   false,
			}
		}
		delete(t.windows, id)
	}
	if t.cohort {
		return &lifecyclepb.TelemetryProfiling{
			Mode: lifecyclepb.TelemetryProfilingMode_TELEMETRY_PROFILING_MODE_COHORT, DeadlineUnixMs: 0,
			MutexBlock: false, SpanIdLabels: false,
		}
	}
	return nil
}

// ErrNoTelemetryClient is returned by [GrantProfilingWindow] for a plugin that is not running or takes no telemetry settings.
var ErrNoTelemetryClient = errors.New("plugin: the plugin takes no telemetry settings")

// SetTelemetryProfilingCohort tells every running plugin, and each that starts later, whether the host is in the
// profiling cohort. A plugin of a cohort host runs its profiler and pushes the profiles to the host, which keeps them
// (plan 06 section 2.5). It does not wait for the plugins.
func SetTelemetryProfilingCohort(manager Manager, cohort bool) {
	pm, ok := manager.(*pluginManager)
	if !ok {
		return
	}
	pm.setTelemetryProfilingCohort(cohort)
}

func (pm *pluginManager) setTelemetryProfilingCohort(cohort bool) {
	pm.telemetry.mu.Lock()
	if cohort == pm.telemetry.cohort {
		pm.telemetry.mu.Unlock()
		return
	}
	pm.telemetry.cohort = cohort
	pm.telemetry.gen++
	gen, level := pm.telemetry.gen, pm.telemetry.level
	targets := maps.Clone(pm.telemetry.clients)
	pm.telemetry.mu.Unlock()
	if level == "" {
		return // attach sends the grant with the first level
	}
	for id, client := range targets {
		go pm.sendTelemetryConfig(id, client, gen, level)
	}
}

// GrantProfilingWindow lets plugin pluginID run its profiler, with mutex and block sampling, until deadline, and
// returns when the plugin has answered. The grant ends by itself at the deadline (plan 03 section 2.10), so there is
// no stop to send. It fails with [ErrNoTelemetryClient] for a plugin that is not running or has an SDK without
// telemetry settings, and when the host has set no level yet.
func GrantProfilingWindow(ctx context.Context, manager Manager, pluginID string, deadline time.Time) error {
	pm, ok := manager.(*pluginManager)
	if !ok {
		return ErrNoTelemetryClient
	}
	return pm.grantProfilingWindow(ctx, pluginID, deadline)
}

func (pm *pluginManager) grantProfilingWindow(ctx context.Context, id string, deadline time.Time) error {
	pm.telemetry.mu.Lock()
	client, ok := pm.telemetry.clients[id]
	level := pm.telemetry.level
	if !ok || level == "" || !level.AtLeast(privacy.LevelLocal) {
		pm.telemetry.mu.Unlock()
		return ErrNoTelemetryClient
	}
	if pm.telemetry.windows == nil {
		pm.telemetry.windows = make(map[string]time.Time)
	}
	pm.telemetry.windows[id] = deadline
	pm.telemetry.gen++
	gen := pm.telemetry.gen
	pm.telemetry.mu.Unlock()
	// A plugin that does not answer must not hold the window back.
	ctx, cancel := context.WithTimeout(ctx, telemetryPushTimeout)
	defer cancel()
	err := pm.pushTelemetryConfig(ctx, id, client, gen, level)
	if status.Code(err) == codes.Unimplemented {
		pm.forgetTelemetryClient(id, client)
		return ErrNoTelemetryClient
	}
	if err == nil {
		// In SDK v0.53.0 a window's deadline stops the profiler; it does not bring the earlier grant back. A cohort
		// plugin is sent its cohort grant again when the window is over.
		time.AfterFunc(time.Until(deadline)+windowEndSlack, func() { pm.endWindow(id, client, deadline) })
	}
	return err
}

// windowEndSlack is how long after a window's deadline the plugin is sent what follows it.
const windowEndSlack = 50 * time.Millisecond

// endWindow sends a plugin its grant after its window, unless a newer window replaced it or the plugin is gone.
func (pm *pluginManager) endWindow(id string, client telemetryConfigClient, deadline time.Time) {
	pm.telemetry.mu.Lock()
	if current, ok := pm.telemetry.windows[id]; ok && current.After(deadline) {
		pm.telemetry.mu.Unlock()
		return // a later window will do the same
	}
	delete(pm.telemetry.windows, id)
	if pm.telemetry.clients[id] != client || !pm.telemetry.cohort || pm.telemetry.level == "" {
		pm.telemetry.mu.Unlock()
		return // a non-member's window ends by itself
	}
	pm.telemetry.gen++
	gen, level := pm.telemetry.gen, pm.telemetry.level
	pm.telemetry.mu.Unlock()
	pm.sendTelemetryConfig(id, client, gen, level)
}

// SetTelemetryLevel sends level to every running plugin that takes telemetry settings, and to
// each plugin that starts later. It does not wait for the plugins; it is safe to call from the
// telemetry service's level listener. An invalid level is ignored.
func SetTelemetryLevel(manager Manager, level string) {
	pm, ok := manager.(*pluginManager)
	if !ok {
		return
	}
	pm.setTelemetryLevel(level)
}

func (pm *pluginManager) setTelemetryLevel(raw string) {
	level, err := privacy.ParseLevel(raw)
	if err != nil || !level.Valid() {
		return
	}
	pm.telemetry.mu.Lock()
	if level == pm.telemetry.level {
		pm.telemetry.mu.Unlock()
		return
	}
	pm.telemetry.gen++
	pm.telemetry.level = level
	if !level.AtLeast(privacy.LevelLocal) {
		clear(pm.telemetry.windows) // a window does not come back when the level rises again
	}
	gen := pm.telemetry.gen
	targets := maps.Clone(pm.telemetry.clients)
	pm.telemetry.mu.Unlock()
	for id, client := range targets {
		go pm.sendTelemetryConfig(id, client, gen, level)
	}
}

// attachTelemetryConfig registers a started plugin for level changes and sends it the current
// level. It runs right after the handshake, before connections start. A plugin that cannot
// take the settings keeps the level it was launched with; this never fails the load.
func (pm *pluginManager) attachTelemetryConfig(id string, backend plugintypes.PluginBackend) {
	if backend == nil {
		return
	}
	raw, err := backend.Dispense("lifecycle")
	if err != nil {
		return
	}
	client, ok := raw.(telemetryConfigClient)
	if !ok {
		return
	}
	pm.telemetry.mu.Lock()
	if pm.telemetry.clients == nil {
		pm.telemetry.clients = make(map[string]telemetryConfigClient)
	}
	// Registered before the send, so a change made from here on reaches this plugin too.
	pm.telemetry.clients[id] = client
	gen, level := pm.telemetry.gen, pm.telemetry.level
	pm.telemetry.mu.Unlock()
	if level == "" {
		return
	}
	pm.sendTelemetryConfig(id, client, gen, level)
}

// detachTelemetryConfig stops sending level changes to a plugin that stopped.
func (pm *pluginManager) detachTelemetryConfig(id string) {
	pm.telemetry.mu.Lock()
	delete(pm.telemetry.clients, id)
	pm.telemetry.mu.Unlock()
}

// forgetTelemetryClient stops sending to one client, unless the plugin has since been started
// again with another.
func (pm *pluginManager) forgetTelemetryClient(id string, client telemetryConfigClient) {
	pm.telemetry.mu.Lock()
	if current, ok := pm.telemetry.clients[id]; ok && current == client {
		delete(pm.telemetry.clients, id)
	}
	pm.telemetry.mu.Unlock()
}

func (pm *pluginManager) sendTelemetryConfig(id string, client telemetryConfigClient, gen uint64, level privacy.Level) {
	ctx, cancel := context.WithTimeout(context.Background(), telemetryPushTimeout)
	defer cancel()
	err := pm.pushTelemetryConfig(ctx, id, client, gen, level)
	if err == nil {
		return
	}
	if status.Code(err) == codes.Unimplemented {
		// An older plugin: it keeps the level it was launched with until it restarts.
		pm.forgetTelemetryClient(id, client)
		return
	}
	if pm.logger != nil {
		pm.logger.Warnw(pm.lifecycleCtx(id), "plugin did not take the telemetry level", "pluginID", id,
			"level", string(level), "generation", gen, "errorClass", telemetryutil.ErrorClass(err))
	}
}

// pushTelemetryConfig sends one plugin its settings: the level and its profiling grant now.
func (pm *pluginManager) pushTelemetryConfig(
	ctx context.Context, id string, client telemetryConfigClient, gen uint64, level privacy.Level,
) error {
	wire, ok := telemetryLevelToProto(level)
	if !ok {
		return nil
	}
	pm.telemetry.mu.Lock()
	profiling := pm.telemetry.profilingLocked(id, time.Now())
	pm.telemetry.mu.Unlock()
	// The pseudonym key waits on the host's own (plan 03 section 2.4). The log level and the sampling stay at the
	// plugin's defaults.
	_, err := client.SetTelemetryConfig(ctx, &lifecyclepb.TelemetryConfig{
		Generation:        gen,
		Level:             wire,
		Sampling:          nil,
		LogLevel:          lifecyclepb.TelemetryLogLevel_TELEMETRY_LOG_LEVEL_UNSPECIFIED,
		Profiling:         profiling,
		PseudonymKey:      nil,
		DiagMetricBudget:  telemetry.PluginDiagnosticsMetricBudget,
		DiagSchemaVersion: telemetry.PluginDiagnosticsSchema,
	})
	return err
}

func telemetryLevelToProto(level privacy.Level) (lifecyclepb.TelemetryLevel, bool) {
	switch level {
	case privacy.LevelOff:
		return lifecyclepb.TelemetryLevel_TELEMETRY_LEVEL_OFF, true
	case privacy.LevelLocal:
		return lifecyclepb.TelemetryLevel_TELEMETRY_LEVEL_LOCAL, true
	case privacy.LevelCrash:
		return lifecyclepb.TelemetryLevel_TELEMETRY_LEVEL_CRASH, true
	case privacy.LevelError:
		return lifecyclepb.TelemetryLevel_TELEMETRY_LEVEL_ERROR, true
	case privacy.LevelAll:
		return lifecyclepb.TelemetryLevel_TELEMETRY_LEVEL_ALL, true
	default:
		return lifecyclepb.TelemetryLevel_TELEMETRY_LEVEL_UNSPECIFIED, false
	}
}

// WindowGranter gives plugins their profiling windows for the host's triggered windows
// (internal/telemetry/profwindow).
type WindowGranter struct{ Mgr Manager }

// GrantWindow implements profwindow.PluginGranter.
func (g WindowGranter) GrantWindow(ctx context.Context, pluginID string, deadline time.Time) error {
	return GrantProfilingWindow(ctx, g.Mgr, pluginID, deadline)
}
