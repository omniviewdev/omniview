package plugin

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"time"

	"go.opentelemetry.io/otel/attribute"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/derived"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/devserver"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/lifecycle"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/registry"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	"github.com/omniviewdev/omniview/internal/appstate"
	"github.com/omniviewdev/omniview/internal/devcontract"
	"github.com/omniviewdev/omniview/internal/instance"
	"github.com/omniviewdev/omniview/internal/themepack"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	"github.com/omniviewdev/plugin-sdk/pkg/contract"
)

// Only the transaction holding the original marker identity may cross its
// recovery barrier. Public loads, source changes and removals cannot adopt it.
func (uc *unfinishedChanges) checkArchiveAccess(id string, recovery *archiveRecovery) error {
	if recovery == nil {
		return uc.guardArchiveRecovery(id)
	}
	if recovery.ID != id {
		return errors.New("archive transaction identity mismatch")
	}
	file, err := uc.openArchiveRecovery(recovery, os.O_RDONLY)
	if err != nil {
		return err
	}
	return file.Close()
}

func (uc *unfinishedChanges) checkArchiveLoad(id string, opts *LoadPluginOptions) error {
	var recovery *archiveRecovery
	if opts != nil {
		recovery = opts.archive
	}
	if err := uc.checkArchiveAccess(id, recovery); err != nil || recovery == nil {
		return err
	}
	if err := uc.validateArchiveRecovery(recovery); err != nil {
		return err
	}
	expected := recovery.CandidateIdentity
	if opts.archiveRestore {
		if recovery.committed {
			return errors.New("committed archive backup must never be restored")
		}
		expected = recovery.PreviousIdentity
	}
	actual, err := uc.pluginsRoot.DirectoryIdentity(id)
	if err != nil || expected.IsZero() || !actual.Same(expected) {
		return errors.Join(err, errors.New("archive load does not name its captured installation"))
	}
	return nil
}

func (pm *pluginManager) beginArchivePersistence(id string) error {
	stateMu.Lock()
	defer stateMu.Unlock()
	states, err := pm.readPluginStateJSONLocked()
	if err != nil {
		return err
	}
	var previous *plugintypes.PluginStateRecord
	for i := range states {
		if states[i].ID == id {
			previous = &states[i]
			break
		}
	}
	pm.recordsMu.Lock()
	defer pm.recordsMu.Unlock()
	if _, pending := pm.pendingArchiveState[id]; pending {
		return errors.New("plugin already has a pending archive publication")
	}
	if pm.pendingArchiveState == nil {
		pm.pendingArchiveState = make(map[string]*plugintypes.PluginStateRecord)
	}
	pm.pendingArchiveState[id] = previous
	return nil
}

func (pm *pluginManager) endArchivePersistence(id string) {
	stateMu.Lock()
	defer stateMu.Unlock()
	pm.recordsMu.Lock()
	delete(pm.pendingArchiveState, id)
	pm.recordsMu.Unlock()
}

// Usually a rejected commit never changed the durable preimage. If rename
// succeeded before a later sync failed, restore only this transaction's state;
// never roll another plugin's legitimate update back with a whole-file copy.
func (pm *pluginManager) restoreArchivePersistence(id string) error {
	stateMu.Lock()
	defer stateMu.Unlock()
	states, err := pm.readPluginStateJSONLocked()
	if err != nil {
		return err
	}
	pm.recordsMu.RLock()
	previous, pending := pm.pendingArchiveState[id]
	pm.recordsMu.RUnlock()
	if !pending {
		return errors.New("archive durable preimage is unavailable")
	}
	matches := previous == nil
	for _, state := range states {
		if state.ID == id {
			matches = previous != nil && reflect.DeepEqual(*previous, state)
			break
		}
	}
	if matches {
		return nil
	}
	return pm.writePluginStateRecords(pm.pluginStateSnapshot(""))
}

// A successful state write followed by a marker failure is not reversible:
// the committed byte may already be visible despite a failed Sync. The caller
// must retain both installations and report explicit committed recovery state.
//
//nolint:nonamedreturns // Deferred telemetry records the publication state and error.
func (pm *pluginManager) commitArchiveInventory(
	ctx context.Context, recovery *archiveRecovery, families []themepack.Family, source string,
) (stateWritten bool, err error) {
	ctx, span := installSpanChild(ctx, "plugin.archive.commit", recovery.ID)
	defer func() {
		span.SetAttributes(attribute.Bool("state_written", stateWritten))
		installSpanEnd(span, err)
	}()
	var themesChanged themeCatalogChange
	defer func() { pm.emitThemesChanged(recovery.ID, themesChanged) }()
	// Trust may change during candidate startup. Linearize durable publication
	// with source retirement; never hold the source guard during an event.
	if source != "" {
		unlock, lockErr := pm.lockRegistrySource(ctx, source)
		if lockErr != nil {
			return false, registryDownloadError(lockErr)
		}
		defer unlock()
	}
	stateMu.Lock()
	defer stateMu.Unlock()
	if err = pm.validateArchiveRecovery(recovery); err != nil {
		return false, err
	}
	installSpanPhase(ctx, "validated")
	if err = pm.writePluginStateRecords(pm.pluginStateSnapshot(recovery.ID)); err != nil {
		return false, err
	}
	stateWritten = true
	installSpanPhase(ctx, "state_written")
	err = pm.markArchiveCommitted(recovery)
	if err == nil {
		installSpanPhase(ctx, "marker_committed")
	}
	pm.recordsMu.Lock()
	delete(pm.pendingArchiveState, recovery.ID)
	if recovery.committed {
		// Identical source bytes do not authorize cache writes for a new installation.
		themesChanged = pm.publishRunningThemesLocked(recovery.ID, families, true)
	}
	pm.recordsMu.Unlock()
	return stateWritten, err
}

func (pm *pluginManager) preflightArchive(metadata config.PluginMeta, candidate string, entries *themeArchiveEntries) ([]themepack.Family, error) {
	location := pm.pluginsRoot.ResolvePath(candidate)
	if err := validateForLoad(metadata.ID, metadata, location, false); err != nil {
		return nil, err
	}
	root, err := pm.pluginsRoot.OpenRoot(candidate)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	pack, err := themepack.LoadRoot(root, metadata)
	if err != nil {
		return nil, err
	}
	if pack.Only {
		if archiveErr := entries.validate(metadata, pack.Families, func(name string, limit int) ([]byte, error) {
			return derived.ReadDataPackMember(root, name, limit)
		}); archiveErr != nil {
			return nil, archiveErr
		}
	} else if metadata.IsDataOnly() && entries.executableErr != nil {
		return nil, entries.executableErr
	}
	if !metadata.HasBackendCapabilities() {
		return pack.Documents, nil
	}
	manifest := os.Getenv(devcontract.WorkspaceEnvironment)
	if manifest == "" {
		return pack.Documents, nil
	}
	workspace, err := devcontract.ResolveWorkspace(devcontract.ResolveOptions{
		EnvironmentManifest: manifest,
		StateRoot:           pm.stateRoot.ResolvePath(""),
	})
	if err != nil {
		return nil, err
	}
	return pack.Documents, instance.VerifyPluginArtifact(workspace, metadata.ID, filepath.Join(location, "bin", plugintypes.BinaryName()))
}

// Unlike public unload, this private path may stop its captured runtime while
// a recovery marker exists. It never removes or adopts a canonical directory.
func (pm *pluginManager) unloadArchivePlugin(recovery *archiveRecovery) error {
	if err := pm.checkArchiveAccess(recovery.ID, recovery); err != nil {
		return err
	}
	held := pm.holds(recovery.ID)
	if pm.healthChecker != nil {
		pm.healthChecker.CancelRecovery(recovery.ID)
	}
	if pm.devServerMgr != nil && pm.devServerMgr.IsManaged(recovery.ID) {
		if err := pm.devServerMgr.StopDevServer(recovery.ID); err != nil {
			return apperror.Wrap(err, apperror.TypePluginLoadFailed, http.StatusConflict,
				"Failed to stop existing dev server").WithInstance(recovery.ID)
		}
	}
	ops := pm.pluginOpsLock(recovery.ID)
	ops.Lock()
	defer ops.Unlock()
	if err := pm.checkArchiveAccess(recovery.ID, recovery); err != nil {
		return err
	}
	pm.noteConnections(recovery.ID, false)
	if err := pm.unloadPluginLocked(recovery.ID); err != nil {
		return apperror.Wrap(err, apperror.TypePluginLoadFailed, http.StatusConflict,
			"Failed to unload existing plugin").WithInstance(recovery.ID)
	}
	// An update or a reinstall puts other files in the plugin's place: the window drops the interface it drew from the old ones, and draws the new when the plugin runs again.
	if held {
		emitUnloaded(pm.emitter, recovery.ID, UnloadReloaded)
	}
	return nil
}

func restoreArchiveRecordFields(record *plugintypes.PluginRecord, previous *plugintypes.PluginStateRecord, revision string) {
	record.Metadata = previous.Metadata
	record.Phase, record.Enabled = previous.Phase, previous.Enabled
	record.DevMode, record.DevPath = previous.DevMode, previous.DevPath
	record.LastError, record.ErrorCount = previous.LastError, previous.ErrorCount
	record.InstalledAt = previous.InstalledAt
	record.ReleaseChannel = previous.ReleaseChannel
	record.ArchiveProvenance = previous.ArchiveProvenance
	record.UnfitReleases = previous.UnfitReleases
	if revision != "" {
		record.Revision = revision
	}
}

func archiveRuntimeUsable(record *plugintypes.PluginRecord) bool {
	return record != nil && (!record.Metadata.HasBackendCapabilities() ||
		(record.Backend != nil && record.Backend.Healthy() && !record.Backend.Exited()))
}

// A failed controller shutdown can leave a Running record after its process has
// exited. Retire that false fast path under the normal lifecycle lock so rollback
// must construct a genuinely live original backend.
func (pm *pluginManager) retireInactiveArchiveRuntime(recovery *archiveRecovery) error {
	ops := pm.pluginOpsLock(recovery.ID)
	ops.Lock()
	defer ops.Unlock()
	if err := pm.checkArchiveAccess(recovery.ID, recovery); err != nil {
		return err
	}
	pm.recordsMu.RLock()
	record := pm.records[recovery.ID]
	pm.recordsMu.RUnlock()
	if record == nil || archiveRuntimeUsable(record) {
		return nil
	}
	pm.recordsMu.Lock()
	stopped := pm.records[recovery.ID] == record && record.Phase == lifecycle.PhaseRunning
	if stopped {
		record.Phase = lifecycle.PhaseStopped
	}
	pm.recordsMu.Unlock()
	if stopped && record.StateMachine != nil {
		record.StateMachine.ForcePhase(lifecycle.PhaseStopped, "archive rollback retired an exited backend")
	}
	return nil
}

//nolint:gocognit,funlen // Recovery handles distinct runtime and ownership states.
func (pm *pluginManager) restoreArchiveRuntime(
	ctx context.Context, recovery *archiveRecovery, original *plugintypes.PluginRecord, wasManaged, unloaded bool,
	restoredThemes *[]themepack.Family,
) (err error) {
	if recovery.Previous == nil {
		return nil
	}
	previous := &recovery.Previous.PluginStateRecord
	ctx, span := installSpanChild(ctx, "plugin.archive.recover", recovery.ID,
		attribute.Bool("was_managed", wasManaged),
		attribute.Bool("previous_running", previous.Phase == lifecycle.PhaseRunning))
	defer func() { installSpanEnd(span, err) }()
	installedAt := previous.InstalledAt
	revision := ""
	if original != nil {
		installedAt = original.InstalledAt
		revision = original.Revision // The durable journal does not carry session identity.
	}
	if err := pm.retireInactiveArchiveRuntime(recovery); err != nil {
		return err
	}
	installSpanPhase(ctx, "inactive_runtime_retired")
	if wasManaged && previous.DevMode {
		state, err := pm.devServerMgr.StartDevServerForPath(recovery.ID, previous.DevPath)
		if err != nil {
			return err
		}
		if previous.Phase == lifecycle.PhaseRunning &&
			(state.GoStatus == devserver.DevProcessStatusError || state.ViteStatus == devserver.DevProcessStatusError) {
			return fmt.Errorf("original managed source did not recover: %s", state.LastError)
		}
	}
	if previous.Phase == lifecycle.PhaseRunning {
		if !unloaded && archiveRuntimeUsable(original) {
			installSpanPhase(ctx, "resume_original_backend")
			// An unload refusal may have stopped some controllers without killing
			// the old backend. Resume them using that same original runtime.
			resumed := plugintypes.NewPluginRecord(recovery.ID, previous.Metadata, previous.Phase)
			restoreArchiveRecordFields(resumed, previous, revision)
			resumed.InstalledAt, resumed.Backend = installedAt, original.Backend
			// Held from the start to the publication, as a load holds it: a report of the process's crash waits for both.
			ops := pm.pluginOpsLock(recovery.ID)
			ops.Lock()
			defer ops.Unlock()
			if resumed.Backend != nil {
				if err := pm.startPlugin(resumed, resumed.Backend); err != nil {
					return err
				}
			}
			if !archiveRuntimeUsable(resumed) {
				return errors.New("original backend exited while its controllers were being restored")
			}
			pm.registerStateObserver(recovery.ID, resumed.StateMachine)
			pm.recordsMu.Lock()
			pm.records[recovery.ID] = resumed
			pm.setExtensionLocked(resumed, nil)
			pm.recordsMu.Unlock()
			// The runtime was running already, so no transition names its views as still to be read.
			pm.awaitViewFiles(recovery.ID, resumed.StateMachine)
			pm.queuePacks(recovery.ID)
			return nil
		}
		installSpanPhase(ctx, "reload_original")
		_, err := pm.LoadPlugin(recovery.ID, &LoadPluginOptions{
			ExistingState: previous, archive: recovery, archiveRestore: true, packageRevision: revision,
			restoredThemes: restoredThemes,
		})
		if err != nil {
			return err
		}
		pm.recordsMu.RLock()
		restored := pm.records[recovery.ID]
		pm.recordsMu.RUnlock()
		if !archiveRuntimeUsable(restored) {
			return errors.New("original backend is not live after archive rollback")
		}
		pm.recordsMu.Lock()
		restoreArchiveRecordFields(pm.records[recovery.ID], previous, revision)
		pm.records[recovery.ID].InstalledAt = installedAt
		pm.recordsMu.Unlock()
		return nil
	}
	record := plugintypes.NewPluginRecord(recovery.ID, previous.Metadata, previous.Phase)
	restoreArchiveRecordFields(record, previous, revision)
	record.InstalledAt = installedAt
	// Why it does not run is not in the journal: the record of before the update has it.
	if original != nil {
		record.Incompatible, record.Unfit = original.Incompatible, original.Unfit
	}
	pm.recordsMu.Lock()
	pm.records[recovery.ID] = record
	pm.recordsMu.Unlock()
	return nil
}

// The marker's commit bit must be durable before deleting previous bytes. A
// rejected candidate is disposable; an uncommitted original never is.
func (pm *pluginManager) disposeArchiveStage(recovery *archiveRecovery) error {
	if err := pm.validateArchiveRecovery(recovery); err != nil {
		return err
	}
	previous := filepath.Join(recovery.Stage, "previous")
	if _, err := pm.pluginsRoot.DirectoryIdentity(previous); err == nil {
		if !recovery.committed {
			return errors.New("refusing to dispose of an uncommitted original installation")
		}
		if err := pm.pluginsRoot.RemoveAll(previous); err != nil {
			return err
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	if err := pm.validateArchiveRecovery(recovery); err != nil {
		return err
	}
	candidate := filepath.Join(recovery.Stage, "candidate")
	if _, err := pm.pluginsRoot.DirectoryIdentity(candidate); err == nil {
		if err := pm.pluginsRoot.RemoveAll(candidate); err != nil {
			return err
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	if err := pm.validateArchiveRecovery(recovery); err != nil {
		return err
	}
	if err := pm.pluginsRoot.Remove(recovery.Stage); err != nil && !os.IsNotExist(err) {
		return err
	}
	if err := syncUninstallDirectory(pm.pluginsRoot, "."); err != nil {
		return err
	}
	return pm.removeArchiveRecoveryMarker(recovery)
}

func (pm *pluginManager) archiveRecoveryFailure(recovery *archiveRecovery, cause error) error {
	pm.installLogger().Errorw(pm.installBaseContext(), "plugin archive rollback requires recovery",
		"pluginID", recovery.ID, "errorClass", telemetryutil.ErrorClass(cause))
	pm.endArchivePersistence(recovery.ID)
	// A plugin that requires recovery is not served, although a rollback that resumed its process registered it again.
	pm.retireFailedBackend(recovery.ID)
	choice := pm.interruptedChoice(recovery)
	pm.recordsMu.Lock()
	record := pm.records[recovery.ID]
	if record == nil || record.Backend == nil {
		record = plugintypes.NewPluginRecord(recovery.ID, recovery.Candidate, lifecycle.PhaseFailed)
		if recovery.Previous != nil {
			restoreArchiveRecordFields(record, &recovery.Previous.PluginStateRecord, "")
		}
	}
	record.Phase = lifecycle.PhaseFailed
	record.Interrupted = choice
	record.LastError = fmt.Sprintf("archive replacement requires recovery at %s: %v", pm.pluginsRoot.ResolvePath(recovery.Stage), cause)
	pm.records[recovery.ID] = record
	themesChanged := pm.replaceThemeFamiliesLocked(recovery.ID, nil)
	pm.recordsMu.Unlock()
	pm.emitThemesChanged(recovery.ID, themesChanged)
	if record.StateMachine != nil {
		record.StateMachine.ForcePhase(lifecycle.PhaseFailed, "archive rollback requires recovery")
	}
	persistErr := pm.persistPluginOperation(recovery.ID)
	detail := fmt.Errorf("archive replacement requires recovery at %s: %w", pm.pluginsRoot.ResolvePath(recovery.Stage), errors.Join(cause, persistErr))
	return apperror.Wrap(detail, apperror.TypePluginInstallFailed,
		http.StatusInternalServerError, "Plugin archive rollback requires recovery").WithInstance(recovery.ID).
		WithSuggestions("The original installation is retained in the private recovery directory; do not replace or delete unrelated canonical entries.")
}

func (pm *pluginManager) archivePublicationFailure(recovery *archiveRecovery, cause error) error {
	pm.installLogger().Errorw(pm.installBaseContext(), "plugin archive publication requires recovery",
		"pluginID", recovery.ID, "committed", recovery.committed, "errorClass", telemetryutil.ErrorClass(cause))
	pm.endArchivePersistence(recovery.ID)
	errorType := apperror.TypePluginCommitUncertain
	title := "Plugin publication requires recovery"
	description := "candidate inventory was written, but logical commit could not be confirmed; retain both installations and recovery proof"
	if recovery.committed {
		errorType = apperror.TypePluginCommittedCleanupPending
		title = "Plugin committed; backup cleanup pending"
		description = "candidate commit is confirmed; do not restore the previous backup"
	}
	detail := fmt.Errorf("%s; recovery files at %s: %w", description, pm.pluginsRoot.ResolvePath(recovery.Stage), cause)
	pm.recordsMu.Lock()
	if record := pm.records[recovery.ID]; record != nil {
		record.LastError = detail.Error()
	}
	pm.recordsMu.Unlock()
	persistErr := pm.persistPluginOperation(recovery.ID)
	return apperror.Wrap(errors.Join(detail, persistErr), errorType,
		http.StatusInternalServerError, title).WithInstance(recovery.ID)
}

// pluginStateDirectories are the directories of a plugin's directory that are the plugin's state, not its package: they stay with whichever installation is in its place.
func pluginStateDirectories() [2]string { return [2]string{"data", "store"} }

// moveArchiveState transfers directory capabilities, not copies of their bytes.
// Cached appstate roots and controller-held handles must keep naming the same
// inodes after either publication or rollback.
func (pm *pluginManager) moveArchiveState(ctx context.Context, recovery *archiveRecovery, from, to string) error {
	if err := pm.validateArchiveRecovery(recovery); err != nil {
		return err
	}
	for _, name := range pluginStateDirectories() {
		source := filepath.Join(from, name)
		if _, err := pm.pluginsRoot.DirectoryIdentity(source); os.IsNotExist(err) {
			continue
		} else if err != nil {
			return err
		}
		if err := pm.pluginsRoot.RenameDirectoryNoReplace(source, filepath.Join(to, name)); err != nil {
			return err
		}
		installSpanPhase(ctx, "moved_"+name)
	}
	return errors.Join(syncUninstallDirectory(pm.pluginsRoot, from), syncUninstallDirectory(pm.pluginsRoot, to))
}

//nolint:gocognit // Rollback preserves ownership checks across each transaction phase.
func (pm *pluginManager) rollbackArchive(
	ctx context.Context, recovery *archiveRecovery, original *plugintypes.PluginRecord,
	wasManaged, oldUnloaded, candidatePublished bool, cause error,
) (result error) {
	ctx, span := installSpanChild(ctx, "plugin.archive.rollback", recovery.ID,
		attribute.Bool("candidate_published", candidatePublished), attribute.Bool("old_unloaded", oldUnloaded))
	// The rollback span reports the rollback's own outcome, not the install cause it answers.
	defer func() { installSpanEnd(span, result) }()
	log := pm.installLogger()
	log.Warnw(ctx, "plugin archive rollback started", "pluginID", recovery.ID, "candidatePublished", candidatePublished,
		"errorClass", telemetryutil.ErrorClass(cause))
	fail := func(step string, err error) error {
		log.Warnw(ctx, "plugin archive rollback step failed", "pluginID", recovery.ID, "step", step,
			"errorClass", telemetryutil.ErrorClass(err))
		span.SetAttributes(attribute.String("failed_step", step))
		return pm.archiveRecoveryFailure(recovery, errors.Join(cause, err))
	}
	if candidatePublished {
		installSpanPhase(ctx, "unload_candidate")
		if err := pm.unloadArchivePlugin(recovery); err != nil {
			if recovery.firstInstall() {
				// The candidate cannot be stopped, so nothing erases what a user entered while it ran, and the rollback ends as one
				// that requires recovery, which a person ends by hand. The erasure is recorded as owed first, which needs neither the
				// store nor the process, so that the installation that follows settles it before it reads (oweFailedInstall). What the
				// manager holds of the plugin's bindings goes with it, as it does for an uninstall.
				if oweErr := pm.oweFailedInstall(ctx, recovery.ID, err); oweErr != nil {
					err = errors.Join(err, oweErr)
				}
				pm.forgetCredentialBindings(recovery.ID)
			}
			return fail("unload_candidate", err)
		}
	}
	if recovery.firstInstall() {
		// A first installation that rolls back leaves no plugin, and so no credential record of it: a user could enter a credential
		// for it while its process ran. The process is gone and its bind retired here, and no file is moved yet, so that a crash from
		// here on finds the erasure done or owed and the marker, which says the installation never committed, still on the disk. What
		// the manager holds of the plugin's bindings goes after the erase, whatever it came to, as it does for an uninstall
		// (finishUninstall): a plugin installed again under the ID reads its own. An update has an installation to go back to, whose
		// records are the user's, and erases none.
		err := pm.eraseFailedInstall(ctx, recovery.ID)
		pm.forgetCredentialBindings(recovery.ID)
		if err != nil {
			return fail("erase_credentials", err)
		}
	}
	if err := pm.validateArchiveRecovery(recovery); err != nil {
		return fail("validate", err)
	}
	canonical, err := pm.pluginsRoot.DirectoryIdentity(recovery.ID)
	if err == nil && canonical == recovery.CandidateIdentity {
		if recovery.PreviousIdentity != (appstate.FilesystemIdentity{}) {
			installSpanPhase(ctx, "move_state_to_previous")
			if err = pm.moveArchiveState(ctx, recovery, recovery.ID, filepath.Join(recovery.Stage, "previous")); err != nil {
				return fail("move_state_to_previous", err)
			}
		}
		installSpanPhase(ctx, "stage_candidate")
		if err = pm.pluginsRoot.RenameDirectoryNoReplace(recovery.ID, filepath.Join(recovery.Stage, "candidate")); err != nil {
			return fail("stage_candidate", err)
		}
		var noPreviousInstallation appstate.FilesystemIdentity
		if recovery.PreviousIdentity == noPreviousInstallation {
			// A first installation that rolls back leaves no plugin: the directory the
			// candidate had, and the state the host opened in it while the plugin
			// started, are disposed of for good. A replacement keeps its state
			// directories and the roots held on them, and releases nothing.
			pm.releasePluginState(recovery.ID)
		}
	} else if err != nil && !os.IsNotExist(err) {
		return fail("identify_canonical", err)
	}
	if recovery.PreviousIdentity != (appstate.FilesystemIdentity{}) {
		previous := filepath.Join(recovery.Stage, "previous")
		if _, err = pm.pluginsRoot.DirectoryIdentity(previous); err == nil {
			installSpanPhase(ctx, "restore_previous")
			if err = pm.pluginsRoot.RenameDirectoryNoReplace(previous, recovery.ID); err != nil {
				return fail("restore_previous", err)
			}
		} else if !os.IsNotExist(err) {
			return fail("identify_previous", err)
		}
		actual, identityErr := pm.pluginsRoot.DirectoryIdentity(recovery.ID)
		if identityErr != nil || actual != recovery.PreviousIdentity {
			return fail("verify_previous",
				errors.Join(identityErr, errors.New("original archive installation could not be restored")))
		}
	}
	installSpanPhase(ctx, "restore_runtime")
	var restoredThemes []themepack.Family
	pm.recordsMu.RLock()
	if owner := pm.themeOwners[recovery.ID]; owner != nil {
		restoredThemes = owner.families
	}
	pm.recordsMu.RUnlock()
	if err = pm.restoreArchiveRuntime(ctx, recovery, original, wasManaged, oldUnloaded, &restoredThemes); err != nil {
		return fail("restore_runtime", err)
	}
	installSpanPhase(ctx, "restore_persistence")
	if err := pm.restoreArchivePersistence(recovery.ID); err != nil {
		return fail("restore_persistence", err)
	}
	installSpanPhase(ctx, "dispose_stage")
	if err := pm.disposeArchiveStage(recovery); err != nil {
		return fail("dispose_stage", err)
	}
	stateMu.Lock()
	pm.recordsMu.Lock()
	delete(pm.pendingArchiveState, recovery.ID)
	themesChanged := pm.publishRunningThemesLocked(recovery.ID, restoredThemes, false)
	pm.recordsMu.Unlock()
	stateMu.Unlock()
	pm.emitThemesChanged(recovery.ID, themesChanged)
	// A restored plugin that publishes a source runs again under a new generation: the windows that hold the old one
	// must list again. This is not a success event for the rejected update, so a plugin with no source announces nothing.
	if restored, lookupErr := pm.GetPlugin(recovery.ID); lookupErr == nil && restored.Extension != nil {
		pm.emitter.Emit(EventInventoryChanged, InventoryChangedPayload{PluginID: recovery.ID})
	}
	return cause
}

type archiveInstallCheck func(*plugintypes.PluginRecord, *config.PluginMeta) error

func themeConsentMismatch() error {
	return apperror.New(apperror.TypePluginThemeConsentMismatch, http.StatusUnprocessableEntity,
		"Package is not data-only", "This change requires consent to install plugin code. Nothing was installed. Review the release and contact the registry administrator.")
}

// ownerUpdateNeeded is the refusal of an install whose plugin reads through one that needs an update itself: it says whose, by the name that one is installed with. title says what was not done.
func (pm *pluginManager) ownerUpdateNeeded(cause error, owner, title string) *apperror.AppError {
	pm.recordsMu.RLock()
	name := owner
	if record := pm.records[owner]; record != nil {
		name = shownName(record.Metadata.Name, owner)
	}
	pm.recordsMu.RUnlock()
	detail := fmt.Sprintf("This plugin needs the “%s” update first.", name)
	var refused *plugintypes.IncompatibleError
	if errors.As(cause, &refused) {
		switch {
		case refused.MinOmniview != nil:
			detail = fmt.Sprintf("This plugin needs “%s”, which needs a newer Omniview.", name)
		case refused.Unfit != nil:
			detail = fmt.Sprintf("This plugin needs “%s”, which %s.", name, contract.Fit(refused.Unfit.Fit).Words())
		}
	}
	return apperror.WrapWithDetail(cause, apperror.TypePluginOwnerUpdateNeeded, http.StatusUnprocessableEntity, title, detail)
}

// incompatibleInstall is the refusal of a release that started and is not for this host, in the host's words and with what became of the install.
func incompatibleInstall(cause error, facts plugintypes.Incompatibility, installed bool) *apperror.AppError {
	if installed {
		return apperror.WrapWithDetail(cause, apperror.TypePluginIncompatible, http.StatusUnprocessableEntity,
			"Version not installed", facts.String()+" The installed version was kept.")
	}
	return apperror.WrapWithDetail(cause, apperror.TypePluginIncompatible, http.StatusUnprocessableEntity,
		"Plugin not installed", facts.String()+" Nothing was installed.")
}

// unreviewedCodeUpdate is the refusal of an update that was not chosen in a release
// review: the person's window cannot be assumed to have a place to review it, so the
// sentence says only what happened to the plugin.
func unreviewedCodeUpdate() error {
	return apperror.New(apperror.TypePluginThemeConsentMismatch, http.StatusUnprocessableEntity,
		"Update not installed", "This release adds plugin code to a plugin that had none, so the installed version was kept.")
}

func unreviewedProcess() error {
	return apperror.New(apperror.TypePluginThemeConsentMismatch, http.StatusUnprocessableEntity,
		"Update not installed", "This release adds a program to a plugin that had none. Choose Review update to install it.")
}

// A version number alone cannot grant permission to run plugin code.
func keepUnreviewedUpdateDataOnly(current *plugintypes.PluginRecord, candidate *config.PluginMeta) error {
	if current != nil && current.Metadata.IsDataOnly() && !candidate.IsDataOnly() {
		return unreviewedCodeUpdate()
	}
	return nil
}

func checkCodeConsent(requireDataOnly bool, candidate *config.PluginMeta) error {
	if requireDataOnly && !candidate.IsDataOnly() {
		return themeConsentMismatch()
	}
	return nil
}

// Recheck before replacing or starting a package. The final commit takes the
// source guard atomically; these checks keep already-revoked bytes out of those stages.
func (pm *pluginManager) checkArchiveSource(ctx context.Context, source string) error {
	if source != "" {
		if _, _, err := pm.registryClientForSource(ctx, source); err != nil {
			return registryDownloadError(err)
		}
	}
	return nil
}

//nolint:gocognit,gocyclo,cyclop,funlen,nonamedreturns // Transaction and deferred telemetry require this structure.
func (pm *pluginManager) installArchiveCandidate(
	ctx context.Context, path string, metadata *config.PluginMeta, version, channel string, verification archiveVerification,
	check archiveInstallCheck,
) (statePublished bool, err error) {
	if err := pm.guardProductOwned(metadata.ID); err != nil {
		return false, err
	}
	stage, err := pm.pluginsRoot.MkdirTemp(archiveStagePrefix + metadata.ID + "-")
	if err != nil {
		return false, apperror.Internal(err, "Failed to create private archive staging")
	}
	stageIdentity, err := pm.pluginsRoot.DirectoryIdentity(stage)
	if err != nil {
		return false, err
	}
	preserveStage := false
	defer func() {
		if preserveStage {
			return
		}
		actual, identityErr := pm.pluginsRoot.DirectoryIdentity(stage)
		if identityErr != nil || actual != stageIdentity {
			err = errors.Join(err, identityErr, errors.New("archive staging identity changed; refusing cleanup"))
			return
		}
		err = errors.Join(err, pm.pluginsRoot.RemoveAll(stage))
	}()
	candidate := filepath.Join(stage, "candidate")
	if err = pm.pluginsRoot.MkdirAll(candidate, 0700); err != nil {
		return false, err
	}
	extractCtx, extractSpan := installSpanChild(ctx, "plugin.Extract", metadata.ID)
	var themeEntries themeArchiveEntries
	themeEntries.strict = metadata.IsThemeBundle()
	themeEntries.visuals = themeEntries.strict && slices.Contains(metadata.Capabilities, "visuals")
	err = unpackPluginArchive(path, pm.pluginsRoot.ResolvePath(candidate), verification.digest, &themeEntries)
	installSpanEnd(extractSpan, err)
	if err != nil {
		pm.installLogger().Warnw(extractCtx, "plugin archive extraction failed", "pluginID", metadata.ID,
			"errorClass", telemetryutil.ErrorClass(err))
		if errors.Is(err, errArchiveDigestMismatch) {
			if verification.registry.ID != "" {
				return false, registryDownloadError(err)
			}
			return false, localSelectionChanged()
		}
		if themeEntries.strict && themeEntries.err != nil {
			return false, apperror.Wrap(err, apperror.TypePluginLoadFailed, http.StatusUnprocessableEntity, "Plugin archive preflight rejected")
		}
		return false, apperror.Wrap(err, apperror.TypePluginInstallFailed, http.StatusInternalServerError, "Failed to unpack plugin package")
	}
	// Runtime state belongs to the installed plugin, never to package contents.
	// Resolve reserved paths through the destination filesystem so case aliases
	// are rejected on case-insensitive volumes without banning distinct names.
	for _, name := range pluginStateDirectories() {
		if _, statErr := pm.pluginsRoot.Stat(filepath.Join(candidate, name)); statErr == nil {
			return false, fmt.Errorf("plugin package contains reserved runtime directory %q", name)
		} else if !os.IsNotExist(statErr) {
			return false, statErr
		}
	}
	actualMetadata, metadataErr := themepack.LoadPluginMetadata(pm.pluginsRoot.ResolvePath(candidate))
	if metadataErr != nil {
		return false, apperror.Wrap(metadataErr, apperror.TypePluginInstallFailed,
			http.StatusUnprocessableEntity, "Invalid extracted plugin metadata")
	}
	if actualMetadata.ID != metadata.ID {
		return false, apperror.New(apperror.TypeValidation, http.StatusUnprocessableEntity,
			"Extracted plugin identity changed", "The extracted plugin ID does not match the requested archive transaction.")
	}
	// The loader consumes the extracted file, not an earlier tar entry.
	// All capability, trust, publication and event decisions use that same data.
	*metadata = actualMetadata
	if err = checkCodeConsent(verification.requireDataOnly, metadata); err != nil {
		return false, err
	}
	// The signature covers the archive, not the version the registry lists it
	// under: without this an old signed release could be served as a new one.
	if version != "" && metadata.Version != version {
		return false, packageVerificationError(nil,
			fmt.Sprintf("The registry offered version %q, but the signed archive contains version %q.", version, metadata.Version))
	}
	// What was unpacked is what would run. A refusal here has stopped nothing.
	if err = pm.admitFit(ctx, candidate, metadata); err != nil {
		return false, err
	}
	pm.emitter.Emit(EventInstallStarted, metadata)
	families, err := pm.preflightArchive(*metadata, candidate, &themeEntries)
	if err != nil {
		return false, apperror.Wrap(err, apperror.TypePluginLoadFailed, http.StatusInternalServerError, "Plugin archive preflight rejected")
	}
	if err = pm.checkArchiveSource(ctx, verification.registry.Source); err != nil {
		return false, err
	}
	if pm.prepareReplace != nil {
		// Only now: a package that is refused must not have stopped anything.
		prepare := pm.prepareReplace
		if verification.automatic {
			prepare = pm.replaceIdle
		}
		release, endErr := prepare(ctx, metadata.ID, "Update plugin", "update")
		if endErr != nil {
			return false, endErr
		}
		defer release()
	}

	ops := pm.pluginOpsLock(metadata.ID)
	ops.Lock()
	pm.recordsMu.RLock()
	original := pm.records[metadata.ID]
	if check != nil {
		if err = check(original, metadata); err != nil {
			pm.recordsMu.RUnlock()
			ops.Unlock()
			return false, err
		}
	}
	var previous *plugintypes.PluginStateRecord
	if original != nil {
		state := original.ToStateRecord()
		// The recovery journal refuses members it does not know, so an older app could not read one that holds this.
		state.UnfitReleases = nil
		previous = &state
	}
	pm.recordsMu.RUnlock()
	wasManaged := pm.devServerMgr != nil && pm.devServerMgr.IsManaged(metadata.ID)
	if err = pm.beginArchivePersistence(metadata.ID); err != nil {
		ops.Unlock()
		return false, err
	}
	recovery, prepareErr := pm.prepareArchiveRecovery(metadata.ID, stage, previous, *metadata)
	ops.Unlock()
	if prepareErr != nil {
		pm.endArchivePersistence(metadata.ID)
		marker, _, markerErr := pm.stateRoot.OpenPrivateFile(archiveRecoveryName(metadata.ID), os.O_RDONLY)
		if markerErr == nil {
			if closeErr := marker.Close(); closeErr != nil {
				pm.installLogger().Debugw(ctx, "archive recovery marker close failed", "pluginID", metadata.ID,
					"errorClass", telemetryutil.ErrorClass(closeErr))
			}
		}
		preserveStage = !os.IsNotExist(markerErr)
		return false, apperror.Wrap(prepareErr, apperror.TypePluginInstallFailed, http.StatusInternalServerError, "Failed to prepare owned archive recovery")
	}
	preserveStage = true // All subsequent cleanup requires this captured proof.
	ctx, commitSpan := installSpanChild(ctx, "plugin.Commit", metadata.ID)
	defer func() {
		commitSpan.SetAttributes(attribute.Bool("state_published", statePublished))
		installSpanEnd(commitSpan, err)
	}()
	if previous != nil && previous.Phase == lifecycle.PhaseRunning && recovery.PreviousIdentity == (appstate.FilesystemIdentity{}) {
		cause := apperror.New(apperror.TypePluginInstallFailed, http.StatusConflict,
			"Original installation is unavailable", "Refusing to stop a running plugin without a complete installation to preserve.").WithInstance(metadata.ID)
		if cleanupErr := pm.disposeArchiveStage(recovery); cleanupErr != nil {
			return false, pm.archiveRecoveryFailure(recovery, errors.Join(cause, cleanupErr))
		}
		pm.endArchivePersistence(metadata.ID)
		return false, cause
	}
	if err = pm.unloadArchivePlugin(recovery); err != nil {
		return false, pm.rollbackArchive(ctx, recovery, original, wasManaged, false, false, err)
	}
	installSpanPhase(ctx, "previous_unloaded")
	if err = pm.validateArchiveRecovery(recovery); err != nil {
		return false, pm.rollbackArchive(ctx, recovery, original, wasManaged, true, false, err)
	}
	if recovery.PreviousIdentity != (appstate.FilesystemIdentity{}) {
		if err = pm.pluginsRoot.RenameDirectoryNoReplace(metadata.ID, filepath.Join(stage, "previous")); err != nil {
			return false, pm.rollbackArchive(ctx, recovery, original, wasManaged, true, false, err)
		}
		installSpanPhase(ctx, "previous_staged")
	}
	if err = pm.validateArchiveRecovery(recovery); err != nil {
		return false, pm.rollbackArchive(ctx, recovery, original, wasManaged, true, false, err)
	}
	if err = pm.pluginsRoot.RenameDirectoryNoReplace(candidate, metadata.ID); err != nil {
		return false, pm.rollbackArchive(ctx, recovery, original, wasManaged, true, false, err)
	}
	installSpanPhase(ctx, "candidate_published")
	if recovery.PreviousIdentity != (appstate.FilesystemIdentity{}) {
		if err = pm.moveArchiveState(ctx, recovery, filepath.Join(stage, "previous"), metadata.ID); err != nil {
			return false, pm.rollbackArchive(ctx, recovery, original, wasManaged, true, false, err)
		}
	}
	if err = pm.checkArchiveSource(ctx, verification.registry.Source); err != nil {
		return false, pm.rollbackArchive(ctx, recovery, original, wasManaged, true, true, err)
	}
	if _, err = pm.LoadPlugin(metadata.ID, &LoadPluginOptions{archive: recovery}); err != nil {
		cause := apperror.Wrap(err, apperror.TypePluginLoadFailed, http.StatusInternalServerError, "Failed to load plugin after install")
		if facts, refused := plugintypes.IncompatibilityOf(err); refused && facts.WaitsFor != "" {
			title := "Update not installed"
			if previous == nil {
				title = "Plugin not installed"
			}
			cause = pm.ownerUpdateNeeded(err, facts.WaitsFor, title)
		} else if refused {
			cause = incompatibleInstall(err, facts, previous != nil)
		}
		return false, pm.rollbackArchive(ctx, recovery, original, wasManaged, true, true, cause)
	}
	pm.recordsMu.Lock()
	if record := pm.records[metadata.ID]; record != nil {
		record.InstalledAt = time.Now()
		record.ArchiveProvenance = verification.provenance()
		if channel != "" {
			record.ReleaseChannel = channel
		} else if previous != nil {
			record.ReleaseChannel = previous.ReleaseChannel
		}
	}
	pm.recordsMu.Unlock()
	installSpanPhase(ctx, "candidate_loaded")
	stateWritten, commitErr := pm.commitArchiveInventory(ctx, recovery, families, verification.registry.Source)
	if recovery.committed {
		pm.emitter.Emit(EventInventoryChanged, InventoryChangedPayload{PluginID: metadata.ID})
		pm.emitter.Emit(EventInstallFinished, metadata)
	}
	if commitErr != nil {
		if stateWritten {
			return true, pm.archivePublicationFailure(recovery, commitErr)
		}
		if errors.Is(commitErr, registry.ErrRegistryChanged) {
			return false, pm.rollbackArchive(ctx, recovery, original, wasManaged, true, true, commitErr)
		}
		pm.emitter.Emit(EventStateWriteError, StateWriteErrorPayload{PluginID: metadata.ID, Detail: commitErr.Error()})
		return false, pm.rollbackArchive(ctx, recovery, original, wasManaged, true, true,
			apperror.Internal(commitErr, "Failed to persist plugin state").WithInstance(metadata.ID))
	}
	if err = pm.disposeArchiveStage(recovery); err != nil {
		return true, pm.archivePublicationFailure(recovery, err)
	}
	return true, nil
}
