package plugin

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
)

// What a recovery sets aside is a person's, so it stays until they say: the Plugins page names the folders and offers to delete them, and uninstalling the plugin deletes them with it.

// keptFolders are the folders set aside, by the plugin they are of.
func (pm *pluginManager) keptFolders() (map[string][]string, error) {
	entries, err := pm.pluginsRoot.ReadDir(".")
	if err != nil {
		return nil, err
	}
	folders := make(map[string][]string)
	for _, entry := range entries {
		name, kept := strings.CutPrefix(entry.Name(), keptPrefix)
		id, found := idOfTemporary(name)
		if kept && found && entry.IsDir() {
			folders[id] = append(folders[id], entry.Name())
		}
	}
	return folders, nil
}

// ListKeptPluginFiles is what recoveries set aside and that is still there.
func (pm *pluginManager) ListKeptPluginFiles() ([]plugintypes.KeptPluginFiles, error) {
	folders, err := pm.keptFolders()
	if err != nil {
		return nil, apperror.Internal(err, "The plugins folder could not be read")
	}
	kept := make([]plugintypes.KeptPluginFiles, 0, len(folders))
	for id, names := range folders {
		for i, name := range names {
			names[i] = pm.pluginsRoot.ResolvePath(name)
		}
		kept = append(kept, plugintypes.KeptPluginFiles{PluginID: id, Folders: names})
	}
	slices.SortFunc(kept, func(a, b plugintypes.KeptPluginFiles) int { return strings.Compare(a.PluginID, b.PluginID) })
	return kept, nil
}

// DeleteKeptPluginFiles deletes what was set aside of the plugin.
func (pm *pluginManager) DeleteKeptPluginFiles(id string) error {
	installMu := pm.installOpsLock(id)
	installMu.Lock()
	defer installMu.Unlock()
	if err := pm.deleteKeptFolders(id); err != nil {
		return apperror.Internal(err, "The kept files could not be deleted").WithInstance(id)
	}
	return nil
}

func (pm *pluginManager) deleteKeptFolders(id string) error {
	folders, err := pm.keptFolders()
	if err != nil {
		return err
	}
	var errs []error
	for _, name := range folders[id] {
		errs = append(errs, pm.pluginsRoot.RemoveAll(name))
	}
	return errors.Join(errs...)
}

// completeUninstall is what an uninstall does once the installation is disposed of: what is kept outside it is erased, and so is what a recovery had set aside of it.
func (pm *pluginManager) completeUninstall(ctx context.Context, id string) error {
	if err := pm.finishUninstall(ctx, id); err != nil {
		return err
	}
	return pm.deleteKeptFolders(id)
}
