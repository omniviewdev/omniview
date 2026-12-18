package plugin

import (
	"context"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	"github.com/omniviewdev/omniview/internal/telemetry/crashcapture"
)

// crashDirEnv names the directory in which a plugin built with the crash kit keeps its crash sessions. A plugin of an older SDK ignores it.
const crashDirEnv = "OMNIVIEW_CRASH_DIR"

// pluginCrashEnv is the environment entry that gives the plugin its crash directory, <state>/telemetry/crashes/plugins/<id>,
// or nil when the directory cannot be made (the plugin then starts without crash capture).
func (pm *pluginManager) pluginCrashEnv(id string) []string {
	if pm.stateRoot == nil {
		return nil
	}
	dir, err := crashcapture.PluginDir(pm.stateRoot.ResolvePath(""), id)
	if err != nil {
		pm.logger.Debugw(context.Background(), "plugin crash directory unavailable", "pluginID", id, "errorClass", telemetryutil.ErrorClass(err))
		return nil
	}
	return []string{crashDirEnv + "=" + dir}
}

// newStderrRing starts the stderr ring of a new process of the plugin; the ring of the process before it is dropped.
func (pm *pluginManager) newStderrRing(id string) *stderrRing {
	ring := newStderrRing()
	pm.stderrRings.Store(id, ring)
	return ring
}

// collectPluginCrash reads the crash reports of the plugin's ended process and claims the ones not recorded yet (crashcapture.ClaimPlugin),
// with the tail of its stderr to complete a fatal message. The last claimed report is the one of this crash: its attributes are
// returned for the crash span (nil when there is none). Any earlier unrecorded report (a crash from a time the host was not running) gets a span of its own.
func (pm *pluginManager) collectPluginCrash(pluginID string) *crashcapture.Outcome {
	if pm.stateRoot == nil {
		return nil
	}
	var tail string
	if ring, found := pm.stderrRings.Load(pluginID); found {
		if r, isRing := ring.(*stderrRing); isRing {
			tail = r.Tail()
		}
	}
	outcomes, err := crashcapture.ClaimPlugin(pm.stateRoot.ResolvePath(""), pluginID, tail)
	if err != nil {
		pm.logger.Debugw(context.Background(), "plugin crash collection failed", "pluginID", pluginID, "errorClass", telemetryutil.ErrorClass(err))
	}
	if len(outcomes) == 0 {
		return nil
	}
	for _, o := range outcomes[:len(outcomes)-1] {
		_, span := tracer.Start(context.Background(), "plugin.Crash", trace.WithAttributes(
			append(o.Attributes(), attribute.String("plugin_id", pluginID))...))
		span.SetStatus(codes.Error, "")
		span.End()
	}
	return &outcomes[len(outcomes)-1]
}

// discardPluginCrashSessions drops the crash sessions the host's own stop of a plugin left without crash text: a plugin it
// killed (its graceful stop timed out) is not a crashed plugin, and no crash is recorded for it.
func (pm *pluginManager) discardPluginCrashSessions(pluginID string) {
	if pm.stateRoot == nil {
		return
	}
	if err := crashcapture.DiscardPlugin(pm.stateRoot.ResolvePath(""), pluginID); err != nil {
		pm.logger.Debugw(context.Background(), "plugin crash cleanup failed", "pluginID", pluginID, "errorClass", telemetryutil.ErrorClass(err))
	}
}
