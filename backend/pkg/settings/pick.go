package settings

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	pkgsettings "github.com/omniviewdev/plugin-sdk/settings"
)

// PickOutcome is what came of asking the person for a path. It never holds the path.
type PickOutcome string

const (
	// PickAdded means that the path is in the setting now.
	PickAdded PickOutcome = "added"
	// PickSaved means that it is stored and that what uses the setting has not taken it, or may not have: it is in effect after a restart.
	PickSaved PickOutcome = "saved"
	// PickThere means that it was in the setting already.
	PickThere     PickOutcome = "there"
	PickCancelled PickOutcome = "cancelled"
	PickFailed    PickOutcome = "failed"
	// PickBusy means that another dialog is open.
	PickBusy PickOutcome = "busy"
	// PickUnavailable means that the window has no native dialog, as a browser.
	PickUnavailable PickOutcome = "unavailable"
)

// ErrNoDialog is the answer of a ChoosePath for a caller that is no native window.
var ErrNoDialog = errors.New("the window has no native dialog")

// PathRequest is what a dialog asks the person for, and for whom.
type PathRequest struct {
	Folder bool
	// Plugin declares the setting; empty for one of the host.
	Plugin string
	// Label names the setting in its owner's words.
	Label string
	// Extensions are those of the files to choose from; none is every file.
	Extensions []string
	// Directory is where the dialog starts, if the setting says so.
	Directory string
}

// PickFolder asks the person, in the native dialog of the calling window, for a folder to add to a setting of the plugin: a list whose declaration
// allows folders. It is what a page of the plugin asks for. The choice is the grant, so the page is told what came of it and never the path.
func (b *Binding) PickFolder(ctx context.Context, pluginID, id string) PickOutcome {
	return b.pick(ctx, Scope{Kind: pluginScopeKind, PluginID: pluginID}, id, true)
}

// BrowsePath asks the same for any list of files or folders, for the row of the setting in Settings.
func (b *Binding) BrowsePath(ctx context.Context, scope Scope, id string) PickOutcome {
	return b.pick(ctx, scope, id, false)
}

func (b *Binding) pick(ctx context.Context, scope Scope, id string, foldersOnly bool) PickOutcome {
	setting, ok := b.pathList(scope, id)
	if !ok || foldersOnly && !setting.FileSelection.AllowFolders {
		return PickFailed
	}
	if b.ChoosePath == nil {
		return PickUnavailable
	}
	if !b.picking.CompareAndSwap(false, true) {
		return PickBusy
	}
	defer b.picking.Store(false)

	wantsFolder := setting.FileSelection.AllowFolders
	chosen, err := b.ChoosePath(ctx, PathRequest{
		Folder: wantsFolder, Plugin: scope.PluginID, Label: setting.Label,
		Extensions: setting.FileSelection.Extensions, Directory: setting.FileSelection.DefaultPath,
	})
	switch {
	case errors.Is(err, ErrNoDialog):
		return PickUnavailable
	case err != nil:
		return PickFailed
	case chosen == "" || ctx.Err() != nil:
		return PickCancelled
	}
	path, ok := admitPath(chosen, wantsFolder)
	if !ok {
		return PickFailed
	}

	// The dialog may have been open for long: the plugin may be gone, and the list may be another.
	setting, ok = b.pathList(scope, id)
	if !ok || setting.FileSelection.AllowFolders != wantsFolder {
		return PickFailed
	}
	paths, ok := pathsOf(setting.Value)
	if !ok {
		return PickFailed
	}
	if holds(paths, path, os.Stat, statLimit) {
		return PickThere
	}
	result, err := b.Commit(ctx, scope, map[string]any{id: append(paths, path)})
	switch {
	case err != nil:
		return PickFailed
	case !result.Applied || result.Uncertain:
		return PickSaved
	default:
		return PickAdded
	}
}

// pathList is the setting id of the scope where it is a list of files or folders that a person may see.
func (b *Binding) pathList(scope Scope, id string) (pkgsettings.Setting, bool) {
	var none pkgsettings.Setting
	snapshot, err := b.Service.GetSnapshot(scope)
	if err != nil {
		return none, false
	}
	for _, category := range snapshot.Categories {
		key := id
		if scope.Kind == hostScopeKind {
			var own bool
			if key, own = strings.CutPrefix(id, category.ID+"."); !own {
				continue
			}
		}
		setting, found := category.Settings[key]
		if !found {
			continue
		}
		selection := setting.FileSelection
		return setting, selection != nil && selection.Enabled && selection.Multiple && !selection.Relative && !setting.Sensitive
	}
	return none, false
}

// admitPath is the path to store. A folder is a grant to what is in it, so a link is stored as the folder that the person saw behind it, and cannot be
// turned to another later. A link to a file stays one: it is followed on each read, as the person who made it means it.
func admitPath(chosen string, wantsFolder bool) (string, bool) {
	path, err := filepath.Abs(chosen)
	if err != nil {
		return "", false
	}
	if wantsFolder {
		if path, err = filepath.EvalSymlinks(path); err != nil {
			return "", false
		}
	}
	info, err := os.Stat(path)
	if err != nil || info.IsDir() != wantsFolder {
		return "", false
	}
	return path, true
}

// statLimit is how long the paths that a setting holds are asked where they lead. One on a network drive that is gone may never answer.
const statLimit = 2 * time.Second

// holds reports whether one of the paths of a setting, perhaps typed, leads to the same place as path. The names are compared before any is looked up.
func holds(paths []string, path string, stat func(string) (os.FileInfo, error), limit time.Duration) bool {
	named := make([]string, len(paths))
	for i, held := range paths {
		if named[i] = fromHome(held); filepath.Clean(named[i]) == path {
			return true
		}
	}
	chosen, err := stat(path)
	if err != nil {
		return false
	}
	same := make(chan bool, len(named))
	for _, held := range named {
		go func() {
			info, gone := stat(held)
			same <- gone == nil && os.SameFile(info, chosen)
		}()
	}
	late := time.NewTimer(limit)
	defer late.Stop()
	for range named {
		select {
		case found := <-same:
			if found {
				return true
			}
		case <-late.C:
			return false
		}
	}
	return false
}

// fromHome is the path with the home folder for a leading ~.
func fromHome(path string) string {
	if rest, home := strings.CutPrefix(path, "~"); home && (rest == "" || os.IsPathSeparator(rest[0])) {
		if dir, err := os.UserHomeDir(); err == nil {
			return filepath.Join(dir, rest)
		}
	}
	return path
}

// pathsOf is a copy of the list that a setting holds.
func pathsOf(value any) ([]string, bool) {
	switch held := value.(type) {
	case nil:
		return nil, true
	case []string:
		return slices.Clone(held), true
	case []any:
		paths := make([]string, len(held))
		for i, each := range held {
			path, ok := each.(string)
			if !ok {
				return nil, false
			}
			paths[i] = path
		}
		return paths, true
	default:
		return nil, false
	}
}
