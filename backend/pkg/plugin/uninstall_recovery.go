package plugin

import (
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/lifecycle"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/internal/appstate"
	sdkstate "github.com/omniviewdev/plugin-sdk/pkg/state"
)

const uninstallRecoveryPrefix = ".uninstall-recovery-"

// stagedPluginDirectory is the plugin itself in the staging of its uninstall.
const stagedPluginDirectory = "plugin"

// A fixed JSON envelope permits advancing one byte through the validated marker
// FD. No pathname replacement can overwrite another owner's recovery record.
const uninstallRecoveryHeader = "{\"cleanupStarted\":0,\"record\":"
const uninstallCleanupOffset = len("{\"cleanupStarted\":")

type uninstallRecovery struct {
	Version         int                         `json:"version"`
	ProfileRoot     string                      `json:"profileRoot"`
	ProfileIdentity appstate.FilesystemIdentity `json:"profileIdentity"`
	PluginsIdentity appstate.FilesystemIdentity `json:"pluginsIdentity"`
	Plugin          recoveryPluginState         `json:"plugin"`
	Stage           string                      `json:"stage"`
	StageIdentity   appstate.FilesystemIdentity `json:"stageIdentity"`
	OwnedIdentity   appstate.FilesystemIdentity `json:"ownedIdentity"`
	markerIdentity  appstate.FilesystemIdentity
	// foreign says that the marker was written over other directories than this host's: nothing is finished from it by itself.
	foreign        bool
	cleanupStarted bool
}

func uninstallRecoveryName(id string) string {
	return uninstallRecoveryPrefix + id + ".json"
}

func readUninstallRecoveryHeader(file *os.File) (bool, error) {
	var header [len(uninstallRecoveryHeader)]byte
	if _, err := file.ReadAt(header[:], 0); err != nil {
		return false, err
	}
	phase := header[uninstallCleanupOffset]
	if phase != '0' && phase != '1' {
		return false, errors.New("invalid uninstall disposal phase")
	}
	header[uninstallCleanupOffset] = '0'
	if string(header[:]) != uninstallRecoveryHeader {
		return false, errors.New("invalid uninstall recovery envelope")
	}
	return phase == '1', nil
}

func (pm *pluginManager) readUninstallRecovery(id string) (*uninstallRecovery, error) {
	if err := sdkstate.ValidateComponent(id); err != nil {
		return nil, err
	}
	file, identity, err := pm.stateRoot.OpenPrivateFile(uninstallRecoveryName(id), os.O_RDONLY)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || info.Size() > recoveryMarkerSizeLimit {
		return nil, errors.Join(err, errors.New("uninstall recovery exceeds its size limit"))
	}
	started, err := readUninstallRecoveryHeader(file)
	if err != nil {
		return nil, err
	}
	var envelope struct {
		CleanupStarted uint8              `json:"cleanupStarted"`
		Record         *uninstallRecovery `json:"record"`
	}
	if err = jsonv2.UnmarshalRead(io.LimitReader(file, recoveryMarkerSizeLimit), &envelope, storedJournal); err != nil {
		return nil, fmt.Errorf("invalid uninstall recovery for %s: %w", id, err)
	}
	recovery := envelope.Record
	if recovery == nil || envelope.CleanupStarted > 1 || started != (envelope.CleanupStarted == 1) {
		return nil, errors.New("uninstall recovery disposal phase changed or is invalid")
	}
	recovery.cleanupStarted = started
	if recovery.Version != 1 || recovery.Plugin.ID != id || recovery.Plugin.Metadata.ID != id ||
		filepath.Base(recovery.Stage) != recovery.Stage || !stagedFor(recovery.Stage, ".uninstall-", id) ||
		recovery.OwnedIdentity.IsZero() || recovery.StageIdentity.IsZero() {
		return nil, errors.New("uninstall recovery ownership does not match this plugin")
	}
	here, err := pm.recordedHere(recovery.ProfileRoot, &recovery.ProfileIdentity, &recovery.PluginsIdentity, &recovery.StageIdentity, &recovery.OwnedIdentity)
	if err != nil {
		return nil, err
	}
	recovery.foreign = !here
	recovery.markerIdentity = identity
	return recovery, nil
}

func syncUninstallDirectory(root *appstate.ScopedRoot, name string) error {
	// Windows has no portable directory fsync. Its recovery marker is flushed
	// as a regular file before any synchronous, handle-relative native rename.
	if runtime.GOOS == "windows" {
		return nil
	}
	file, err := root.OpenFile(name, os.O_RDONLY, 0)
	if err != nil {
		return err
	}
	defer file.Close()
	return file.Sync()
}

func (pm *pluginManager) prepareUninstallRecovery(id string, record *plugintypes.PluginRecord) (*uninstallRecovery, error) {
	recovery, err := pm.readUninstallRecovery(id)
	var foreign *uninstallRecovery
	if err == nil && recovery != nil && recovery.foreign {
		// The person asks again. The new marker takes the old one's place in one step: something says that the uninstall is owed all along.
		foreign, recovery = recovery, nil
	}
	if err != nil || recovery != nil {
		return recovery, err
	}
	owned, err := pm.pluginsRoot.DirectoryIdentity(id)
	if os.IsNotExist(err) && foreign != nil {
		return pm.takeOverForeignUninstall(foreign, record)
	}
	if os.IsNotExist(err) {
		return nil, nil // Failed inventory may have no installation to stage.
	}
	if err != nil {
		return nil, err
	}
	if foreign != nil {
		// What the other copy had staged is moved out of the way, and this uninstall starts over what is here.
		aside := &setAside{pm: pm, id: id, directory: ""}
		if err = aside.move(foreign.Stage, "transaction"); err != nil {
			return nil, err
		}
	}
	stage, err := pm.pluginsRoot.MkdirTemp(".uninstall-" + id + "-")
	if err != nil {
		return nil, err
	}
	return pm.publishUninstallRecovery(record, stage, owned, false)
}

// takeOverForeignUninstall is the uninstall a person asks for over another copy's marker, with nothing in the plugin's place. What that copy had staged is this uninstall's to dispose of, so the new marker names
// it and says that disposal has begun: a start after a cut finishes it, and erases what is owed.
func (pm *pluginManager) takeOverForeignUninstall(foreign *uninstallRecovery, record *plugintypes.PluginRecord) (*uninstallRecovery, error) {
	stage, err := pm.takenOverStaging(foreign.Plugin.ID, foreign.Stage)
	if err != nil {
		return nil, err
	}
	owned, err := pm.identityOf(filepath.Join(stage, stagedPluginDirectory))
	if err != nil {
		return nil, err
	}
	if owned.IsZero() {
		owned = foreign.OwnedIdentity // Nothing is staged, and this names nothing here.
	}
	return pm.publishUninstallRecovery(record, stage, owned, true)
}

// takenOverStaging is the staging the uninstall of id goes on with: the other copy's, holding the plugin and nothing else, or one of its own where that one is not a staging. What is not the plugin is kept.
func (pm *pluginManager) takenOverStaging(id, stage string) (string, error) {
	aside := &setAside{pm: pm, id: id, directory: ""}
	info, err := pm.pluginsRoot.Lstat(stage)
	if err != nil && !os.IsNotExist(err) {
		return "", err
	}
	if err != nil || !info.IsDir() || (runtime.GOOS != goosWindows && info.Mode().Perm()&0077 != 0) {
		if err = aside.move(stage, "transaction"); err != nil {
			return "", err
		}
		return pm.pluginsRoot.MkdirTemp(".uninstall-" + id + "-")
	}
	entries, err := pm.pluginsRoot.ReadDir(stage)
	if err != nil {
		return "", err
	}
	for _, entry := range entries {
		if entry.Name() == stagedPluginDirectory && entry.IsDir() {
			continue
		}
		if err = aside.move(filepath.Join(stage, entry.Name()), entry.Name()); err != nil {
			return "", err
		}
	}
	return stage, nil
}

// publishUninstallRecovery puts the marker of an uninstall in its place, whole or not at all.
func (pm *pluginManager) publishUninstallRecovery(record *plugintypes.PluginRecord, stage string, owned appstate.FilesystemIdentity, cleanupStarted bool) (*uninstallRecovery, error) {
	id := record.ID
	directory := pm.pluginsRoot.ResolvePath(stage)
	profile, err := filepath.EvalSymlinks(pm.stateRoot.ResolvePath(""))
	if err != nil {
		return nil, err
	}
	profileIdentity, err := pm.stateRoot.DirectoryIdentity(".")
	if err != nil {
		return nil, err
	}
	pluginsIdentity, err := pm.pluginsRoot.DirectoryIdentity(".")
	if err != nil {
		return nil, err
	}
	stageIdentity, err := pm.pluginsRoot.DirectoryIdentity(stage)
	if err != nil {
		return nil, fmt.Errorf("uninstall staging retained at %s: %w", directory, err)
	}
	state := record.ToStateRecord()
	state.Phase = lifecycle.PhaseStopped
	// Only what is written: what a read finds out of the marker is left empty.
	var written uninstallRecovery
	written.Version, written.ProfileRoot, written.ProfileIdentity, written.PluginsIdentity = 1, profile, profileIdentity, pluginsIdentity
	written.Plugin = recoveryPluginState{PluginStateRecord: state, LastLoadAt: time.Time{}}
	written.Stage, written.StageIdentity, written.OwnedIdentity = stage, stageIdentity, owned
	encoded, err := json.Marshal(&written)
	if err != nil {
		return nil, err
	}
	data := append(append([]byte(uninstallRecoveryHeader), encoded...), "}\n"...)
	if cleanupStarted {
		data[uninstallCleanupOffset] = '1'
	}
	name := uninstallRecoveryName(id)
	file, err := pm.stateRoot.OpenFile(name+unpublished, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, recoveryMarkerPerm)
	if err != nil {
		return nil, fmt.Errorf("uninstall staging retained at %s: %w", directory, err)
	}
	_, writeErr := file.Write(data)
	if writeErr == nil {
		writeErr = file.Sync()
	}
	// Closed before it is renamed: Windows moves no file that is open.
	if err = errors.Join(writeErr, file.Close()); err == nil {
		err = pm.stateRoot.Rename(name+unpublished, name)
	}
	if err != nil {
		return nil, fmt.Errorf("uninstall staging retained at %s: %w", directory, err)
	}
	if err = errors.Join(syncUninstallDirectory(pm.stateRoot, "."), syncUninstallDirectory(pm.pluginsRoot, stage), syncUninstallDirectory(pm.pluginsRoot, ".")); err != nil {
		return nil, err
	}
	return pm.readUninstallRecovery(id)
}

// locateUninstallRecovery never establishes ownership from a newly observed
// canonical directory. Every existing object must match the pre-unload proof.
func (pm *pluginManager) locateUninstallRecovery(recovery *uninstallRecovery) (canonical, staged bool, err error) {
	if recovery == nil {
		return false, false, nil
	}
	id := recovery.Plugin.ID
	identity, statErr := pm.pluginsRoot.DirectoryIdentity(id)
	if statErr == nil {
		if recovery.cleanupStarted {
			return false, false, errors.New("canonical entry appeared after uninstall disposal began")
		}
		if !identity.Same(recovery.OwnedIdentity) {
			return false, false, errors.New("canonical plugin directory is a foreign replacement")
		}
		canonical = true
	} else if !os.IsNotExist(statErr) {
		return false, false, statErr
	}
	stageIdentity, statErr := pm.pluginsRoot.DirectoryIdentity(recovery.Stage)
	if os.IsNotExist(statErr) {
		if canonical {
			return false, false, errors.New("owned uninstall staging directory disappeared")
		}
		return false, false, nil // Cleanup may have completed before marker removal.
	}
	if statErr != nil || !stageIdentity.Same(recovery.StageIdentity) {
		return false, false, errors.Join(statErr, errors.New("uninstall staging directory identity changed"))
	}
	info, statErr := pm.pluginsRoot.Stat(recovery.Stage)
	if statErr != nil || (runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0) {
		return false, false, errors.Join(statErr, errors.New("uninstall staging directory is not private"))
	}
	entries, statErr := pm.pluginsRoot.ReadDir(recovery.Stage)
	if statErr != nil {
		return false, false, statErr
	}
	for _, entry := range entries {
		if entry.Name() != stagedPluginDirectory {
			return false, false, errors.New("uninstall staging contains an unowned entry")
		}
		identity, statErr = pm.pluginsRoot.DirectoryIdentity(filepath.Join(recovery.Stage, stagedPluginDirectory))
		if statErr != nil || !identity.Same(recovery.OwnedIdentity) {
			return false, false, errors.Join(statErr, errors.New("staged plugin directory identity changed"))
		}
		staged = true
	}
	if canonical && staged {
		return false, false, errors.New("plugin ownership proof appears at multiple paths")
	}
	return canonical, staged, nil
}

func (pm *pluginManager) beginUninstallDisposal(recovery *uninstallRecovery) (err error) {
	file, identity, err := pm.stateRoot.OpenPrivateFile(uninstallRecoveryName(recovery.Plugin.ID), os.O_RDWR)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	if identity != recovery.markerIdentity {
		return errors.New("uninstall recovery marker was replaced before disposal")
	}
	started, err := readUninstallRecoveryHeader(file)
	if err != nil {
		return err
	}
	// Be conservative even if the write or Sync fails: no partial tree may be
	// restored once this process has attempted to publish disposal intent.
	recovery.cleanupStarted = true
	if !started {
		phase := [1]byte{'1'}
		if written, writeErr := file.WriteAt(phase[:], int64(uninstallCleanupOffset)); writeErr != nil || written != len(phase) {
			return errors.Join(writeErr, io.ErrShortWrite)
		}
	}
	// Re-sync a resumed phase too; an earlier Sync failure never permits delete.
	return file.Sync()
}

// removeUninstallRecovery disposes of the staged installation and removes the
// recovery marker. finish runs in between: once disposal is irrevocable and
// published, and before the marker, the only record of what the uninstall still
// owes, is removed. An error from finish keeps the marker, so the uninstall is
// retried, also after a restart, until finish succeeds. Without a recovery there
// is no installation to dispose of, and finish runs directly.
func (pm *pluginManager) removeUninstallRecovery(recovery *uninstallRecovery, finish func() error) error {
	if recovery == nil {
		return finish()
	}
	canonical, staged, err := pm.locateUninstallRecovery(recovery)
	if err != nil {
		return err
	}
	if canonical {
		return errors.New("cannot finalize uninstall while the original installation remains canonical")
	}
	if err = pm.beginUninstallDisposal(recovery); err != nil {
		return err
	}
	if _, staged, err = pm.locateUninstallRecovery(recovery); err != nil {
		return err
	}
	if staged {
		if err = pm.pluginsRoot.RemoveAll(recovery.Stage); err != nil {
			return err
		}
	} else if _, err = pm.pluginsRoot.Stat(recovery.Stage); err == nil {
		if err = pm.pluginsRoot.Remove(recovery.Stage); err != nil {
			return err
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	if _, _, err = pm.locateUninstallRecovery(recovery); err != nil {
		return err
	}
	file, identity, err := pm.stateRoot.OpenPrivateFile(uninstallRecoveryName(recovery.Plugin.ID), os.O_RDONLY)
	if err != nil {
		return err
	}
	file.Close()
	if identity != recovery.markerIdentity {
		return errors.New("uninstall recovery marker was replaced")
	}
	if err = finish(); err != nil {
		return err
	}
	if err = pm.stateRoot.Remove(uninstallRecoveryName(recovery.Plugin.ID)); err != nil {
		return err
	}
	return nil
}

func (pm *pluginManager) guardUninstallRecovery(id string) error {
	recovery, err := pm.readUninstallRecovery(id)
	if err != nil {
		return apperror.Internal(err, "Invalid pending plugin uninstall").WithInstance(id)
	}
	if recovery != nil {
		if _, builtin := pm.builtin(id); builtin {
			return apperror.Internal(fmt.Errorf("built-in ownership blocks uninstall; remove or relocate external recovery explicitly; marker at %s; owned recovery files at %s",
				pm.stateRoot.ResolvePath(uninstallRecoveryName(id)), pm.pluginsRoot.ResolvePath(recovery.Stage)),
				"Plugin uninstall requires recovery").WithInstance(id)
		}
		return apperror.Internal(fmt.Errorf("complete the pending uninstall; owned recovery files remain at %s", pm.pluginsRoot.ResolvePath(recovery.Stage)),
			"Plugin uninstall requires recovery").WithInstance(id)
	}
	return nil
}

// restoreUninstallRecoveries is the pass over the pending uninstall markers that
// runs when the host starts, before any plugin loads. A marker whose disposal had
// begun is an uninstall that already passed its point of no return, with the
// plugin's credentials still owed an erase: the pass finishes it without waiting
// for the user, within a time budget for the whole pass. The budget ends what an
// erase waits for as well: it is the deadline of the context the erase is given.
// The erasures that earlier uninstalls left owed (see CredentialRecords) are settled
// first, under the same budget: what the budget does not reach stays owed.
// Every other marker, and every one that could not be finished, becomes a failed
// plugin record that blocks the ID (see restoreUninstallRecovery).
func (pm *pluginManager) restoreUninstallRecoveries() (map[string]bool, error) {
	entries, err := pm.stateRoot.ReadDir(".")
	if err != nil {
		return nil, err
	}
	blocked := make(map[string]bool)
	deadline := time.Now().Add(pm.startupUninstallBudget())
	ctx, cancel := context.WithDeadline(pm.installBaseContext(), deadline)
	defer cancel()
	pm.settleOwedAtStart(ctx)
	for _, entry := range entries {
		if !strings.HasPrefix(entry.Name(), uninstallRecoveryPrefix) || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		id := strings.TrimSuffix(strings.TrimPrefix(entry.Name(), uninstallRecoveryPrefix), ".json")
		var stage string
		stage, err = pm.restoreUninstallRecovery(ctx, id, time.Now().Before(deadline))
		if err != nil {
			if quarantineErr := pm.quarantineBadRecoveryMarker(entry.Name(), id, err); quarantineErr != nil {
				return nil, errors.Join(err, quarantineErr)
			}
			blocked[id] = true
			continue
		}
		blocked[id] = true
		if stage != "" {
			blocked[stage] = true
		}
	}
	return blocked, nil
}

func (pm *pluginManager) restoreUninstallRecovery(ctx context.Context, id string, mayFinish bool) (string, error) {
	lock := pm.pluginOpsLock(id)
	lock.Lock()
	defer lock.Unlock()

	_, builtin := pm.builtin(id)
	recovery, err := pm.readUninstallRecovery(id)
	if err != nil || recovery == nil {
		err = errors.Join(err, fmt.Errorf("cannot validate pending uninstall for %s", id))
		if !builtin {
			return "", err
		}
	}

	stage := ""
	detail := fmt.Sprintf("pending uninstall; recovery marker at %s", pm.stateRoot.ResolvePath(uninstallRecoveryName(id)))
	if recovery != nil {
		stage = recovery.Stage
		detail = fmt.Sprintf("pending uninstall; owned recovery files at %s", pm.pluginsRoot.ResolvePath(stage))
		if recovery.foreign {
			err = errForeignRecovery
		} else {
			_, _, err = pm.locateUninstallRecovery(recovery)
		}
	}
	if err != nil {
		detail += ": " + err.Error()
	}
	if builtin {
		// Discovery owns this record. External recovery metadata must never
		// replace the trusted catalog descriptor or its user preference.
		detail += fmt.Sprintf("; built-in ownership blocks uninstall; remove or relocate external recovery explicitly; marker at %s",
			pm.stateRoot.ResolvePath(uninstallRecoveryName(id)))
		pm.recordsMu.RLock()
		record := *pm.records[id]
		pm.recordsMu.RUnlock()
		if record.LastError != "" {
			detail = record.LastError + "; " + detail
		}
		record.Phase, record.LastError = lifecycle.PhaseFailed, detail
		record.StateMachine.ForcePhase(record.Phase, detail)
		pm.recordsMu.Lock()
		pm.records[id] = &record
		pm.recordsMu.Unlock()
		return stage, nil
	}

	// Disposal began, so this uninstall is irrevocable and the plugin's credentials
	// are owed an erase. Finish it now, without anyone pressing a button: a retry that
	// needs the user would leave credentials on disk after a crash or a failed erase.
	// A failure leaves the plugin failed, with the class of the cause as its last
	// error, and is retried at the next start and by uninstalling the plugin again.
	// Ownership that is not intact (err != nil above) is never acted on.
	if mayFinish && err == nil && recovery.cleanupStarted {
		finishErr := pm.finishPendingUninstall(ctx, recovery)
		if finishErr == nil {
			return stage, nil
		}
		detail = "pending uninstall; " + finishErr.Error()
	}

	state := &recovery.Plugin.PluginStateRecord
	record := plugintypes.NewPluginRecord(id, state.Metadata, lifecycle.PhaseFailed)
	record.Enabled, record.DevMode, record.DevPath = state.Enabled, state.DevMode, state.DevPath
	record.ErrorCount, record.InstalledAt = state.ErrorCount, state.InstalledAt
	record.ReleaseChannel = state.ReleaseChannel
	record.ArchiveProvenance = state.ArchiveProvenance
	record.LastError = detail
	pm.recordsMu.Lock()
	pm.records[id] = record
	pm.recordsMu.Unlock()
	return stage, nil
}

// defaultStartupUninstallBudget bounds the time a host start spends finishing
// pending uninstalls, so that a store that does not answer cannot hold up the start:
// when it is spent, the remaining markers are left for the next start.
const defaultStartupUninstallBudget = 30 * time.Second

func (pm *pluginManager) startupUninstallBudget() time.Duration {
	if pm.startupEraseBudget != 0 {
		return pm.startupEraseBudget
	}
	return defaultStartupUninstallBudget
}
