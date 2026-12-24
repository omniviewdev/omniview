package plugin

import (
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
)

// An install or update that a quit, a crash or a loss of power cut off is ended by the next start, from the recovery marker alone. The commit is the line: an installation that did not commit is undone, one that did is
// finished. Nothing of a person's is removed: what a plugin wrote into its data and store goes back with the installation the plugin returns to, or is set aside where it returns to none.
//
// The marker says which directory is which by its identity, so a start moves only what it can prove is the transaction's. A state that cannot be judged so (a directory that is another one, a previous installation
// that is nowhere, an inventory that cannot be read, a move that fails) is left as it is, and reconcileArchiveRecoveries holds the plugin back on it.

// keptPrefix begins the directory of the plugins root that holds what a recovery set aside.
const keptPrefix = ".kept-"

// finishArchiveRecoveries ends what it can of the installations that were cut off, and answers whether it ended any. skip names the plugins that another recovery holds.
func (pm *pluginManager) finishArchiveRecoveries(skip map[string]bool) bool {
	entries, err := pm.stateRoot.ReadDir(".")
	if err != nil {
		return false // reconcileArchiveRecoveries reads the same directory and fails the start on this.
	}
	finished := false
	for _, entry := range entries {
		name, found := strings.CutPrefix(entry.Name(), archiveRecoveryPrefix)
		if !found {
			continue
		}
		// A marker that was never put in its place: the installation had moved nothing yet.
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
		if finishErr := pm.finishArchiveRecovery(recovery); finishErr != nil {
			pm.installLogger().Warnw(pm.installBaseContext(), "interrupted installation was not recovered", "pluginID", id,
				"committed", recovery.committed, "errorClass", telemetryutil.ErrorClass(finishErr))
			continue
		}
		pm.installLogger().Infow(pm.installBaseContext(), "interrupted installation recovered", "pluginID", id, "committed", recovery.committed)
		finished = true
	}
	return finished
}

// finishArchiveRecovery ends one installation that was cut off. Every step leaves a state that it, run again, ends the same way.
func (pm *pluginManager) finishArchiveRecovery(recovery *archiveRecovery) error {
	if err := pm.validateArchiveRecovery(recovery); err != nil {
		return err
	}
	canonical, err := pm.identityOf(recovery.ID)
	if err != nil {
		return err
	}
	if recovery.committed {
		if canonical != recovery.CandidateIdentity {
			return errors.New("the committed installation is not in its place")
		}
		return pm.disposeArchiveStage(recovery)
	}
	states, err := pm.readPluginStateJSON()
	if err != nil {
		return err
	}
	if recovery.firstInstall() {
		if inventoryPublishes(states, recovery.ID) {
			// The inventory publishes the plugin and there is nothing to go back to: the installation is finished, and nothing is removed.
			if err = pm.markArchiveCommitted(recovery); err != nil {
				return err
			}
			return pm.disposeArchiveStage(recovery)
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

// inventoryPublishes says that the inventory lists the plugin as the commit of an installation writes it. A rollback that could not end lists what it left as failed, which publishes nothing.
func inventoryPublishes(states []plugintypes.PluginStateRecord, id string) bool {
	return slices.ContainsFunc(states, func(state plugintypes.PluginStateRecord) bool {
		return state.ID == id && state.Phase != lifecycle.PhaseFailed
	})
}

// identityOf is the identity of a directory of the plugins root, or none where nothing is there.
func (pm *pluginManager) identityOf(name string) (appstate.FilesystemIdentity, error) {
	identity, err := pm.pluginsRoot.DirectoryIdentity(name)
	if os.IsNotExist(err) {
		var none appstate.FilesystemIdentity
		return none, nil
	}
	return identity, err
}

// putBackArchive moves an installation that did not commit out of the plugin's place, and the one it replaced back into it with the plugin's data and store.
func (pm *pluginManager) putBackArchive(recovery *archiveRecovery, canonical appstate.FilesystemIdentity) error {
	previous := filepath.Join(recovery.Stage, "previous")
	staged, err := pm.identityOf(previous)
	if err != nil {
		return err
	}
	var none appstate.FilesystemIdentity
	if recovery.PreviousIdentity != none && canonical != recovery.PreviousIdentity && staged != recovery.PreviousIdentity {
		return errors.New("the installation that was replaced is nowhere")
	}
	if canonical != recovery.CandidateIdentity && staged == none {
		return nil // Everything is in its place already, and the staging may be gone.
	}
	if canonical == recovery.CandidateIdentity {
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
