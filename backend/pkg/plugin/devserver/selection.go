package devserver

import "github.com/omniviewdev/omniview/internal/devcontract"

// ValidateManagedSource reports whether workspace selection is authoritative and
// rejects an unselected or rebound development source. ConfigureWorkspace is the
// sole source of this policy; persisted plugin state cannot extend the manifest.
func (manager *DevServerManager) ValidateManagedSource(id, source string) (bool, error) {
	manager.mu.RLock()
	workspace := manager.workspace
	manager.mu.RUnlock()
	if workspace == nil {
		return false, nil
	}
	for _, plugin := range workspace.Manifest.Plugins {
		if plugin.ID != id {
			continue
		}
		expected, err := workspace.RepositoryPath(plugin.RepositoryID)
		if err != nil {
			return true, err
		}
		expected, err = devcontract.CanonicalPath(expected)
		if err != nil {
			return true, err
		}
		if source == "" {
			return true, &devcontract.PluginSelectionError{ID: id, Reason: devcontract.PluginSourceMissing}
		}
		actual, err := devcontract.CanonicalPath(source)
		if err != nil {
			return true, err
		}
		if actual != expected {
			return true, &devcontract.PluginSelectionError{ID: id, Reason: devcontract.PluginSourceMismatch}
		}
		return true, nil
	}
	return true, &devcontract.PluginSelectionError{ID: id, Reason: devcontract.PluginNotSelected}
}
