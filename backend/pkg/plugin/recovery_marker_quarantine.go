package plugin

import (
	"fmt"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/lifecycle"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
)

// setAsidePrefix goes before the name of a marker that was moved aside. v0.36.0 loads no plugin while a name in the
// state folder begins as an archive recovery marker and does not end in ".json".
const setAsidePrefix = ".set-aside"

// setAsideMarker moves a recovery marker, unchanged, out of the names that are read as markers.
func (pm *pluginManager) setAsideMarker(name string) (string, error) {
	return pm.stateRoot.QuarantineAs(name, setAsidePrefix+name)
}

// quarantineBadRecoveryMarker moves a recovery marker that cannot be read or
// validated next to its original name, so one bad marker does not stop every
// plugin from loading. The marker is kept in place, with its mode, because it
// is evidence. id names the plugin it claimed to belong to; that plugin stays
// held back this run and shows the notice as its load error. An error means the
// marker could not be moved and the caller must keep failing startup.
func (pm *pluginManager) quarantineBadRecoveryMarker(markerName, id string, cause error) error {
	quarantine, err := pm.setAsideMarker(markerName)
	if err != nil {
		return fmt.Errorf("quarantine recovery marker %s: %w", markerName, err)
	}
	pm.logger.Errorw(pm.ctx, "plugin recovery marker unreadable; moved aside, plugin held back this session",
		"marker", markerName, "quarantine", quarantine, "pluginId", id,
		"errorClass", telemetryutil.ErrorClass(cause), "errorType", fmt.Sprintf("%T", cause))

	if id == "" {
		return nil
	}
	states, readErr := pm.readPluginStateJSON()
	if readErr != nil {
		return nil
	}
	for _, state := range states {
		if state.ID != id {
			continue
		}
		pm.recordsMu.Lock()
		defer pm.recordsMu.Unlock()
		if pm.records[id] != nil {
			return nil
		}
		record := plugintypes.NewPluginRecord(id, state.Metadata, lifecycle.PhaseFailed)
		record.Enabled, record.DevMode, record.DevPath = state.Enabled, state.DevMode, state.DevPath
		record.ErrorCount, record.InstalledAt = state.ErrorCount, state.InstalledAt
		record.ReleaseChannel = state.ReleaseChannel
		record.ArchiveProvenance = state.ArchiveProvenance
		record.LastError = fmt.Sprintf("recovery marker %s could not be read and was moved aside to %s; the plugin is not loaded this session",
			pm.stateRoot.ResolvePath(markerName), pm.stateRoot.ResolvePath(quarantine))
		pm.records[id] = record
		return nil
	}
	return nil
}
