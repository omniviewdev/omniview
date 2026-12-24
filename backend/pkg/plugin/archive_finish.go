package plugin

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/lifecycle"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	"github.com/omniviewdev/omniview/internal/appstate"
	"github.com/omniviewdev/omniview/internal/devcontract"
	sdkstate "github.com/omniviewdev/plugin-sdk/pkg/state"
)

// An install or update that a quit, a crash or a loss of power cut off is ended by the next start, from the recovery marker alone. The commit is the line: an installation that did not commit is undone, one that did is
// finished. Nothing of a person's is removed: what a plugin wrote into its data and store goes back with the installation the plugin returns to, or is set aside where it returns to none.
//
// The marker says which directory is which by its identity, so a start moves only what it can prove is the transaction's. A state that cannot be judged so (a directory that is another one, a previous installation
// that is nowhere, an inventory that cannot be read, a move that fails) is left as it is, and reconcileArchiveRecoveries holds the plugin back on it.

// archiveStagePrefix begins the directory of the plugins root that an install or update stages in.
const archiveStagePrefix = ".archive-"

// keptPrefix begins the directory of the plugins root that holds what a recovery set aside.
const keptPrefix = ".kept-"

// uninstallStagePrefix begins the directory of the plugins root that an uninstall stages in.
const uninstallStagePrefix = ".uninstall-"

// finishArchiveRecoveries ends what it can of the installations that were cut off, and answers whether it set about any: the files and the state file may have changed then, whether or not it got to the end.
// left is, by plugin, the running process that one stopped at, which awaitLeftovers waits for. It is what this look saw: the process may have ended by the next one. skip names the plugins that another recovery holds.
func (pm *pluginManager) finishArchiveRecoveries(skip map[string]bool) (bool, map[string]devcontract.ProcessIdentity) {
	entries, err := pm.stateRoot.ReadDir(".")
	if err != nil {
		return false, nil // reconcileArchiveRecoveries reads the same directory and fails the start on this.
	}
	tried, left := false, make(map[string]devcontract.ProcessIdentity)
	for _, entry := range entries {
		name, found := strings.CutPrefix(entry.Name(), archiveRecoveryPrefix)
		if !found {
			continue
		}
		// A marker that was never put in its place: what it was to say had not begun.
		if strings.HasSuffix(name, ".json"+unpublished) {
			if removeErr := pm.stateRoot.Remove(entry.Name()); removeErr != nil {
				pm.installLogger().Warnw(pm.installBaseContext(), "unpublished archive recovery marker was not removed", "errorClass", telemetryutil.ErrorClass(removeErr))
			}
			continue
		}
		id, marker := strings.CutSuffix(name, ".json")
		if _, builtin := pm.builtin(id); !marker || builtin || skip[id] {
			continue
		}
		recovery, readErr := pm.readArchiveRecovery(id)
		if readErr != nil || recovery == nil {
			continue // reconcileArchiveRecoveries moves a marker that cannot be read aside.
		}
		tried = true
		if finishErr := pm.finishArchiveRecovery(recovery); finishErr != nil {
			pm.installLogger().Warnw(pm.installBaseContext(), "interrupted installation was not recovered", "pluginID", id,
				"committed", recovery.committed, "errorClass", telemetryutil.ErrorClass(finishErr))
			if process, running := runningProcess(finishErr); running {
				left[id] = process
			}
			continue
		}
		pm.installLogger().Infow(pm.installBaseContext(), "interrupted installation recovered", "pluginID", id, "committed", recovery.committed)
	}
	return tried, left
}

// finishArchiveRecovery ends one installation that was cut off. Every step leaves a state that it, run again, ends the same way.
func (pm *pluginManager) finishArchiveRecovery(recovery *archiveRecovery) error {
	// Nothing moves and nothing is erased while a process of the plugin may still use it.
	if err := pm.processMayRun(recovery.ID); err != nil {
		return err
	}
	// A person's choice to remove is finished as they made it, in the home they made it in, whatever the marker proves of the directories: they are moved by name, and kept.
	switch {
	case !recovery.removing:
		if err := pm.validateArchiveRecovery(recovery); err != nil {
			return err
		}
	case recovery.foreign:
		return errForeignRecovery
	}
	if recovery.removing {
		ctx, cancel := context.WithTimeout(pm.installBaseContext(), pm.startupUninstallBudget())
		defer cancel()
		return pm.finishRemoval(ctx, recovery)
	}
	canonical, err := pm.identityOf(recovery.ID)
	if err != nil {
		return err
	}
	if recovery.committed {
		if !canonical.Same(recovery.CandidateIdentity) {
			return errors.New("the committed installation is not in its place")
		}
		return pm.disposeArchiveStage(recovery)
	}
	states, err := pm.readPluginStateJSON()
	if err != nil {
		return err
	}
	if recovery.firstInstall() {
		if listed, found := stateOf(states, recovery.ID); found {
			return pm.finishListedInstall(recovery, listed)
		}
		// A plugin that does not end up installed owns no credential record: erased or owed before a file moves, as in a rollback.
		if err = pm.eraseInterruptedInstall(recovery); err != nil {
			return err
		}
	}
	if err = pm.putBackArchive(recovery, canonical); err != nil {
		return err
	}
	var previous *plugintypes.PluginStateRecord
	if recovery.Previous != nil {
		previous = &recovery.Previous.PluginStateRecord
	}
	if err = pm.restoreRecoveredState(recovery.ID, previous); err != nil {
		return err
	}
	return pm.discardArchiveCandidate(recovery)
}

// finishListedInstall is a first installation that the inventory lists. That may have been its commit, so nothing of it is erased: listed as installed there
// is nothing to go back to and it is finished, and listed as failed it is a person's to judge.
func (pm *pluginManager) finishListedInstall(recovery *archiveRecovery, listed plugintypes.PluginStateRecord) error {
	if listed.Phase == lifecycle.PhaseFailed {
		return errors.New("the installation is listed as failed")
	}
	if err := pm.markArchiveCommitted(recovery); err != nil {
		return err
	}
	return pm.disposeArchiveStage(recovery)
}

// stateOf is the inventory's entry of the plugin.
func stateOf(states []plugintypes.PluginStateRecord, id string) (plugintypes.PluginStateRecord, bool) {
	i := slices.IndexFunc(states, func(state plugintypes.PluginStateRecord) bool { return state.ID == id })
	if i < 0 {
		var none plugintypes.PluginStateRecord
		return none, false
	}
	return states[i], true
}

// keepSavedState keeps what the inventory said of a plugin that is held back as it was, whatever the host lists it as while it holds it.
func (pm *pluginManager) keepSavedState(id string, states []plugintypes.PluginStateRecord) {
	var saved *plugintypes.PluginStateRecord
	if state, found := stateOf(states, id); found {
		saved = &state
	}
	pm.recordsMu.Lock()
	defer pm.recordsMu.Unlock()
	if _, builtin := pm.builtin(id); builtin || pm.records[id] == nil {
		return
	}
	if pm.pendingArchiveState == nil {
		pm.pendingArchiveState = make(map[string]*plugintypes.PluginStateRecord)
	}
	pm.pendingArchiveState[id] = saved
}

// removeUnnamedStages removes the staging of an installation that was cut off before it had a marker: a package that was never installed. A staging that
// holds an installation that was replaced, or anything a plugin wrote, is left, and so is every staging of a plugin that has a marker. It also removes what a
// cut left empty: a folder of kept files that nothing was moved into, and the staging of an uninstall that no marker was put in place for.
func (pm *pluginManager) removeUnnamedStages() {
	entries, err := pm.pluginsRoot.ReadDir(".")
	if err != nil {
		return // The start reads the same directory and fails on this.
	}
	for _, entry := range entries {
		if entry.IsDir() && (strings.HasPrefix(entry.Name(), keptPrefix) || pm.unmarkedUninstallStaging(entry.Name())) {
			_ = pm.pluginsRoot.Remove(entry.Name()) // Only an empty folder goes: one that holds something is refused, and stays.
			continue
		}
		name, staged := strings.CutPrefix(entry.Name(), archiveStagePrefix)
		id, found := idOfTemporary(name)
		if !staged || !found || !entry.IsDir() {
			continue
		}
		if _, err = pm.stateRoot.Stat(archiveRecoveryName(id)); !os.IsNotExist(err) {
			continue
		}
		if !pm.onlyAPackage(entry.Name()) {
			continue
		}
		if err = pm.pluginsRoot.RemoveAll(entry.Name()); err != nil {
			pm.installLogger().Warnw(pm.installBaseContext(), "the staging of an installation that was never made was not removed", "pluginID", id,
				"errorClass", telemetryutil.ErrorClass(err))
		}
	}
}

// unmarkedUninstallStaging says that the folder is the staging of an uninstall of a plugin that has no uninstall marker.
func (pm *pluginManager) unmarkedUninstallStaging(name string) bool {
	rest, staged := strings.CutPrefix(name, uninstallStagePrefix)
	id, found := idOfTemporary(rest)
	if !staged || !found {
		return false
	}
	_, err := pm.stateRoot.Stat(uninstallRecoveryName(id))
	return os.IsNotExist(err)
}

// onlyAPackage says that a staging holds nothing but a candidate that no plugin has written to.
func (pm *pluginManager) onlyAPackage(stage string) bool {
	entries, err := pm.pluginsRoot.ReadDir(stage)
	if err != nil || slices.ContainsFunc(entries, func(entry os.DirEntry) bool { return entry.Name() != "candidate" }) {
		return false
	}
	for _, name := range pluginStateDirectories() {
		if _, err = pm.pluginsRoot.Stat(filepath.Join(stage, "candidate", name)); !os.IsNotExist(err) {
			return false
		}
	}
	return true
}

// stagedFor says that the directory is one that was made for the staging of this plugin, and not for a plugin whose id begins with this one's.
func stagedFor(name, prefix, id string) bool {
	rest, found := strings.CutPrefix(name, prefix)
	owner, made := idOfTemporary(rest)
	return found && made && owner == id && !strings.HasSuffix(name, "-")
}

// idOfTemporary is the plugin's id in the name of a directory that MkdirTemp made for it, without the prefix: what follows the id has no '-'.
func idOfTemporary(name string) (string, bool) {
	end := strings.LastIndexByte(name, '-')
	if end <= 0 || sdkstate.ValidateComponent(name[:end]) != nil {
		return "", false
	}
	return name[:end], true
}

// identityOf is the identity of a directory of the plugins root, or none where nothing is there, or something that is no directory: a link or a file is nothing an installation made.
func (pm *pluginManager) identityOf(name string) (appstate.FilesystemIdentity, error) {
	var none appstate.FilesystemIdentity
	info, err := pm.pluginsRoot.Lstat(name)
	if os.IsNotExist(err) || (err == nil && !info.IsDir()) {
		return none, nil
	}
	if err != nil {
		return none, err
	}
	return pm.pluginsRoot.DirectoryIdentity(name)
}

// putBackArchive moves an installation that did not commit out of the plugin's place, and the one it replaced back into it with the plugin's data and store.
func (pm *pluginManager) putBackArchive(recovery *archiveRecovery, canonical appstate.FilesystemIdentity) error {
	previous := filepath.Join(recovery.Stage, "previous")
	staged, err := pm.identityOf(previous)
	if err != nil {
		return err
	}
	var none appstate.FilesystemIdentity
	if recovery.PreviousIdentity != none && !canonical.Same(recovery.PreviousIdentity) && !staged.Same(recovery.PreviousIdentity) {
		return errors.New("the installation that was replaced is nowhere")
	}
	if !canonical.Same(recovery.CandidateIdentity) && staged == none {
		return nil // Everything is in its place already, and the staging may be gone.
	}
	if canonical.Same(recovery.CandidateIdentity) {
		if staged != none {
			if err = pm.moveArchiveState(pm.installBaseContext(), recovery, recovery.ID, previous); err != nil {
				return err
			}
		}
		if err = pm.pluginsRoot.RenameDirectoryNoReplace(recovery.ID, filepath.Join(recovery.Stage, "candidate")); err != nil {
			return err
		}
	}
	if staged != none {
		if err = pm.pluginsRoot.RenameDirectoryNoReplace(previous, recovery.ID); err != nil {
			return err
		}
	}
	return errors.Join(syncUninstallDirectory(pm.pluginsRoot, recovery.Stage), syncUninstallDirectory(pm.pluginsRoot, "."))
}

// restoreRecoveredState writes the inventory's record of the plugin as it was before the installation: previous, or none.
func (pm *pluginManager) restoreRecoveredState(id string, previous *plugintypes.PluginStateRecord) error {
	stateMu.Lock()
	defer stateMu.Unlock()
	states, err := pm.readPluginStateJSONLocked()
	if err != nil {
		return err
	}
	// What other writers of the state file keep of a plugin that is held back is this from here on.
	pm.recordsMu.Lock()
	if _, held := pm.pendingArchiveState[id]; held {
		pm.pendingArchiveState[id] = previous
	}
	pm.recordsMu.Unlock()
	i := slices.IndexFunc(states, func(state plugintypes.PluginStateRecord) bool { return state.ID == id })
	switch {
	case previous == nil && i < 0:
		return nil
	case previous == nil:
		states = slices.Delete(states, i, i+1)
	case i < 0:
		states = append(states, *previous)
	default:
		states[i] = *previous
	}
	return pm.writePluginStateRecords(states)
}

// discardArchiveCandidate removes the package that is not installed, and the transaction with it. What the plugin wrote while it ran is not the package's: it is set aside first.
func (pm *pluginManager) discardArchiveCandidate(recovery *archiveRecovery) error {
	aside := &setAside{pm: pm, id: recovery.ID, directory: ""}
	for _, name := range pluginStateDirectories() {
		if err := aside.move(filepath.Join(recovery.Stage, "candidate", name), name); err != nil {
			return fmt.Errorf("set aside the %s of an installation that did not commit: %w", name, err)
		}
	}
	return pm.disposeArchiveStage(recovery)
}
