package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"

	"strings"

	"github.com/google/uuid"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	"github.com/omniviewdev/omniview/internal/appstate"
	"github.com/omniviewdev/omniview/internal/devcontract"
	"github.com/omniviewdev/omniview/internal/devsession"
	"github.com/omniviewdev/omniview/internal/instance"
	logging "github.com/omniviewdev/plugin-sdk/log"
)

const pluginPIDFileName = "plugin_pids.json"

// PIDTracker persists kernel process identity plus supervisor provenance. Numeric
// legacy PIDs are retained as rejected recovery evidence, never kill authority.
// Live children remain owned by go-plugin Client.Kill, including on Darwin.
type PIDTracker struct {
	mu        sync.Mutex
	pids      map[string]devcontract.ProcessIdentity
	removed   map[string]bool
	stateRoot *appstate.ScopedRoot
}

func NewPIDTracker(root *appstate.ScopedRoot) *PIDTracker {
	return &PIDTracker{pids: map[string]devcontract.ProcessIdentity{}, removed: map[string]bool{}, stateRoot: root}
}

func (t *PIDTracker) RecordOwned(id string, pid int, owner devsession.ProcessOwner) error {
	if owner.Role != "plugin-backend" {
		return fmt.Errorf("invalid backend process role")
	}
	// The source is the plugin's directory, which holds what was launched.
	record, err := devsession.CaptureLaunched(pid, owner, filepath.Join(owner.Source, "bin", plugintypes.BinaryName()))
	if err != nil {
		return err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if data, readErr := t.stateRoot.ReadFile(pluginPIDFileName); readErr == nil {
		var saved map[string]json.RawMessage
		if err = json.Unmarshal(data, &saved); err != nil {
			return err
		}
		if raw, exists := saved[id]; exists && !t.removed[id] {
			var old devcontract.ProcessIdentity
			err = json.Unmarshal(raw, &old)
			// The record of this very process, made as it started, gives way to what it says now.
			another := old.PID != record.PID || old.StartIdentity != record.StartIdentity
			switch {
			case t.releaseOwned(owner.WorkspaceID):
				// A release build holds nothing back on an earlier process (releaseID), so the new one takes the plugin's entry. One that lives, or cannot be looked at, keeps its record beside it;
				// one that names no process (ErrOwnership) is dropped, as it would hold recoveries back for good.
				if err == nil && another {
					if live, liveErr := devsession.ProcessRecordLive(old); live || (liveErr != nil && !errors.Is(liveErr, devsession.ErrOwnership)) {
						t.pids[id+earlierProcess+old.StartIdentity] = old
					}
				}
			case err != nil:
				return fmt.Errorf("unowned backend recovery record retained: %w", err)
			case another:
				expected := devsession.ProcessOwner{WorkspaceID: owner.WorkspaceID, Generation: old.Generation, Role: "plugin-backend", Source: old.Source}
				verifyErr := devsession.VerifyOwnedProcess(old, expected)
				if verifyErr == nil {
					return fmt.Errorf("unresolved backend recovery ownership conflict for %s: the recorded process %d is still running", id, old.PID)
				}
				if !errors.Is(verifyErr, devsession.ErrProcessGone) {
					return fmt.Errorf("unresolved backend recovery ownership conflict for %s: %w", id, verifyErr)
				}
			}
		}
	} else if !errors.Is(readErr, fs.ErrNotExist) {
		return readErr
	}
	t.pids[id] = record
	delete(t.removed, id)
	return nil
}

// KillOwn ends at once every process that this host started and still has a record of; an earlier host's is not its to end. The records
// stay, and the next start drops those of processes that are gone.
func (t *PIDTracker) KillOwn() {
	t.mu.Lock()
	defer t.mu.Unlock()
	for id, record := range t.pids {
		if strings.Contains(id, earlierProcess) {
			continue
		}
		if live, err := devsession.ProcessRecordLive(record); !live || err != nil {
			continue
		}
		if process, err := os.FindProcess(record.PID); err == nil {
			_ = process.Kill()
		}
	}
}

// earlierProcess joins a plugin's id, which cannot hold it, to what tells apart a process of the plugin that another one took the entry of.
const earlierProcess = "/"

// Remove forgets the record of the plugin's process once that process is gone. One that may still run keeps it.
func (t *PIDTracker) Remove(id string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	record, ok := t.pids[id]
	if !ok {
		return
	}
	if live, err := devsession.ProcessRecordLive(record); live || err != nil {
		return
	}
	delete(t.pids, id)
	t.removed[id] = true
}

func (t *PIDTracker) Save() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	data, err := t.saved()
	if err != nil {
		return err
	}
	return t.write(data)
}

// Ended forgets the records of a process whose end the system told of. Its process table can still list it for a moment, which is not a process that runs.
func (t *PIDTracker) Ended(process devcontract.ProcessIdentity) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	data, err := t.saved()
	if err != nil {
		return err
	}
	for key, raw := range data {
		var record devcontract.ProcessIdentity
		if json.Unmarshal(raw, &record) == nil && record.PID == process.PID && record.StartIdentity == process.StartIdentity {
			delete(t.pids, key)
			t.removed[key] = true
		}
	}
	return t.write(data)
}

// saved is what the file of the records holds. The caller holds the lock.
func (t *PIDTracker) saved() (map[string]json.RawMessage, error) {
	data := map[string]json.RawMessage{}
	b, err := t.stateRoot.ReadFile(pluginPIDFileName)
	if errors.Is(err, fs.ErrNotExist) {
		return data, nil
	}
	if err != nil {
		return nil, err
	}
	return data, json.Unmarshal(b, &data)
}

// write puts what was saved in the file, with what this host has removed and recorded. The caller holds the lock.
func (t *PIDTracker) write(data map[string]json.RawMessage) error {
	for id := range t.removed {
		delete(data, id)
	}
	for id, record := range t.pids {
		b, err := json.Marshal(record)
		if err != nil {
			return err
		}
		data[id] = b
	}
	b, err := json.Marshal(data)
	if err != nil {
		return err
	}
	return t.writeOwnershipFile(b)
}

func (t *PIDTracker) CleanupStale(logger logging.Logger) {
	b, err := t.stateRoot.ReadFile(pluginPIDFileName)
	if errors.Is(err, fs.ErrNotExist) {
		return
	}
	if err != nil {
		telemetryutil.LogError(context.Background(), logger, logging.LevelWarn, "read plugin recovery records", err)
		return
	}
	var data map[string]json.RawMessage
	if err = json.Unmarshal(b, &data); err != nil {
		telemetryutil.LogError(context.Background(), logger, logging.LevelWarn, "invalid plugin recovery records retained", err)
		return
	}
	environment, envErr := instance.PluginEnvironment(t.stateRoot.ResolvePath(""), "", os.Environ())
	if envErr != nil {
		telemetryutil.LogError(context.Background(), logger, logging.LevelWarn, "cannot resolve plugin recovery workspace; records retained", envErr)
		return
	}
	workspace := ""
	for _, entry := range environment {
		if strings.HasPrefix(entry, "OMNIVIEW_WORKSPACE_ID=") {
			workspace = strings.TrimPrefix(entry, "OMNIVIEW_WORKSPACE_ID=")
		}
	}
	for id, raw := range data {
		var record devcontract.ProcessIdentity
		err = json.Unmarshal(raw, &record)
		// A release build terminates nothing: it keeps the record of a process that may still run, and drops one of a process that is gone, whichever id it is under.
		if err == nil && workspace == "" {
			live, liveErr := devsession.ProcessRecordLive(record)
			switch {
			case liveErr != nil:
				telemetryutil.LogError(context.Background(), logger, logging.LevelWarn, "a recorded plugin process cannot be looked at; record retained", liveErr, "pluginID", id)
			case !live:
				delete(data, id)
			}
			continue
		}
		if err != nil || workspace == "" || record.WorkspaceID != workspace || record.Role != "plugin-backend" {
			logger.Warnw(context.Background(), "unowned plugin recovery record retained", "pluginID", id)
			continue
		}
		expected := devsession.ProcessOwner{WorkspaceID: workspace, Generation: record.Generation, Role: "plugin-backend", Source: record.Source}
		if err = devsession.TerminateOwnedProcess(record, expected); err != nil {
			telemetryutil.LogError(context.Background(), logger, logging.LevelWarn, "plugin recovery unsupported or ownership rejected; record retained", err,
				"pluginID", id)
			continue
		}
		if exitErr := devsession.VerifyOwnedProcess(record, expected); !errors.Is(exitErr, devsession.ErrProcessGone) {
			telemetryutil.LogError(context.Background(), logger, logging.LevelWarn, "plugin termination delivered but exit is unconfirmed; record retained", exitErr,
				"pluginID", id)
			continue
		}
		delete(data, id)
	}
	if b, err = json.Marshal(data); err == nil {
		if err = t.writeOwnershipFile(b); err != nil {
			telemetryutil.LogError(context.Background(), logger, logging.LevelWarn, "persist retained plugin ownership records", err)
		}
	}
}

func (t *PIDTracker) writeOwnershipFile(data []byte) error {
	return t.replaceFile(pluginPIDFileName, data)
}

// replaceFile puts data in the place of target whole and synced, or not at all.
func (t *PIDTracker) replaceFile(target string, data []byte) error {
	name := target + "." + uuid.NewString() + ".tmp"
	file, err := t.stateRoot.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer func() { _ = t.stateRoot.Remove(name) }()
	if _, err = file.Write(data); err == nil {
		err = file.Sync()
	}
	err = errors.Join(err, file.Close())
	if err != nil {
		return err
	}
	return t.stateRoot.Rename(name, target)
}

// releaseIDFileName holds the id that a release build records its plugins' processes under. It has no workspace, and the id is for the records and for nothing else: it is in no environment.
const releaseIDFileName = "plugin_host_id"

// releaseID is the id of this state folder's records, made at the first of them. Plugins load at once, so it is made under the lock. Nothing is decided by it but which
// record gives way to a new one: a file that was lost gets another id, and what was recorded under the old one is still looked at (MayRun).
func (t *PIDTracker) releaseID() (string, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	data, err := t.stateRoot.ReadFile(releaseIDFileName)
	if err == nil {
		if id, parseErr := uuid.ParseBytes(data); parseErr == nil && id != uuid.Nil {
			return id.String(), nil
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	id := uuid.NewString()
	return id, t.replaceFile(releaseIDFileName, []byte(id))
}

// releaseOwned says that a record of this workspace id is a release build's own.
func (t *PIDTracker) releaseOwned(workspaceID string) bool {
	data, err := t.stateRoot.ReadFile(releaseIDFileName)
	return err == nil && workspaceID != "" && string(data) == workspaceID
}

// MayRun says why a process recorded for the plugin may still run, or nothing where none can: there is no record, or every recorded process is gone. A process
// that has a recorded one's id and another start time is another process. One that cannot be looked at may be the recorded one.
func (t *PIDTracker) MayRun(id string) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	data, err := t.stateRoot.ReadFile(pluginPIDFileName)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var records map[string]json.RawMessage
	if err = json.Unmarshal(data, &records); err != nil {
		return err
	}
	for key, raw := range records {
		if key != id && !strings.HasPrefix(key, id+earlierProcess) {
			continue
		}
		var record devcontract.ProcessIdentity
		if err = json.Unmarshal(raw, &record); err != nil {
			return fmt.Errorf("unowned backend recovery record retained for %s: %w", id, err)
		}
		live, liveErr := devsession.ProcessRecordLive(record)
		if liveErr != nil {
			return &processStillThereError{record: record, cause: liveErr}
		}
		if live {
			return &processStillThereError{record: record, cause: nil}
		}
	}
	return nil
}

// processStillThereError is why a recorded process may still run: it does, or it cannot be looked at.
type processStillThereError struct {
	record devcontract.ProcessIdentity
	cause  error
}

func (e *processStillThereError) Error() string {
	if e.cause != nil {
		return fmt.Sprintf("process %d (%s) cannot be looked at: %v", e.record.PID, e.record.Executable, e.cause)
	}
	return fmt.Sprintf("process %d (%s) is running", e.record.PID, e.record.Executable)
}

func (e *processStillThereError) Unwrap() error { return e.cause }

// interruptedProcess is which process an error of MayRun is about; empty where the record could not be read.
func interruptedProcess(mayRun error) *plugintypes.InterruptedProcess {
	var there *processStillThereError
	if !errors.As(mayRun, &there) {
		return &plugintypes.InterruptedProcess{PID: 0, Path: ""}
	}
	return &plugintypes.InterruptedProcess{PID: there.record.PID, Path: there.record.Executable}
}

// CheckAvailable runs before exec: unresolved recovery evidence must block a
// second backend, not merely reject recording it after its startup side effects.
// A release build, which has no workspace, never refuses to start a plugin on an earlier process.
func (t *PIDTracker) CheckAvailable(id, workspaceID string) error {
	if workspaceID == "" {
		return nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	data, err := t.stateRoot.ReadFile(pluginPIDFileName)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var records map[string]json.RawMessage
	if err = json.Unmarshal(data, &records); err != nil {
		return err
	}
	raw, exists := records[id]
	if !exists {
		return nil
	}
	var record devcontract.ProcessIdentity
	if err = json.Unmarshal(raw, &record); err != nil {
		return fmt.Errorf("unowned backend recovery record retained for %s: %w", id, err)
	}
	owner := devsession.ProcessOwner{WorkspaceID: workspaceID, Generation: record.Generation, Role: "plugin-backend", Source: record.Source}
	err = devsession.VerifyOwnedProcess(record, owner)
	if err == nil {
		return fmt.Errorf("backend recovery is incomplete for %s; ownership record retained: the recorded process %d is still running", id, record.PID)
	}
	if errors.Is(err, devsession.ErrProcessGone) {
		return nil
	}
	return fmt.Errorf("backend recovery is incomplete for %s; ownership record retained: %w", id, err)
}
