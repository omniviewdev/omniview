package plugin

import (
	"bytes"
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"slices"
	"sync"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	"github.com/omniviewdev/omniview/internal/appstate"
	"github.com/omniviewdev/omniview/internal/themepack"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
)

var stateMu sync.RWMutex

const stateFileName = "plugin_state.json"

// originsFileName keeps, by plugin ID, what v0.36.0 does not declare and therefore drops when it rewrites the
// inventory: where a package came from and the release channel the person follows. An entry holds for the folder that
// held the package, and for no other.
const originsFileName = "plugin_origins.json"

type pluginOrigin struct {
	Folder            appstate.FilesystemIdentity `json:"folder"`
	Version           string                      `json:"version"`
	InstalledAt       time.Time                   `json:"installedAt,omitzero"`
	ReleaseChannel    string                      `json:"releaseChannel,omitempty"`
	ArchiveProvenance types.ArchiveProvenance     `json:"archiveProvenance,omitzero"`
}

// stateFilePerm is the permission of the state files the manager writes.
const stateFilePerm os.FileMode = 0o644

const recoveryMarkerSizeLimit = 1 << 20

// recoveryPluginState is the inventory snapshot embedded in strict recovery
// journals. Retain a legacy load time in the proof, not in restored inventory.
type recoveryPluginState struct {
	types.PluginStateRecord
	LastLoadAt time.Time `json:"installedAt,omitzero"`
}

// Only host-written inventory and recovery records use these decoders. Manifests,
// RPCs, bindings, and all writers keep the released SDK's wire format.
//
//nolint:gochecknoglobals // Immutable decoder options shared by the disk readers.
var (
	storedMetadata = jsonv2.WithUnmarshalers(jsonv2.UnmarshalFromFunc(readStoredMetadata))
	// The journal writer encodes the file identity's [16]byte as an array.
	storedJournal = jsonv2.JoinOptions(storedMetadata, jsonv2.RejectUnknownMembers(true), json.FormatByteArrayAsArray(true))
)

func readStoredMetadata(dec *jsontext.Decoder, meta *config.PluginMeta) error {
	data, err := dec.ReadValue()
	if err != nil {
		return err
	}
	strict, _ := jsonv2.GetOption(dec.Options(), jsonv2.RejectUnknownMembers)
	if sdkErr := meta.UnmarshalJSON(data); sdkErr != nil {
		// The released hosts always wrote theme, even for empty branding.
		// Rename that member, never interpret it as a theme declaration.
		var fields map[string]jsontext.Value
		if err = jsonv2.Unmarshal(data, &fields); err != nil || fields["theme"].Kind() != jsontext.KindBeginObject ||
			fields["accent"] != nil || fields["themes"] != nil || fields["roles"] != nil {
			return sdkErr
		}
		fields["accent"] = fields["theme"]
		delete(fields, "theme")
		if err = dropReleasedMembers(fields, strict); err != nil {
			return err
		}
		data, err = jsonv2.Marshal(fields)
		if err != nil {
			return err
		}
		if err = meta.UnmarshalJSON(data); err != nil {
			return err
		}
		meta.Capabilities = themepack.EarlierCapabilities(meta.Capabilities)
		strict = true // Only the known host-written shape qualifies for migration.
	}
	if strict {
		// The SDK's UnmarshalJSON does not inherit the journal's unknown-field
		// policy. Check the SDK field layout without overriding its own decoder.
		type fields config.PluginMeta
		var shape fields
		return jsonv2.Unmarshal(data, &shape, jsonv2.RejectUnknownMembers(true))
	}
	return nil
}

// dropReleasedMembers takes out of a stored metadata the members that v0.36.0 always wrote and this SDK does not have. An entry keeps its choices whatever one of them
// holds; a recovery journal (strict) lets go of them only where they are empty, as that host wrote them.
func dropReleasedMembers(fields map[string]jsontext.Value, strict bool) error {
	for member, empty := range map[string][]string{
		"dependencies": {"null", "[]"}, "components": {"null", "{}", `{"resource":null}`},
		"schema_version": {"0"}, "sdk_protocol_version": {"0"},
	} {
		value, ok := fields[member]
		if !ok {
			continue
		}
		if strict {
			value = value.Clone()
			if err := value.Compact(); err != nil {
				return err
			}
			if !slices.Contains(empty, string(value)) {
				continue
			}
		}
		delete(fields, member)
	}
	return nil
}

// writePluginStateJSON atomically persists plugin records as JSON.
// Write to .tmp file then rename for POSIX atomicity.
func (pr *pluginRecords) writePluginStateJSON() error {
	stateMu.Lock()
	defer stateMu.Unlock()

	return pr.writePluginStateRecords(pr.pluginStateSnapshot(""))
}

// pluginStateSnapshot keeps an in-flight archive's durable preimage visible to
// unrelated state writers. Only its commit may publish that candidate.
func (pr *pluginRecords) pluginStateSnapshot(committingID string) []types.PluginStateRecord {
	pr.recordsMu.RLock()
	defer pr.recordsMu.RUnlock()
	records := make([]types.PluginStateRecord, 0, len(pr.records)+len(pr.pendingArchiveState))
	for id, record := range pr.records {
		if id != committingID {
			if _, pending := pr.pendingArchiveState[id]; pending {
				continue
			}
		}
		if record != nil {
			records = append(records, record.ToStateRecord())
		}
	}
	for id, previous := range pr.pendingArchiveState {
		if id != committingID && previous != nil {
			records = append(records, *previous)
		}
	}
	return records
}

// The caller holds stateMu. Sync both the file and its rename before a recovery
// marker may authorize irreversible disposal of the previous installation.
func (pr *pluginRecords) writePluginStateRecords(records []types.PluginStateRecord) error {
	data, err := json.MarshalIndent(records, "", "  ")
	if err != nil {
		return fmt.Errorf("error marshaling plugin state: %w", err)
	}
	if err = pr.writePluginOrigins(records); err != nil {
		return err
	}
	return pr.writeStateFile(stateFileName, data)
}

// The caller holds stateMu.
func (pr *pluginRecords) writeStateFile(name string, data []byte) error {
	tmpName := name + ".tmp"

	file, err := pr.stateRoot.OpenFile(tmpName, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, stateFilePerm)
	if err != nil {
		return fmt.Errorf("error opening temp state file: %w", err)
	}
	_, writeErr := file.Write(data)
	if writeErr == nil {
		writeErr = file.Sync()
	}
	if err = errors.Join(writeErr, file.Close()); err != nil {
		return fmt.Errorf("error writing temp state file: %w", err)
	}

	if err = pr.stateRoot.Rename(tmpName, name); err != nil {
		_ = pr.stateRoot.Remove(tmpName)
		return fmt.Errorf("error renaming state file: %w", err)
	}

	return syncUninstallDirectory(pr.stateRoot, ".")
}

// mergeAndWritePluginState writes the current in-memory records but also
// preserves any persisted state entries for plugins that failed to load.
// This prevents Initialize() from destructively overwriting state for
// plugins that couldn't start (e.g. missing binary after crash).
func (pr *pluginRecords) mergeAndWritePluginState(persisted []types.PluginStateRecord) error {
	stateMu.Lock()
	defer stateMu.Unlock()

	// Start with current in-memory records.
	pr.recordsMu.RLock()
	merged := make(map[string]types.PluginStateRecord, len(pr.records)+len(persisted))
	for id, record := range pr.records {
		if _, pending := pr.pendingArchiveState[id]; pending {
			continue
		}
		if record != nil {
			merged[id] = record.ToStateRecord()
		}
	}
	for id, previous := range pr.pendingArchiveState {
		if previous != nil {
			merged[id] = *previous
		}
	}
	pr.recordsMu.RUnlock()

	// Keep persisted entries that are NOT in the loaded records,
	// but only if their plugin directory still exists on disk.
	for _, s := range persisted {
		if _, loaded := merged[s.ID]; !loaded {
			if _, statErr := pr.pluginsRoot.Stat(s.ID); os.IsNotExist(statErr) {
				// Ghost entry — plugin directory was removed; drop it.
				continue
			}
			merged[s.ID] = s
		}
	}

	records := make([]types.PluginStateRecord, 0, len(merged))
	for _, r := range merged {
		records = append(records, r)
	}

	return pr.writePluginStateRecords(records)
}

// The caller holds stateMu.
func (pr *pluginRecords) writePluginOrigins(records []types.PluginStateRecord) error {
	origins := make(map[string]pluginOrigin, len(records))
	for i := range records {
		r := &records[i]
		if r.DevMode || (r.ReleaseChannel == "" && r.ArchiveProvenance.Kind == "" && r.InstalledAt.IsZero()) {
			continue
		}
		folder, ok := pr.pluginFolder(r.ID)
		if !ok {
			continue
		}
		origins[r.ID] = pluginOrigin{
			Folder: folder, Version: r.Metadata.Version, InstalledAt: r.InstalledAt,
			ReleaseChannel: r.ReleaseChannel, ArchiveProvenance: r.ArchiveProvenance,
		}
	}
	if len(origins) == 0 {
		if err := pr.stateRoot.Remove(originsFileName); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("error removing plugin origins: %w", err)
		}
		return nil
	}
	data, err := json.Marshal(origins)
	if err != nil {
		return fmt.Errorf("error marshaling plugin origins: %w", err)
	}
	return pr.writeStateFile(originsFileName, data)
}

// pluginFolder identifies the directory that holds a plugin's package. A plugin that has none of its own has no
// identity to bind an origin to.
func (pr *pluginRecords) pluginFolder(id string) (appstate.FilesystemIdentity, bool) {
	var none appstate.FilesystemIdentity
	folder, err := pr.identityOf(id)
	if err != nil {
		telemetryutil.LogError(pr.hostContext(), pr.logger, logging.LevelWarn, "failed to identify a plugin folder", err)
		return none, false
	}
	return folder, !folder.IsZero()
}

// restorePluginOrigins gives back to an inventory that v0.36.0 rewrote what it dropped, for the packages it did not
// replace or link. That build saves every entry with "installedAt", which this one never writes, so an inventory without it is
// this build's own and is taken as it is. The caller holds stateMu.
func (pr *pluginRecords) restorePluginOrigins(inventory []byte, records []types.PluginStateRecord) {
	if !bytes.Contains(inventory, []byte(`"installedAt"`)) {
		return
	}
	data, err := pr.stateRoot.ReadFile(originsFileName)
	if os.IsNotExist(err) {
		return
	}
	var origins map[string]pluginOrigin
	if err == nil {
		err = json.Unmarshal(data, &origins)
	}
	if err != nil {
		telemetryutil.LogError(pr.hostContext(), pr.logger, logging.LevelWarn, "failed to read plugin origins", err)
		return
	}
	for i := range records {
		r := &records[i]
		origin, known := origins[r.ID]
		if !known || r.DevMode || origin.Version != r.Metadata.Version || r.ArchiveProvenance.Kind != "" || r.ReleaseChannel != "" {
			continue
		}
		folder, ok := pr.pluginFolder(r.ID)
		if !ok {
			continue
		}
		// A filesystem may be numbered otherwise after a reboot, while the number of a file in it stays.
		origin.Folder.Volume = folder.Volume
		if !origin.Folder.Same(folder) {
			continue
		}
		r.InstalledAt, r.ReleaseChannel, r.ArchiveProvenance = origin.InstalledAt, origin.ReleaseChannel, origin.ArchiveProvenance
	}
}

// readPluginStateJSON reads persisted plugin state from JSON.
func (pr *pluginRecords) readPluginStateJSON() ([]types.PluginStateRecord, error) {
	stateMu.RLock()
	defer stateMu.RUnlock()
	return pr.readPluginStateJSONLocked()
}

// The caller holds stateMu.
func (pr *pluginRecords) readPluginStateJSONLocked() ([]types.PluginStateRecord, error) {
	data, err := pr.stateRoot.ReadFile(stateFileName)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("error reading state file: %w", err)
	}

	var records []types.PluginStateRecord
	if err = jsonv2.Unmarshal(data, &records, json.DefaultOptionsV1(), jsontext.AllowDuplicateNames(false), storedMetadata); err != nil {
		return nil, fmt.Errorf("error parsing state file: %w", err)
	}
	pr.restorePluginOrigins(data, records)

	return records, nil
}
