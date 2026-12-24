package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"sync"

	"strings"

	"github.com/google/uuid"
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
	record, err := devsession.CaptureProcess(pid, owner)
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
			if err = json.Unmarshal(raw, &old); err != nil {
				return fmt.Errorf("unowned backend recovery record retained: %w", err)
			}
			// A release build holds nothing back on an earlier process (releaseID), so the record of one gives way to the process that runs now.
			if old != record && !t.releaseOwned(owner.WorkspaceID) {
				expected := devsession.ProcessOwner{WorkspaceID: owner.WorkspaceID, Generation: old.Generation, Role: "plugin-backend", Source: old.Source}
				if err := devsession.VerifyOwnedProcess(old, expected); !errors.Is(err, devsession.ErrProcessGone) {
					return fmt.Errorf("unresolved backend recovery ownership conflict for %s: %v", id, err)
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
func (t *PIDTracker) Remove(id string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if _, ok := t.pids[id]; ok {
		delete(t.pids, id)
		t.removed[id] = true
	}
}

func (t *PIDTracker) Save() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	data := map[string]json.RawMessage{}
	if b, err := t.stateRoot.ReadFile(pluginPIDFileName); err == nil {
		if err = json.Unmarshal(b, &data); err != nil {
			return err
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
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
		// A release build terminates nothing: it keeps the record of a process that may still run, and drops one of a process that is gone.
		if err == nil && workspace == "" && t.releaseOwned(record.WorkspaceID) {
			if live, liveErr := devsession.ProcessRecordLive(record); liveErr == nil && !live {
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
	name := pluginPIDFileName + "." + uuid.NewString() + ".tmp"
	file, err := t.stateRoot.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer t.stateRoot.Remove(name)
	if _, err = file.Write(data); err == nil {
		err = file.Sync()
	}
	err = errors.Join(err, file.Close())
	if err != nil {
		return err
	}
	return t.stateRoot.Rename(name, pluginPIDFileName)
}

// releaseIDFileName holds the id that a release build records its plugins' processes under. It has no workspace, and the id is for the records and for nothing else: it is in no environment.
const releaseIDFileName = "plugin_host_id"

// releaseID is the id of this state folder's records, made at the first of them.
func (t *PIDTracker) releaseID() (string, error) {
	data, err := t.stateRoot.ReadFile(releaseIDFileName)
	if err == nil {
		if id, parseErr := uuid.ParseBytes(data); parseErr == nil && id != uuid.Nil {
			return id.String(), nil
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	id := uuid.NewString()
	return id, t.stateRoot.WriteFile(releaseIDFileName, []byte(id), stateFilePerm)
}

// releaseOwned says that a record of this workspace id is a release build's own.
func (t *PIDTracker) releaseOwned(workspaceID string) bool {
	data, err := t.stateRoot.ReadFile(releaseIDFileName)
	return err == nil && workspaceID != "" && string(data) == workspaceID
}

// MayRun says why a process recorded for the plugin may still run, or nothing where none can: there is no record, or the recorded process is gone. A process
// that has the recorded one's id and another start time is another process. One that cannot be looked at may be the recorded one.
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
	raw, exists := records[id]
	if !exists {
		return nil
	}
	var record devcontract.ProcessIdentity
	if err = json.Unmarshal(raw, &record); err != nil {
		return fmt.Errorf("unowned backend recovery record retained for %s: %w", id, err)
	}
	live, err := devsession.ProcessRecordLive(record)
	if err != nil {
		return fmt.Errorf("the backend process of %s cannot be looked at: %w", id, err)
	}
	if live {
		return fmt.Errorf("the backend process of %s is running", id)
	}
	return nil
}

// CheckAvailable runs before exec: unresolved recovery evidence must block a
// second backend, not merely reject recording it after its startup side effects.
func (t *PIDTracker) CheckAvailable(id, workspaceID string) error {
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
	if workspaceID == "" && t.releaseOwned(record.WorkspaceID) {
		return nil
	}
	owner := devsession.ProcessOwner{WorkspaceID: workspaceID, Generation: record.Generation, Role: "plugin-backend", Source: record.Source}
	if err = devsession.VerifyOwnedProcess(record, owner); errors.Is(err, devsession.ErrProcessGone) {
		return nil
	}
	return fmt.Errorf("backend recovery is incomplete for %s; ownership record retained: %v", id, err)
}
