package plugin

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	"github.com/omniviewdev/omniview/internal/appstate"
)

// Where the start cannot judge what an installation that was cut off left (finishArchiveRecoveries), a person ends it: the version before is put back, or the plugin is removed. Nothing of theirs is deleted: what is in
// the way is moved into a directory of its own under the plugins root. The marker is moved aside last, so that a choice that is itself cut off is still a cut-off installation at the next start.

// ResolveInterruptedInstall ends an installation that was cut off, as a person chose.
func (pm *pluginManager) ResolveInterruptedInstall(id string, restore bool) (plugintypes.PluginInfo, error) {
	if restore {
		return pm.restoreInterrupted(id)
	}
	return pm.removeInterrupted(id)
}

// restoreInterrupted puts back the version that an update which was cut off replaced, with the plugin's data and store, and starts it.
//
//nolint:nonamedreturns // Deferred telemetry records the returned error.
func (pm *pluginManager) restoreInterrupted(id string) (info plugintypes.PluginInfo, err error) {
	ctx, span := installSpanChild(pm.installBaseContext(), "plugin.RestoreInterrupted", id)
	defer func() { installSpanEnd(span, err) }()
	installMu := pm.installOpsLock(id)
	installMu.Lock()
	defer installMu.Unlock()
	recovery, err := pm.takeInterrupted(id)
	if err != nil {
		return info, err
	}
	from, found := pm.previousInstallation(recovery)
	if !found {
		return info, apperror.New(apperror.TypeValidation, http.StatusConflict, "The version before is not there to put back",
			"Remove the plugin instead. Its files are kept.").WithInstance(id)
	}
	aside := &setAside{pm: pm, id: id, directory: ""}
	if err = pm.putBackPrevious(recovery, from, aside); err != nil {
		return info, apperror.Internal(err, "The version before could not be put back").WithInstance(id)
	}
	installSpanPhase(ctx, "restored_files")
	previous := recovery.Previous.PluginStateRecord
	if err = pm.restoreRecoveredState(id, &previous); err == nil {
		err = pm.endInterrupted(id)
	}
	if err != nil {
		return info, apperror.Internal(err, "The version before could not be put back").WithInstance(id)
	}
	pm.startRecovered(ctx, previous)
	pm.emitter.Emit(EventInventoryChanged, InventoryChangedPayload{PluginID: id})
	return pm.GetPlugin(id)
}

// removeInterrupted removes a plugin whose installation was cut off. Its credentials are erased as an uninstall erases them; its files, with its data and store, are kept under the plugins root.
//
//nolint:nonamedreturns // Deferred telemetry records the returned error.
func (pm *pluginManager) removeInterrupted(id string) (info plugintypes.PluginInfo, err error) {
	ctx, span := installSpanChild(pm.installBaseContext(), "plugin.RemoveInterrupted", id)
	defer func() { installSpanEnd(span, err) }()
	installMu := pm.installOpsLock(id)
	installMu.Lock()
	defer installMu.Unlock()
	recovery, err := pm.takeInterrupted(id)
	if err != nil {
		return info, err
	}
	if info, err = pm.GetPlugin(id); err != nil {
		return info, err
	}
	// As an uninstall does: the next plugin of this id, from any source, must not be served what this one saved.
	if err = pm.finishUninstall(ctx, id); err != nil {
		return info, apperror.Internal(err, "The plugin's credentials could not be erased").WithInstance(id)
	}
	// The transaction goes first: a cut between the two leaves the plugin held back, to be removed, and never put back without what was erased.
	aside := &setAside{pm: pm, id: id, directory: ""}
	if err = aside.move(recovery.Stage, "transaction"); err == nil {
		err = aside.move(id, "installed")
	}
	if err == nil {
		installSpanPhase(ctx, "set_aside")
		err = pm.restoreRecoveredState(id, nil)
	}
	if err == nil {
		err = pm.endInterrupted(id)
	}
	if err != nil {
		return info, apperror.Internal(err, "The plugin could not be removed").WithInstance(id)
	}
	emitUnloaded(pm.emitter, id, UnloadUninstalled)
	pm.emitter.Emit(EventInventoryChanged, InventoryChangedPayload{PluginID: id})
	return info, nil
}

// takeInterrupted is the marker of the installation of id that was cut off, with what runs of the plugin stopped. The plugin stays listed, held back, until endInterrupted.
func (pm *pluginManager) takeInterrupted(id string) (*archiveRecovery, error) {
	if err := pm.guardBuiltin(id); err != nil {
		return nil, err
	}
	recovery, err := pm.readArchiveRecovery(id)
	if err != nil {
		return nil, apperror.Internal(err, "Invalid pending plugin archive replacement").WithInstance(id)
	}
	if recovery == nil {
		return nil, apperror.New(apperror.TypeValidation, http.StatusConflict, "No installation of this plugin was interrupted",
			"There is nothing to put back or to remove here.").WithInstance(id)
	}
	pm.recordsMu.RLock()
	record := pm.records[id]
	pm.recordsMu.RUnlock()
	// A start leaves a held plugin with nothing running; a rollback that could not stop the new version leaves its process.
	if record != nil && record.Backend != nil {
		held := *record
		if err = pm.unloadArchivePlugin(recovery); err != nil {
			return nil, err
		}
		held.Backend = nil
		pm.recordsMu.Lock()
		pm.records[id] = &held
		pm.recordsMu.Unlock()
	}
	if err = pm.processMayRun(id); err != nil {
		which := "A process of it"
		if process := interruptedProcess(err); process.PID != 0 {
			which = fmt.Sprintf("Process %d (%s)", process.PID, process.Path)
		}
		return nil, apperror.New(apperror.TypeValidation, http.StatusConflict, "The plugin may still be running",
			which+" from before is still there, or could not be checked. Quit that process or restart the computer, then try again.").WithInstance(id)
	}
	laid, err := pm.asLaidOut(recovery)
	if err != nil {
		return nil, apperror.Internal(err, "The plugin's directories could not be read").WithInstance(id)
	}
	return laid, nil
}

// asLaidOut is the installation that was cut off, as its directories lie. A marker of another copy of the home identifies none of them, so for a person's choice, which deletes nothing of theirs, where each one is
// says which it is: only the transaction puts an installation in the staging.
func (pm *pluginManager) asLaidOut(recovery *archiveRecovery) (*archiveRecovery, error) {
	if !recovery.foreign {
		return recovery, nil
	}
	found := [3]appstate.FilesystemIdentity{}
	for i, location := range []string{recovery.ID, filepath.Join(recovery.Stage, "previous"), filepath.Join(recovery.Stage, "candidate")} {
		var err error
		if found[i], err = pm.identityOf(location); err != nil {
			return nil, err
		}
	}
	canonical, previous, candidate := found[0], found[1], found[2]
	var none appstate.FilesystemIdentity
	if candidate == none && previous != none {
		candidate = canonical
	}
	if previous == none && !recovery.firstInstall() {
		previous = canonical
	}
	laid := *recovery
	laid.PreviousIdentity, laid.CandidateIdentity = previous, candidate
	return &laid, nil
}

// interruptedChoice is what a person can do about an installation that was cut off.
func (pm *pluginManager) interruptedChoice(recovery *archiveRecovery) string {
	if _, found := pm.previousInstallation(recovery); found {
		return plugintypes.InterruptedRestorable
	}
	return plugintypes.InterruptedRemovable
}

// previousInstallation is where the installation that the cut-off update replaced is, by the identity the marker holds of it.
func (pm *pluginManager) previousInstallation(recovery *archiveRecovery) (string, bool) {
	laid, err := pm.asLaidOut(recovery)
	if err != nil || laid.committed || laid.firstInstall() {
		return "", false
	}
	for _, location := range []string{laid.ID, filepath.Join(laid.Stage, "previous")} {
		if identity, readErr := pm.identityOf(location); readErr == nil && identity.Same(laid.PreviousIdentity) {
			return location, true
		}
	}
	return "", false
}

// giveBack moves the data and store that holder has to the installation at to. Where that one has its own, the other stays with what is set aside.
func (pm *pluginManager) giveBack(holder, to string) error {
	var none appstate.FilesystemIdentity
	for _, name := range pluginStateDirectories() {
		own, err := pm.identityOf(filepath.Join(to, name))
		if err != nil {
			return err
		}
		other, err := pm.identityOf(filepath.Join(holder, name))
		if err != nil {
			return err
		}
		if own != none || other == none {
			continue
		}
		if err = pm.pluginsRoot.RenameDirectoryNoReplace(filepath.Join(holder, name), filepath.Join(to, name)); err != nil {
			return err
		}
	}
	return nil
}

// putBackPrevious moves the installation found at from into the plugin's place. The data and store go back to it before anything else moves, so that a cut leaves them with it.
func (pm *pluginManager) putBackPrevious(recovery *archiveRecovery, from string, aside *setAside) error {
	for _, holder := range []string{recovery.ID, filepath.Join(recovery.Stage, "candidate")} {
		identity, err := pm.identityOf(holder)
		if err != nil {
			return err
		}
		if holder == from || !identity.Same(recovery.CandidateIdentity) {
			continue
		}
		if err = pm.giveBack(holder, from); err != nil {
			return err
		}
	}
	if from != recovery.ID {
		if err := aside.move(recovery.ID, "installed"); err != nil {
			return err
		}
		if err := pm.pluginsRoot.RenameDirectoryNoReplace(from, recovery.ID); err != nil {
			return err
		}
	}
	return aside.move(recovery.Stage, "transaction")
}

// endInterrupted moves the marker aside, which ends the cut-off installation, and drops the record that held the plugin back.
func (pm *pluginManager) endInterrupted(id string) error {
	if _, err := pm.stateRoot.Quarantine(archiveRecoveryName(id)); err != nil {
		return err
	}
	if err := syncUninstallDirectory(pm.stateRoot, "."); err != nil {
		return err
	}
	pm.releaseHeld(id)
	return nil
}

// releaseHeld drops the record that held the plugin back.
func (pm *pluginManager) releaseHeld(id string) {
	stateMu.Lock()
	pm.recordsMu.Lock()
	delete(pm.records, id)
	delete(pm.pendingArchiveState, id)
	themesChanged := pm.replaceThemeFamiliesLocked(id, nil)
	pm.recordsMu.Unlock()
	stateMu.Unlock()
	pm.emitThemesChanged(id, themesChanged)
}

// startRecovered loads a plugin that was put back as a start of the host loads it.
func (pm *pluginManager) startRecovered(ctx context.Context, state plugintypes.PluginStateRecord) {
	if pm.safeStart.Load() {
		return
	}
	entries, err := pm.pluginsRoot.ReadDir(".")
	if err != nil {
		pm.installLogger().Errorw(ctx, "the plugin that was put back is loaded at the next start", "pluginID", state.ID, "errorClass", telemetryutil.ErrorClass(err))
		return
	}
	for _, entry := range entries {
		if entry.Name() != state.ID {
			continue
		}
		toLoad, devPlugins := pm.planPluginLoads([]os.DirEntry{entry}, []plugintypes.PluginStateRecord{state})
		pm.loadPluginsConcurrently(toLoad)
		if len(devPlugins) > 0 && pm.devServerMgr != nil {
			go pm.startDevServers(devPlugins)
		}
	}
}

// setAside is the directory of the plugins root that keeps what a recovery of a plugin moves out of the way. It is made at the first move.
type setAside struct {
	pm            *pluginManager
	id, directory string
}

// move keeps what is at from, if anything is there, as name. A link or a file is moved as the entry it is, and is not followed.
func (s *setAside) move(from, name string) error {
	info, err := s.pm.pluginsRoot.Lstat(from)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if s.directory == "" {
		directory, makeErr := s.pm.pluginsRoot.MkdirTemp(keptPrefix + s.id + "-")
		if makeErr != nil {
			return makeErr
		}
		s.directory = directory
		s.pm.installLogger().Warnw(s.pm.installBaseContext(), "kept what an installation that did not commit left", "pluginID", s.id,
			"directory", s.pm.pluginsRoot.ResolvePath(directory))
	}
	if !info.IsDir() {
		// The directory it goes into was just made: nothing is there to be replaced.
		return s.pm.pluginsRoot.Rename(from, filepath.Join(s.directory, name))
	}
	return s.pm.pluginsRoot.RenameDirectoryNoReplace(from, filepath.Join(s.directory, name))
}
