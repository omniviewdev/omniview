package plugin

import (
	"github.com/omniviewdev/omniview/backend/pkg/plugin/lifecycle"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
)

// UITelemetry is the telemetry.ui block of a running plugin's manifest, which
// the host validated when it loaded the plugin (an invalid block was dropped
// there). It is nil for a plugin that is not running or declares none. The
// block comes straight from the plugin's record, so a reload replaces it and an
// unload or uninstall removes it with the record. The caller must not modify it.
func (pm *pluginManager) UITelemetry(id string) *config.UITelemetrySpec {
	pm.recordsMu.RLock()
	defer pm.recordsMu.RUnlock()
	record := pm.records[id]
	if record == nil || record.Phase != lifecycle.PhaseRunning || record.Metadata.Telemetry == nil {
		return nil
	}
	return record.Metadata.Telemetry.UI
}
