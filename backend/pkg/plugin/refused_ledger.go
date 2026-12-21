package plugin

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net/http"
	"os"
	"slices"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
)

// refusedLedgerName is the file in the state root that holds the IDs of the plugins that the rule refuses and that are uninstalled, until the MCP relay has quarantined the saved grants that the ID could have
// owned (SettleRefusedIDs). Without it an uninstall and a restart would forget the ID and the grants would pass to another plugin's tool. The IDs of the refused plugins that are still installed are not in it: they
// are found from their directories at every start.
const refusedLedgerName = "refused_plugin_ids.json"

// The ledger's bounds: at most 256 IDs of at most 255 bytes each (a directory name), in at most 384 KiB. JSON writes a byte in at most 6 (\u00XX), so 256 IDs of 255 bytes, quoted and separated, take at most
// 392,450 bytes and always fit. A ledger over a bound is not read, and an ID that would take it over one is not written. Only uninstalled IDs that the relay has not settled count, so the number of refused
// plugins that are installed never stops an uninstall.
const (
	maxRefusedLedgerEntries = 256
	maxRefusedLedgerIDBytes = 255
	maxRefusedLedgerBytes   = 384 << 10
)

// errRefusedLedgerUnreadable is the answer while the ledger cannot be read: the refused IDs are unknown, so the relay applies no saved grant without an owner.
var errRefusedLedgerUnreadable = errors.New("the list of refused plugin ids cannot be read")

// errRefusedIDsUnknown is the answer until the ledger has been read and the plugin directories listed: before that, the refused IDs are not known.
var errRefusedIDsUnknown = errors.New("the refused plugin ids are not known yet")

// refusedIDNotRecordedCode is the code of an uninstall of a refused plugin that did not happen because its ID could not be recorded in the ledger first.
const refusedIDNotRecordedCode = "REFUSED_PLUGIN_ID_NOT_RECORDED"

// readRefusedLedger reads the ledger within its bounds. A ledger that is not there holds no ID; one that cannot be read, is not a list, is over a bound or holds an ID that no directory could be named is an
// error, never an empty ledger.
func (pm *pluginManager) readRefusedLedger() ([]string, error) {
	file, err := pm.stateRoot.OpenFile(refusedLedgerName, os.O_RDONLY, 0)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	data, err := io.ReadAll(io.LimitReader(file, maxRefusedLedgerBytes+1))
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return nil, err
	}
	if len(data) > maxRefusedLedgerBytes {
		return nil, fmt.Errorf("the ledger is over %d bytes", maxRefusedLedgerBytes)
	}
	var ids []string
	if err = json.Unmarshal(data, &ids); err != nil {
		return nil, err
	}
	if ids == nil {
		return nil, errors.New("the ledger is not a list of ids")
	}
	if len(ids) > maxRefusedLedgerEntries {
		return nil, fmt.Errorf("the ledger holds over %d ids", maxRefusedLedgerEntries)
	}
	for _, id := range ids {
		if id == "" || len(id) > maxRefusedLedgerIDBytes {
			return nil, errors.New("the ledger holds an id that no directory could be named")
		}
	}
	return ids, nil
}

// discoverRefusedIDs makes the refused IDs known, from the ledger and from the plugin directories listed in files, before any plugin loads, so that nothing the relay offers is decided before it knows them. Until
// it has run they are unknown: a start that stops before the directories are listed leaves them so.
func (pm *pluginManager) discoverRefusedIDs(files []os.DirEntry) {
	pm.loadRefusedLedger()
	pm.recordsMu.Lock()
	defer pm.recordsMu.Unlock()
	for _, file := range files {
		// A name that starts with a dot is the host's own staging or recovery directory, never a plugin.
		if file.IsDir() && !strings.HasPrefix(file.Name(), ".") && checkPluginID(file.Name()) != nil {
			pm.noteRefusedIDLocked(file.Name())
		}
	}
	pm.refusedScanned = true
}

// loadRefusedLedger adds the IDs of the ledger to the uninstalled refused IDs. While the ledger cannot be read the refused IDs are unknown (refusedLedgerErr) and nothing writes the ledger, so the IDs it may hold are
// not lost.
func (pm *pluginManager) loadRefusedLedger() {
	ids, err := pm.readRefusedLedger()
	pm.recordsMu.Lock()
	defer pm.recordsMu.Unlock()
	if err != nil {
		if pm.refusedLedgerErr == nil {
			pm.logger.Warnw(pm.ctx, "plugin: the list of refused plugin ids cannot be read; saved agent grants without an owner are not applied", "errorClass", telemetryutil.ErrorClass(err))
		}
		pm.refusedLedgerErr = errors.Join(errRefusedLedgerUnreadable, err)
		return
	}
	pm.refusedLedgerErr, pm.refusedLedgerRead = nil, true
	for _, id := range ids {
		if pm.refusedPending == nil {
			pm.refusedPending = map[string]struct{}{}
		}
		pm.refusedPending[id] = struct{}{}
		pm.noteRefusedIDLocked(id)
	}
}

// writeRefusedLedgerLocked saves ids as the ledger and answers whether it is on disk: written, renamed into place and the directory that holds it synced. The caller holds recordsMu. No IDs remove the file. A
// ledger that has not been read, or could not be, is never written over.
func (pm *pluginManager) writeRefusedLedgerLocked(ids []string) error {
	if pm.refusedLedgerErr != nil {
		return pm.refusedLedgerErr
	}
	if !pm.refusedLedgerRead {
		return errRefusedIDsUnknown
	}
	if len(ids) == 0 {
		if err := pm.stateRoot.Remove(refusedLedgerName); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return pm.syncLedgerDirectory()
	}
	if len(ids) > maxRefusedLedgerEntries {
		return fmt.Errorf("the ledger would hold over %d ids", maxRefusedLedgerEntries)
	}
	for _, id := range ids {
		if len(id) > maxRefusedLedgerIDBytes {
			return errors.New("an id is longer than a directory name")
		}
	}
	data, err := json.Marshal(ids)
	if err != nil {
		return err
	}
	tmp := refusedLedgerName + ".tmp"
	file, err := pm.stateRoot.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, stateFilePerm)
	if err != nil {
		return err
	}
	_, err = file.Write(data)
	if err == nil {
		err = file.Sync()
	}
	if err = errors.Join(err, file.Close()); err == nil {
		err = pm.stateRoot.Rename(tmp, refusedLedgerName)
	}
	if err != nil {
		_ = pm.stateRoot.Remove(tmp)
		return err
	}
	return pm.syncLedgerDirectory()
}

// syncLedgerDirectory syncs the state root, so that the rename or removal of the ledger is on disk.
func (pm *pluginManager) syncLedgerDirectory() error {
	if pm.syncLedgerDir != nil {
		return pm.syncLedgerDir()
	}
	dir, err := pm.stateRoot.OpenFile(".", os.O_RDONLY, 0)
	if err != nil {
		return err
	}
	return errors.Join(dir.Sync(), dir.Close())
}

// noteRefusedIDLocked adds id to the refused IDs in memory; the caller holds recordsMu. An installed plugin's ID needs no record: its directory is found again at every start, and its uninstall records it first
// (recordRefusedID).
func (pm *pluginManager) noteRefusedIDLocked(id string) {
	if pm.refusedIDs == nil {
		pm.refusedIDs = map[string]struct{}{}
	}
	pm.refusedIDs[id] = struct{}{}
}

// recordRefusedID puts the ID of a refused plugin in the ledger on disk before its uninstall removes its directory, the one thing a restart would find it by otherwise. An uninstall that cannot record it does
// not happen. An ID that the rule takes needs no record.
func (pm *pluginManager) recordRefusedID(id string) error {
	if checkPluginID(id) == nil {
		return nil
	}
	// The ledger is read before it is written, also when startup stopped before it read it.
	pm.recordsMu.RLock()
	read := pm.refusedLedgerRead && pm.refusedLedgerErr == nil
	pm.recordsMu.RUnlock()
	if !read {
		pm.loadRefusedLedger()
	}
	pm.recordsMu.Lock()
	defer pm.recordsMu.Unlock()
	pending := maps.Clone(pm.refusedPending)
	if pending == nil {
		pending = map[string]struct{}{}
	}
	pending[id] = struct{}{}
	if err := pm.writeRefusedLedgerLocked(slices.Sorted(maps.Keys(pending))); err != nil {
		problem := apperror.Wrap(err, apperror.TypeInternal, http.StatusInternalServerError, "Plugin was not uninstalled").WithInstance(id).
			WithSuggestions("Omniview could not record that this plugin's id is not allowed, and the record keeps the AI tool choices saved for it from passing to another plugin. Check that Omniview can write to its state folder, then uninstall the plugin again.")
		problem.Code = refusedIDNotRecordedCode
		return problem
	}
	pm.refusedPending = pending
	pm.noteRefusedIDLocked(id)
	return nil
}

// SettleRefusedIDs is told by the MCP relay which refused IDs have their saved grants quarantined in its durable store. An ID whose plugin is no longer installed is forgotten; one that is still installed stays,
// because it is refused at every start. An uninstalled ID is forgotten only once the ledger without it is on disk. Never a Wails method.
func (pm *pluginManager) SettleRefusedIDs(ids []string) {
	pm.recordsMu.Lock()
	defer pm.recordsMu.Unlock()
	var gone []string
	pending := maps.Clone(pm.refusedPending)
	for _, id := range ids {
		if _, known := pm.refusedIDs[id]; !known {
			continue
		}
		if _, statErr := pm.pluginsRoot.Stat(id); statErr == nil {
			continue
		}
		gone = append(gone, id)
		delete(pending, id)
	}
	if len(gone) == 0 {
		return
	}
	if len(pending) != len(pm.refusedPending) {
		if err := pm.writeRefusedLedgerLocked(slices.Sorted(maps.Keys(pending))); err != nil {
			pm.logger.Warnw(pm.ctx, "plugin: could not forget settled refused plugin ids", "errorClass", telemetryutil.ErrorClass(err))
			return
		}
		pm.refusedPending = pending
	}
	for _, id := range gone {
		delete(pm.refusedIDs, id)
	}
}

// RefusedPluginIDs are the IDs of the plugins that the ID rule refuses and that the relay has not settled, sorted. Until the ledger has been read and the plugin directories listed, and while the ledger cannot be
// read, they are unknown and the error says so; a ledger that could not be read is read again at each call. Never a Wails method.
func (pm *pluginManager) RefusedPluginIDs() ([]string, error) {
	pm.recordsMu.RLock()
	scanned, unreadable := pm.refusedScanned, pm.refusedLedgerErr != nil
	pm.recordsMu.RUnlock()
	if !scanned {
		return nil, errRefusedIDsUnknown
	}
	if unreadable {
		pm.loadRefusedLedger()
	}
	pm.recordsMu.RLock()
	defer pm.recordsMu.RUnlock()
	return slices.Sorted(maps.Keys(pm.refusedIDs)), pm.refusedLedgerErr
}
