package plugin

// ShowsPages says whether a plugin is loaded, enabled and may show pages in a window: its manifest declares a UI, or declares no capability at all, as the window's own inventory reads it.
func ShowsPages(manager Manager, id string) bool {
	pm, ok := manager.(*pluginManager)
	if !ok {
		return false
	}
	pm.recordsMu.RLock()
	defer pm.recordsMu.RUnlock()
	record, ok := pm.records[id]
	return ok && record.Enabled && (len(record.Metadata.Capabilities) == 0 || record.Metadata.HasUICapabilities())
}
