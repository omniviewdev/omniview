package plugin

import (
	"crypto/sha256"
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/lifecycle"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	"github.com/omniviewdev/omniview/internal/appstate"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	sdkstate "github.com/omniviewdev/plugin-sdk/pkg/state"
)

const archiveRecoveryPrefix = ".archive-recovery-"

// Only this byte may change in an existing marker: its phase. Publish and sync it through
// the validated marker FD before anything that the new phase allows to be disposed of.
const archiveRecoveryHeader = "{\"committed\":0,\"record\":"
const archivePhaseOffset = len("{\"committed\":")

// The phases of a marker: the installation did not commit; it did; a person chose to remove the plugin, which nothing but that removal ends.
const (
	archiveUncommitted = '0'
	archiveCommitted   = '1'
	archiveRemoving    = '2'
)

// unpublished ends the name of a marker that is being written. A marker is put in its place whole, or not at all.
const unpublished = ".tmp"

const recoveryMarkerPerm = 0o600

// archiveRecovery captures ownership before any installation is moved. Reading
// it never establishes ownership from a newly observed canonical or child path.
// Directory moves and disposal belong exclusively to the transaction caller.
type archiveRecovery struct {
	Version           int                         `json:"version"`
	ProfileRoot       string                      `json:"profileRoot"`
	ProfileIdentity   appstate.FilesystemIdentity `json:"profileIdentity"`
	PluginsIdentity   appstate.FilesystemIdentity `json:"pluginsIdentity"`
	StageIdentity     appstate.FilesystemIdentity `json:"stageIdentity"`
	PreviousIdentity  appstate.FilesystemIdentity `json:"previousIdentity"`
	CandidateIdentity appstate.FilesystemIdentity `json:"candidateIdentity"`
	ID                string                      `json:"id"`
	Stage             string                      `json:"stage"`
	Previous          *recoveryPluginState        `json:"previous"`
	Candidate         config.PluginMeta           `json:"candidate"`
	markerIdentity    appstate.FilesystemIdentity
	recordDigest      [sha256.Size]byte // Immutable wire record, before any disk-format migration.
	committed         bool
	removing          bool
	// foreign says that the marker was written over other directories than this host's: a home that was copied. It moves nothing by itself.
	foreign bool
}

var errForeignRecovery = errors.New("this installation was recorded in another copy of Omniview's folder")

// homeIdentity is what a marker records of the home that it is written in.
type homeIdentity struct {
	root             string
	profile, plugins appstate.FilesystemIdentity
}

func (uc *unfinishedChanges) thisHome() (homeIdentity, error) {
	var home homeIdentity
	var err error
	if home.root, err = filepath.EvalSymlinks(uc.stateRoot.ResolvePath("")); err != nil {
		return home, err
	}
	if home.profile, err = uc.stateRoot.DirectoryIdentity("."); err != nil {
		return home, err
	}
	home.plugins, err = uc.pluginsRoot.DirectoryIdentity(".")
	return home, err
}

// recordedHere says whether a marker was written over this host's own directories. Where it was, what it recorded is given the volume numbers of
// today: a filesystem may be numbered otherwise after a reboot (macOS numbers a volume as it mounts it), while the number of a file in it stays.
// owned are the identities of what is under the plugins directory.
func (uc *unfinishedChanges) recordedHere(root string, profileIdentity, pluginsIdentity *appstate.FilesystemIdentity, owned ...*appstate.FilesystemIdentity) (bool, error) {
	home, err := uc.thisHome()
	if err != nil {
		return false, err
	}
	if root != home.root || profileIdentity.File != home.profile.File || pluginsIdentity.File != home.plugins.File {
		return false, nil
	}
	profileThen, pluginsThen := *profileIdentity, *pluginsIdentity
	profileThen.Volume, pluginsThen.Volume = home.profile.Volume, home.plugins.Volume
	if !profileThen.Same(home.profile) || !pluginsThen.Same(home.plugins) {
		return false, nil
	}
	for _, identity := range owned {
		if !identity.IsZero() && identity.Volume == pluginsIdentity.Volume {
			identity.Volume = home.plugins.Volume
		}
	}
	*profileIdentity, *pluginsIdentity = home.profile, home.plugins
	return true, nil
}

func archiveRecoveryName(id string) string {
	return archiveRecoveryPrefix + id + ".json"
}

func readArchiveRecoveryHeader(file *os.File) (byte, error) {
	var header [len(archiveRecoveryHeader)]byte
	if _, err := file.ReadAt(header[:], 0); err != nil {
		return 0, err
	}
	phase := header[archivePhaseOffset]
	if phase < archiveUncommitted || phase > archiveRemoving {
		return 0, errors.New("invalid archive recovery commit phase")
	}
	header[archivePhaseOffset] = archiveUncommitted
	if string(header[:]) != archiveRecoveryHeader {
		return 0, errors.New("invalid archive recovery envelope")
	}
	return phase, nil
}

// writeArchivePhase makes the marker's phase durable.
func writeArchivePhase(file *os.File, phase byte) error {
	if written, err := file.WriteAt([]byte{phase}, int64(archivePhaseOffset)); err != nil || written != 1 {
		return errors.Join(err, io.ErrShortWrite)
	}
	return file.Sync()
}

func (uc *unfinishedChanges) validateArchiveRecoveryRecord(recovery *archiveRecovery, id string) error {
	if recovery == nil {
		return errors.New("missing archive recovery record")
	}
	if err := sdkstate.ValidateComponent(id); err != nil {
		return err
	}
	if recovery.Version != 1 || recovery.ID != id || recovery.Candidate.ID != id ||
		filepath.Base(recovery.Stage) != recovery.Stage ||
		!stagedFor(recovery.Stage, archiveStagePrefix, id) ||
		recovery.StageIdentity == (appstate.FilesystemIdentity{}) || recovery.CandidateIdentity == (appstate.FilesystemIdentity{}) ||
		recovery.StageIdentity == recovery.CandidateIdentity || recovery.PreviousIdentity == recovery.CandidateIdentity ||
		(recovery.PreviousIdentity != (appstate.FilesystemIdentity{}) && recovery.StageIdentity == recovery.PreviousIdentity) {
		return errors.New("archive recovery ownership does not match this plugin")
	}
	if recovery.Previous == nil {
		if recovery.PreviousIdentity != (appstate.FilesystemIdentity{}) {
			return errors.New("archive recovery has an original directory without previous inventory")
		}
	} else if recovery.Previous.ID != id || recovery.Previous.Metadata.ID != id {
		return errors.New("archive recovery previous inventory does not match this plugin")
	}
	here, err := uc.recordedHere(recovery.ProfileRoot, &recovery.ProfileIdentity, &recovery.PluginsIdentity,
		&recovery.StageIdentity, &recovery.PreviousIdentity, &recovery.CandidateIdentity)
	if err != nil {
		return err
	}
	recovery.foreign = !here
	// A renamed held root must not validate a different object now occupying its
	// diagnostic pathname. All operations below still use the held capabilities.
	for _, root := range []*appstate.ScopedRoot{uc.stateRoot, uc.pluginsRoot} {
		held, statErr := root.Stat(".")
		if statErr != nil {
			return statErr
		}
		current, statErr := os.Stat(root.ResolvePath(""))
		if statErr != nil || !os.SameFile(held, current) {
			return errors.Join(statErr, errors.New("archive recovery root pathname no longer names its captured scope"))
		}
	}
	return nil
}

func (uc *unfinishedChanges) decodeArchiveRecovery(id string, file *os.File, identity appstate.FilesystemIdentity) (*archiveRecovery, error) {
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if info.Size() > recoveryMarkerSizeLimit || (runtime.GOOS != goosWindows && info.Mode().Perm() != recoveryMarkerPerm) {
		return nil, errors.New("archive recovery marker is not a bounded 0600 file")
	}
	phase, err := readArchiveRecoveryHeader(file)
	if err != nil {
		return nil, err
	}
	var envelope struct {
		Committed uint8          `json:"committed"`
		Record    jsontext.Value `json:"record"`
	}
	if err = jsonv2.UnmarshalRead(io.NewSectionReader(file, 0, recoveryMarkerSizeLimit), &envelope, jsonv2.RejectUnknownMembers(true)); err != nil {
		return nil, fmt.Errorf("invalid archive recovery for %s: %w", id, err)
	}
	if envelope.Record.Kind() != jsontext.KindBeginObject || phase != archiveUncommitted+envelope.Committed {
		return nil, errors.New("archive recovery commit phase changed or is invalid")
	}
	recovery := new(archiveRecovery)
	if err = jsonv2.Unmarshal(envelope.Record, recovery, storedJournal); err != nil {
		return nil, fmt.Errorf("invalid archive recovery for %s: %w", id, err)
	}
	recovery.recordDigest = sha256.Sum256(envelope.Record)
	recovery.markerIdentity, recovery.committed, recovery.removing = identity, phase == archiveCommitted, phase == archiveRemoving
	if err = uc.validateArchiveRecoveryRecord(recovery, id); err != nil {
		return nil, err
	}
	return recovery, nil
}

// readArchiveRecovery validates the immutable proof, not the current layout.
// A valid proof with a foreign directory must still produce blocked inventory.
func (uc *unfinishedChanges) readArchiveRecovery(id string) (*archiveRecovery, error) {
	if err := sdkstate.ValidateComponent(id); err != nil {
		return nil, err
	}
	file, identity, err := uc.stateRoot.OpenPrivateFile(archiveRecoveryName(id), os.O_RDONLY)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return uc.decodeArchiveRecovery(id, file, identity)
}

// firstInstall says that the transaction is the installation of an ID that is not installed: the manager held no record of the
// plugin when it began, which is what no Previous says, and prepareArchiveRecovery refuses a canonical directory that has no
// record. It is the one test of whether an ID owns credential records of its own, and the start of an installation, its rollback
// and the start of the host all use it, so that a plugin that is installed, whatever its phase, is never treated as one that is
// not. An update has the record it goes back to.
func (r *archiveRecovery) firstInstall() bool { return r.Previous == nil }

func (pm *pluginManager) prepareArchiveRecovery(id, stage string, previous *plugintypes.PluginStateRecord, candidate config.PluginMeta) (result *archiveRecovery, err error) {
	if err := sdkstate.ValidateComponent(id); err != nil {
		return nil, err
	}
	if err := pm.guardArchiveRecovery(id); err != nil {
		return nil, err
	}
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
		return nil, err
	}
	candidateIdentity, err := pm.pluginsRoot.DirectoryIdentity(filepath.Join(stage, "candidate"))
	if err != nil {
		return nil, err
	}
	previousIdentity, err := pm.pluginsRoot.DirectoryIdentity(id)
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	if previous == nil && err == nil {
		return nil, errors.New("refusing to adopt an existing canonical plugin without previous inventory")
	}
	var snapshot *recoveryPluginState
	if previous != nil {
		snapshot = &recoveryPluginState{PluginStateRecord: *previous, LastLoadAt: time.Time{}}
	}
	recovery := &archiveRecovery{Version: 1, ProfileRoot: profile, ProfileIdentity: profileIdentity,
		PluginsIdentity: pluginsIdentity, StageIdentity: stageIdentity, PreviousIdentity: previousIdentity,
		CandidateIdentity: candidateIdentity, ID: id, Stage: stage, Previous: snapshot, Candidate: candidate}
	if err = pm.validateArchiveRecoveryRecord(recovery, id); err != nil {
		return nil, err
	}
	if err = pm.validateArchiveRecoveryDirectories(recovery); err != nil {
		return nil, err
	}
	if _, err = pm.pluginsRoot.DirectoryIdentity(filepath.Join(stage, "previous")); !os.IsNotExist(err) {
		return nil, errors.Join(err, errors.New("archive staging already contains a previous installation"))
	}
	recordJSON, err := json.Marshal(recovery)
	if err != nil {
		return nil, err
	}
	// The caller holds the plugin's lifecycle lock and found no marker (guardArchiveRecovery): the rename replaces none.
	createdInfo, err := pm.publishMarker(archiveRecoveryName(id), archiveMarker(recordJSON, archiveUncommitted))
	if err != nil {
		return nil, fmt.Errorf("publish the archive recovery marker: %w", err)
	}
	if err = errors.Join(syncUninstallDirectory(pm.pluginsRoot, stage), syncUninstallDirectory(pm.pluginsRoot, ".")); err != nil {
		return nil, err
	}
	marker, identity, err := pm.stateRoot.OpenPrivateFile(archiveRecoveryName(id), os.O_RDONLY)
	if err != nil {
		return nil, err
	}
	defer marker.Close()
	currentInfo, err := marker.Stat()
	if err != nil || !os.SameFile(createdInfo, currentInfo) {
		return nil, errors.Join(err, errors.New("archive recovery marker was replaced during preparation"))
	}
	prepared, err := pm.decodeArchiveRecovery(id, marker, identity)
	if err != nil {
		return nil, err
	}
	if prepared.committed || prepared.recordDigest != sha256.Sum256(recordJSON) {
		return nil, errors.New("archive recovery immutable record changed during preparation")
	}
	if err = pm.validateArchiveRecoveryDirectories(prepared); err != nil {
		return nil, err
	}
	return prepared, nil
}

// archiveMarker is the marker of record in a phase.
func archiveMarker(record []byte, phase byte) []byte {
	data := append(append([]byte(archiveRecoveryHeader), record...), "}\n"...)
	data[archivePhaseOffset] = phase
	return data
}

// publishMarker puts a recovery marker in its place, whole or not at all, and answers the file that it wrote.
func (pm *pluginManager) publishMarker(name string, data []byte) (os.FileInfo, error) {
	writing := name + unpublished
	file, err := pm.stateRoot.OpenFile(writing, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, recoveryMarkerPerm)
	if err != nil {
		return nil, err
	}
	created, err := file.Stat()
	if err == nil {
		_, err = file.Write(data)
	}
	if err == nil {
		err = file.Sync()
	}
	// Closed before it is renamed: Windows moves no file that is open.
	if err = errors.Join(err, file.Close()); err == nil {
		err = pm.stateRoot.Rename(writing, name)
	}
	if err != nil {
		return nil, errors.Join(err, pm.stateRoot.Remove(writing))
	}
	// Reuse the existing platform-specific directory-fsync convention.
	return created, syncUninstallDirectory(pm.stateRoot, ".")
}

//nolint:gocognit // One check of each directory that the marker names; split, no reader would see that all are checked.
func (uc *unfinishedChanges) validateArchiveRecoveryDirectories(recovery *archiveRecovery) error {
	canonical, err := uc.pluginsRoot.DirectoryIdentity(recovery.ID)
	if err == nil {
		if canonical.Same(recovery.PreviousIdentity) && !recovery.PreviousIdentity.IsZero() {
			if recovery.committed {
				return errors.New("previous installation appeared canonical after archive commit; its bytes may be partially disposed")
			}
		} else if !canonical.Same(recovery.CandidateIdentity) {
			return errors.New("canonical plugin directory is a foreign replacement")
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	stageIdentity, err := uc.pluginsRoot.DirectoryIdentity(recovery.Stage)
	if os.IsNotExist(err) {
		return nil // The caller may have finished disposing of its private stage.
	}
	if err != nil || !stageIdentity.Same(recovery.StageIdentity) {
		return errors.Join(err, errors.New("archive staging directory identity changed"))
	}
	info, err := uc.pluginsRoot.Stat(recovery.Stage)
	if err != nil {
		return err
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0700 {
		return errors.New("archive staging directory is not 0700")
	}
	entries, err := uc.pluginsRoot.ReadDir(recovery.Stage)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		var expected appstate.FilesystemIdentity
		switch entry.Name() {
		case "candidate":
			expected = recovery.CandidateIdentity
		case "previous":
			expected = recovery.PreviousIdentity
		default:
			return errors.New("archive staging contains an unowned entry")
		}
		identity, statErr := uc.pluginsRoot.DirectoryIdentity(filepath.Join(recovery.Stage, entry.Name()))
		if statErr != nil || expected.IsZero() || !identity.Same(expected) {
			return errors.Join(statErr, fmt.Errorf("staged archive %s directory identity changed", entry.Name()))
		}
		if canonical == identity {
			return errors.New("archive ownership proof appears at multiple paths")
		}
	}
	return nil
}

// openArchiveRecovery validates the full immutable record through the same FD
// subsequently used to advance the commit byte. Replacing or rewriting a marker
// never grants the caller authority over a different record.
func (uc *unfinishedChanges) openArchiveRecovery(recovery *archiveRecovery, flag int) (*os.File, error) {
	if recovery == nil {
		return nil, errors.New("missing archive recovery")
	}
	if err := sdkstate.ValidateComponent(recovery.ID); err != nil {
		return nil, err
	}
	file, identity, err := uc.stateRoot.OpenPrivateFile(archiveRecoveryName(recovery.ID), flag)
	if err != nil {
		return nil, err
	}
	if identity != recovery.markerIdentity {
		file.Close()
		return nil, errors.New("archive recovery marker was replaced")
	}
	current, err := uc.decodeArchiveRecovery(recovery.ID, file, identity)
	if err == nil && !reflect.DeepEqual(current, recovery) {
		err = errors.New("archive recovery record or commit phase changed")
	}
	if err != nil {
		file.Close()
		return nil, err
	}
	return file, nil
}

func (uc *unfinishedChanges) validateArchiveRecovery(recovery *archiveRecovery) error {
	if recovery != nil && recovery.foreign {
		return errForeignRecovery
	}
	file, err := uc.openArchiveRecovery(recovery, os.O_RDONLY)
	if err != nil {
		return err
	}
	return errors.Join(uc.validateArchiveRecoveryDirectories(recovery), file.Close())
}

func (pm *pluginManager) markArchiveCommitted(recovery *archiveRecovery) (err error) {
	file, err := pm.openArchiveRecovery(recovery, os.O_RDWR)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	if err = pm.validateArchiveRecoveryDirectories(recovery); err != nil {
		return err
	}
	canonical, err := pm.pluginsRoot.DirectoryIdentity(recovery.ID)
	if err != nil || !canonical.Same(recovery.CandidateIdentity) {
		return errors.Join(err, errors.New("cannot commit archive without its captured candidate canonical"))
	}
	// A marker that says so already is synced again: an earlier sync may have failed.
	if err = writeArchivePhase(file, archiveCommitted); err != nil {
		return err
	}
	recovery.committed = true
	return nil
}

// markArchiveRemoving makes a person's choice to remove the plugin durable, before the first step of it that cannot be taken back, and answers the marker that says so. A marker of this home takes the place of the one
// that is there: a choice made in one copy of the home is not one of another, so only the home it was made in finishes it by itself. A removal goes by the names alone, and what was recorded of the directories is
// carried over as it is.
func (pm *pluginManager) markArchiveRemoving(id string) (*archiveRecovery, error) {
	recovery, err := pm.readArchiveRecovery(id)
	if err != nil || recovery == nil {
		return nil, errors.Join(err, errors.New("the archive recovery marker is gone"))
	}
	home, err := pm.thisHome()
	if err != nil {
		return nil, err
	}
	recovery.ProfileRoot, recovery.ProfileIdentity, recovery.PluginsIdentity = home.root, home.profile, home.plugins
	record, err := json.Marshal(recovery)
	if err != nil {
		return nil, err
	}
	if _, err = pm.publishMarker(archiveRecoveryName(id), archiveMarker(record, archiveRemoving)); err != nil {
		return nil, err
	}
	return pm.readArchiveRecovery(id)
}

// removeArchiveRecoveryMarker never disposes of plugin or stage directories.
// The caller must finish its own identity-checked cleanup before clearing proof.
func (pm *pluginManager) removeArchiveRecoveryMarker(recovery *archiveRecovery) error {
	if recovery == nil {
		return nil
	}
	file, err := pm.openArchiveRecovery(recovery, os.O_RDONLY)
	if err != nil {
		return err
	}
	if err = errors.Join(pm.validateArchiveRecoveryDirectories(recovery), file.Close()); err != nil {
		return err
	}
	if err = pm.stateRoot.Remove(archiveRecoveryName(recovery.ID)); err != nil {
		return err
	}
	return syncUninstallDirectory(pm.stateRoot, ".")
}

func (uc *unfinishedChanges) guardArchiveRecovery(id string) error {
	recovery, err := uc.readArchiveRecovery(id)
	if err != nil {
		return apperror.Internal(err, "Invalid pending plugin archive replacement").WithInstance(id)
	}
	if recovery != nil {
		return apperror.Internal(fmt.Errorf("pending archive replacement; recovery files remain at %s", uc.pluginsRoot.ResolvePath(recovery.Stage)),
			"Plugin archive replacement requires recovery").WithInstance(id)
	}
	return nil
}

// describeHeld says on the record that holds a plugin back why it is held, and what a person can do about it.
func (pm *pluginManager) describeHeld(record *plugintypes.PluginRecord, recovery *archiveRecovery) {
	stage := pm.pluginsRoot.ResolvePath(recovery.Stage)
	switch {
	case recovery.removing:
		record.LastError = "the removal of this plugin is not finished; recovery files at " + stage
	case recovery.committed:
		record.LastError = "committed archive replacement requires cleanup; previous installation must not be restored; recovery files at " + stage
	default:
		record.LastError = "pending archive replacement; recovery files at " + stage
	}
	// A removal goes by the names alone, so what the marker proves of the directories says nothing about it, but for one chosen in another copy of the home.
	if !recovery.removing || recovery.foreign {
		if ownershipErr := pm.validateArchiveRecovery(recovery); ownershipErr != nil {
			record.LastError += ": " + ownershipErr.Error()
		}
	}
	record.InterruptedProcess = nil
	if runningErr := pm.processMayRun(recovery.ID); runningErr != nil {
		record.InterruptedProcess = interruptedProcess(runningErr)
		record.LastError += ": a process of this plugin may still be running: " + runningErr.Error()
	}
	record.Interrupted = pm.interruptedChoice(recovery)
}

type builtinArchiveRecoveryError struct{ error }

func (pm *pluginManager) failBuiltinArchiveRecovery(id string, cause error) {
	var machine *lifecycle.PluginStateMachine
	pm.recordsMu.Lock()
	if existing := pm.records[id]; existing != nil {
		record := *existing
		record.Phase = lifecycle.PhaseFailed
		record.LastError = cause.Error()
		machine = record.StateMachine
		pm.records[id] = &record
	}
	pm.recordsMu.Unlock()
	if machine != nil {
		machine.ForcePhase(lifecycle.PhaseFailed, cause.Error())
	}
}

func (pm *pluginManager) reconcileArchiveRecoveries() (map[string]bool, error) {
	entries, err := pm.stateRoot.ReadDir(".")
	if err != nil {
		return nil, err
	}
	blocked := make(map[string]bool)
	// Validate every proof before publishing any recovery inventory. A foreign
	// profile or malformed marker never authorizes a load: it is moved aside and
	// the plugin it named stays blocked, but it does not stop unrelated plugins.
	recoveries := make([]*archiveRecovery, 0)
	var builtinErr error
	for _, entry := range entries {
		if !strings.HasPrefix(entry.Name(), archiveRecoveryPrefix) {
			continue
		}
		if appstate.IsQuarantineName(entry.Name()) {
			// An earlier build of this line kept it under the marker's name.
			if _, moveErr := pm.setAsideMarker(entry.Name()); moveErr != nil {
				telemetryutil.LogError(pm.ctx, pm.logger, logging.LevelWarn, "a recovery marker that was moved aside keeps its earlier name", moveErr)
			}
			continue
		}
		if !strings.HasSuffix(entry.Name(), ".json") {
			badName := fmt.Errorf("invalid archive recovery marker name %q", entry.Name())
			if quarantineErr := pm.quarantineBadRecoveryMarker(entry.Name(), "", badName); quarantineErr != nil {
				return nil, errors.Join(badName, quarantineErr)
			}
			continue
		}
		id := strings.TrimSuffix(strings.TrimPrefix(entry.Name(), archiveRecoveryPrefix), ".json")
		_, builtin := pm.builtin(id)
		recovery, readErr := pm.readArchiveRecovery(id)
		if readErr != nil || recovery == nil {
			if builtin {
				blocked[id] = true
				detail := errors.Join(readErr, fmt.Errorf("built-in %q has invalid pending archive evidence at %s; remove or relocate explicitly", id, pm.stateRoot.ResolvePath(archiveRecoveryName(id))))
				builtinErr = errors.Join(builtinErr, detail)
				pm.failBuiltinArchiveRecovery(id, detail)
				continue
			}
			cause := errors.Join(readErr, fmt.Errorf("cannot validate pending archive replacement for %s", id))
			if quarantineErr := pm.quarantineBadRecoveryMarker(entry.Name(), id, cause); quarantineErr != nil {
				return nil, errors.Join(cause, quarantineErr)
			}
			blocked[id] = true
			continue
		}
		recoveries = append(recoveries, recovery)
	}
	for _, recovery := range recoveries {
		if _, builtin := pm.builtin(recovery.ID); builtin {
			blocked[recovery.ID], blocked[recovery.Stage] = true, true
			detail := fmt.Errorf("built-in %q has pending archive replacement at %s; remove or relocate external recovery explicitly", recovery.ID, pm.pluginsRoot.ResolvePath(recovery.Stage))
			builtinErr = errors.Join(builtinErr, detail)
			pm.failBuiltinArchiveRecovery(recovery.ID, detail)
			continue
		}
		record := plugintypes.NewPluginRecord(recovery.ID, recovery.Candidate, lifecycle.PhaseFailed)
		if recovery.Previous != nil && !recovery.committed {
			state := &recovery.Previous.PluginStateRecord
			record.Metadata = state.Metadata
			record.Enabled, record.DevMode, record.DevPath = state.Enabled, state.DevMode, state.DevPath
			record.ErrorCount, record.InstalledAt = state.ErrorCount, state.InstalledAt
			record.ReleaseChannel = state.ReleaseChannel
			record.ArchiveProvenance = state.ArchiveProvenance
			record.UnfitReleases = state.UnfitReleases
		}
		pm.describeHeld(record, recovery)
		pm.recordsMu.Lock()
		pm.records[recovery.ID] = record
		pm.recordsMu.Unlock()
		blocked[recovery.ID], blocked[recovery.Stage] = true, true
		pm.settleInterruptedInstall(recovery)
	}
	if builtinErr != nil {
		return blocked, builtinArchiveRecoveryError{builtinErr}
	}
	return blocked, nil
}
