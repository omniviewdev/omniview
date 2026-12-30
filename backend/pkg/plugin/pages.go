package plugin

import "github.com/omniviewdev/plugin-sdk/pkg/config"

// runsInWindows says whether windows load code of a plugin with this manifest: it declares a UI, or declares no capability at all, as the window's own inventory reads it. It is the one reading of "has UI" for
// what a window may run.
func runsInWindows(meta config.PluginMeta) bool {
	return len(meta.Capabilities) == 0 || meta.HasUICapabilities()
}

// ShowsPages says whether a plugin is loaded, enabled and may show pages in a window: its manifest declares a UI, or declares no capability at all, as the window's own inventory reads it.
func ShowsPages(manager Manager, id string) bool {
	pm, ok := manager.(*pluginManager)
	if !ok {
		return false
	}
	pm.recordsMu.RLock()
	defer pm.recordsMu.RUnlock()
	record, ok := pm.records[id]
	return ok && record.Enabled && runsInWindows(record.Metadata)
}
