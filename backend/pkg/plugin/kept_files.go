package plugin

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/internal/themepack"
)

// What a recovery sets aside is a person's, so it stays until they say: the Plugins page names the folders and offers to delete them, and uninstalling the plugin deletes them with it.

// keptDirMode is that of a folder that holds what is kept.
const keptDirMode = 0o700

// keptFolders are the folders set aside, by the plugin they are of.
func (pr *pluginRecords) keptFolders() (map[string][]string, error) {
	entries, err := pr.pluginsRoot.ReadDir(".")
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
func (pr *pluginRecords) ListKeptPluginFiles() ([]plugintypes.KeptPluginFiles, error) {
	folders, err := pr.keptFolders()
	if err != nil {
		return nil, apperror.Internal(err, "The plugins folder could not be read")
	}
	kept := make([]plugintypes.KeptPluginFiles, 0, len(folders))
	for id, names := range folders {
		files := plugintypes.KeptPluginFiles{PluginID: id, Name: "", Folders: names, Stays: nil}
		// An uninstall that is under way leaves what it set aside. Without a marker that reads, none is: an uninstall is refused on one that does not.
		stays := ""
		if recovery, readErr := pr.unfinished.readUninstallRecovery(id); readErr == nil && recovery != nil {
			stays = keptOfUninstall(id, recovery.Stage)
		}
		for i, folder := range names {
			if files.Name == "" {
				files.Name = pr.keptName(folder)
			}
			names[i] = pr.pluginsRoot.ResolvePath(folder)
			if folder == stays {
				files.Stays = []string{names[i]}
			}
		}
		kept = append(kept, files)
	}
	slices.SortFunc(kept, func(a, b plugintypes.KeptPluginFiles) int { return strings.Compare(a.PluginID, b.PluginID) })
	return kept, nil
}

// keptName is the plugin's name as a package that was set aside says it, or "" where the folder holds none that reads.
func (pr *pluginRecords) keptName(folder string) string {
	for _, place := range []string{"installed", stagedPluginDirectory, filepath.Join("transaction", "previous"), filepath.Join("transaction", "candidate")} {
		manifest, err := pr.pluginsRoot.ReadFile(filepath.Join(folder, place, pluginMetaFile))
		if err != nil {
			continue // What was set aside may hold no package: only the data a plugin wrote.
		}
		// The name of one that needs a newer Omniview is still its name, so this is no install's decode.
		if decoded, decodeErr := themepack.DecodeManifest(manifest); decodeErr == nil {
			return decoded.Meta.Name
		}
	}
	return ""
}

// DeleteKeptPluginFiles deletes what was set aside of the plugin.
func (pr *pluginRecords) DeleteKeptPluginFiles(id string) error {
	installMu := pr.pluginLocks.installOpsLock(id)
	installMu.Lock()
	defer installMu.Unlock()
	if err := pr.deleteKeptFolders(id, ""); err != nil {
		return apperror.Internal(err, "The kept files could not be deleted").WithInstance(id)
	}
	return nil
}

// deleteKeptFolders deletes what was set aside of the plugin, but for the folder spared.
func (pr *pluginRecords) deleteKeptFolders(id, spared string) error {
	folders, err := pr.keptFolders()
	if err != nil {
		return err
	}
	var errs []error
	for _, name := range folders[id] {
		if name != spared {
			errs = append(errs, pr.pluginsRoot.RemoveAll(name))
		}
	}
	return errors.Join(errs...)
}

// keptOfUninstall is the folder that takes what the uninstall which goes on in stage sets aside. That uninstall leaves it.
func keptOfUninstall(id, stage string) string {
	return keptPrefix + id + "-" + strings.TrimPrefix(stage, uninstallStagePrefix+id+"-")
}

// completeUninstall is what an uninstall does once the installation is disposed of: what is kept outside it is erased, and so is what a recovery had set aside of it. What this uninstall set aside of another copy's stays.
func (pm *pluginManager) completeUninstall(ctx context.Context, id, stage string) error {
	if err := pm.finishUninstall(ctx, id); err != nil {
		return err
	}
	return pm.deleteKeptFolders(id, keptOfUninstall(id, stage))
}
