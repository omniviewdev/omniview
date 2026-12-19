package plugin

import (
	"context"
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
	gen := pm.telemetry.gen
	targets := make(map[string]telemetryConfigClient, len(pm.telemetry.clients))
	for id, client := range pm.telemetry.clients {
		targets[id] = client
	}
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
	wire, ok := telemetryLevelToProto(level)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), telemetryPushTimeout)
	defer cancel()
	// Only the level is the host's to set for now. The rest is left at the plugin's defaults,
	// and the pseudonym key waits on the host's own (plan 03 §2.4).
	_, err := client.SetTelemetryConfig(ctx, &lifecyclepb.TelemetryConfig{
		Generation:        gen,
		Level:             wire,
		Sampling:          nil,
		LogLevel:          lifecyclepb.TelemetryLogLevel_TELEMETRY_LOG_LEVEL_UNSPECIFIED,
		Profiling:         nil,
		PseudonymKey:      nil,
		DiagMetricBudget:  telemetry.PluginDiagnosticsMetricBudget,
		DiagSchemaVersion: telemetry.PluginDiagnosticsSchema,
	})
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
