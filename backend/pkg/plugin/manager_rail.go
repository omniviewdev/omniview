package plugin

import (
	"github.com/omniviewdev/omniview/backend/pkg/plugin/rail"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	logging "github.com/omniviewdev/plugin-sdk/log"
)

// The rail's order is the host's, one for every window (backend/pkg/plugin/rail): the manager is what knows which plugins there are, and tells the windows when the
// order changes. A window asks for it with GetRailLayout, draws an entry for each plugin it has an interface of in that order, and says what the person did
// (MoveRailEntry, SetRailEntryHidden); it computes none of it.

// railStore is the store of the rail's order, made on its first use over the state root.
func (pm *pluginManager) railStore() *rail.Store {
	pm.railOnce.Do(func() {
		var root rail.Root
		if pm.stateRoot != nil {
			root = pm.stateRoot
		}
		pm.rail = rail.NewStore(root, func(err error) {
			if pm.logger != nil {
				telemetryutil.LogError(pm.ctx, pm.logger, logging.LevelWarn, "the rail's order could not be kept as asked: carrying on", err)
			}
		})
	})
	return pm.rail
}

// railCandidates are the plugins the rail may place: every plugin the host holds, but the product's own, which have no entry of a window's.
func (pm *pluginManager) railCandidates() []rail.Candidate {
	pm.recordsMu.RLock()
	defer pm.recordsMu.RUnlock()
	candidates := make([]rail.Candidate, 0, len(pm.records))
	for id, record := range pm.records {
		if record == nil || record.Origin == builtinPluginOrigin {
			continue
		}
		candidates = append(candidates, rail.Candidate{ID: id, InstalledAt: record.InstalledAt})
	}
	return candidates
}

// railChanged tells the windows that the order changed, which they read again.
func (pm *pluginManager) railChanged(changed bool) {
	if changed {
		pm.emitter.Emit(EventRailChanged)
	}
}

// GetRailLayout answers the rail's order. A plugin that is new to it is placed after the others, so a window that reads after a plugin was installed finds it
// there. Until the host has listed every plugin it starts with (the end of Initialize) nothing is placed: a place made for the plugins listed so far would
// depend on the order they happened to finish loading in.
func (pm *pluginManager) GetRailLayout() (rail.Layout, error) {
	store := pm.railStore()
	if !pm.railSettled.Load() {
		return store.Current()
	}
	layout, changed, err := store.Layout(pm.railCandidates())
	pm.railChanged(changed)
	return layout, err
}

// MoveRailEntry places a plugin's entry before another's, or last when `before` is empty, and answers the order. A plugin the order does not hold is refused.
func (pm *pluginManager) MoveRailEntry(id, before string) (rail.Layout, error) {
	layout, changed, err := pm.railStore().Move(id, before)
	pm.railChanged(changed)
	return layout, err
}

// SetRailEntryHidden takes a plugin's entry off the rail, or puts it back, and answers the order. The entry keeps its place either way. A plugin the order does
// not hold is refused.
func (pm *pluginManager) SetRailEntryHidden(id string, hidden bool) (rail.Layout, error) {
	layout, changed, err := pm.railStore().SetHidden(id, hidden)
	pm.railChanged(changed)
	return layout, err
}
