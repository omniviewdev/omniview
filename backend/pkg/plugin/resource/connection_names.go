package resource

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"maps"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"unicode"
	"unicode/utf8"

	"go.opentelemetry.io/otel/attribute"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/telemetryutil"
	"github.com/omniviewdev/omniview/internal/appstate"
	logging "github.com/omniviewdev/plugin-sdk/log"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

// A person can give a connection a name of their own. The host says that name wherever it lists connections to a window, in place of
// the name the connection's source gave, and keeps it by itself: it is a layer over the list the host holds and not a profile
// (SaveConnectionProfile replaces the whole connection, freezes its data and labels at the time of the save, can stop it inheriting
// its credentials and drops what the host last knew of it). When the source changes the connection's data, labels or description the
// list says the new ones under the person's name, and the connection is not stopped, started or fenced: nothing about it changed.
//
// Where the name goes. The cache of a plugin's connections (controller.connections) stays what the source said, and a name is put on
// a copy by displayed at each place the host answers a window with connections: the list reads (ListConnections, ListAllConnections,
// GetAllConnectionStates, LoadConnections), the results of a start, a stop and a check, the events that carry a list (the plugin's
// connection/sync, built only by emitConnectionSync) and the events that carry a name (connection/status, built only by
// emitConnectionStatus). What reads the cache to act on a connection never sees a name: GetConnection, which every plugin context is
// built from (exec, logs, metric, networker, the MCP relay's tools), the connections another plugin borrows, the profiles a person
// edits and the plugin applies, and the signature that decides an automatic connection is started again. The name is the person's
// text, and it is sent to no plugin.
//
// What is kept. One file in the plugin's store, connection-names-v1: {"version":1,"names":{"<connection id>":"<name>"}}. A name is 1
// to 120 characters on one line, trimmed, with no control character; a plugin keeps at most 4,096. A name outlives the source
// listing its connection, so that it is there when the connection is back; RemoveConnection and an uninstall erase it.
//
// File operations. Read: the file, with a limit on its size, when the plugin starts and before a name is given or erased, and never
// by a list, which says what was read. Write: a name given or cleared writes the whole file with writeStoreFile (a private temporary
// file, fsync, rename over the file, fsync of the directory), so that a reader sees the old file or the new and a crash leaves at most
// a temporary file; clearing the last name removes the file. A file that cannot be used (not JSON, another version, a field it does
// not know, a name or a count past the limits) is moved aside with Quarantine, counts as empty and is reported in one line of the log.
// A file that cannot be read is left alone: the source's names are shown, no name can be given until it can be read, and that is
// reported once. Catalog B-81 (a save that overlaps a plugin update fails on Windows) is a hazard of this store as of the profile
// store: both write through writeStoreFile, and the fix, a bounded retry of its rename, is theirs.
//
// Locking. connectionNames.mu guards the map of plugins and nothing else: it is a leaf. Each plugin has pluginNames.mu, which orders
// its file and is held across the disk I/O of a read, a write and an erase; under it only controller.connsMu (a read of the cache, a
// leaf) and connectionNames.mu are taken. A list never waits for it: it reads pluginNames.shown, which a change installs after its
// write has committed and which nothing changes. A rename takes pluginsMu only to find the plugin running, before it takes
// pluginNames.mu, and takes no profilesMu: it does not wait for the refresh of a source or for a start, and a provider may call it
// from inside a start. It emits its event after it lets go of pluginNames.mu, under syncMu, which orders every event that carries a
// list.
const (
	// connectionNamesStoreName is the file of a plugin's store that holds the names a person gave its connections.
	connectionNamesStoreName = "connection-names-v1"
	// connectionNamesVersion is the version of the file's format; a file of another version is moved aside.
	connectionNamesVersion = 1
	// maxConnectionNames is the most names kept for one plugin.
	maxConnectionNames = 4096
	// maxConnectionNameRunes is the longest name, in characters.
	maxConnectionNameRunes = 120
	// maxConnectionNamesFileBytes is the largest file that is written or read.
	maxConnectionNamesFileBytes = 4 << 20
)

var errConnectionNamesFile = errors.New("connection names file is not what this version wrote")

// connectionNamesFile is the file of a plugin's store.
type connectionNamesFile struct {
	Version int               `json:"version"`
	Names   map[string]string `json:"names"`
}

// connectionNames is the names a person gave the connections of every plugin. See the comment above for what is kept and how.
type connectionNames struct {
	mu      sync.Mutex
	plugins map[string]*pluginNames
	storeFn func(pluginID string) (*appstate.ScopedRoot, error)
	logger  logging.Logger
	// write replaces a file of a plugin's store with data; tests replace it. committed says the rename took effect.
	write        func(root *appstate.ScopedRoot, name string, data []byte) (committed bool, err error)
	maxFileBytes int
}

func newConnectionNames(logger logging.Logger, storeFn func(pluginID string) (*appstate.ScopedRoot, error)) *connectionNames {
	return &connectionNames{
		mu: sync.Mutex{}, plugins: make(map[string]*pluginNames), storeFn: storeFn, logger: logger,
		write: writeStoreFile, maxFileBytes: maxConnectionNamesFileBytes,
	}
}

// pluginNames is what is kept for one plugin.
type pluginNames struct {
	// mu orders the plugin's file: its read, every change and its erasure. It is held across disk I/O.
	mu sync.Mutex
	// shown is what a list says: nil until the file has been read, and then a map that nothing changes after it is installed.
	shown atomic.Pointer[map[string]string]
	// told says a failed read of the file was reported, so that it is reported once. It is guarded by mu.
	told bool
}

func (n *connectionNames) pluginOf(pluginID string) *pluginNames {
	n.mu.Lock()
	defer n.mu.Unlock()
	p := n.plugins[pluginID]
	if p == nil {
		p = &pluginNames{mu: sync.Mutex{}, shown: atomic.Pointer[map[string]string]{}, told: false}
		n.plugins[pluginID] = p
	}
	return p
}

// of is the names a person gave the connections of a plugin, by connection ID: a map nothing may change, and nil when there are none.
// It says what the plugin's start read and what a change has saved since: it takes no lock that a write holds and touches no disk, so
// a list never waits.
func (n *connectionNames) of(pluginID string) map[string]string {
	if shown := n.pluginOf(pluginID).shown.Load(); shown != nil {
		return *shown
	}
	return nil
}

// start reads a plugin's names when the plugin starts, before the first list of its connections.
func (n *connectionNames) start(pluginID string) {
	p := n.pluginOf(pluginID)
	p.mu.Lock()
	defer p.mu.Unlock()
	n.readLocked(p, pluginID)
}

// erase is what an uninstall does: the plugin's names go, in memory and on disk, after any write that is running.
func (n *connectionNames) erase(pluginID string) error {
	n.mu.Lock()
	p := n.plugins[pluginID]
	n.mu.Unlock()
	if p == nil {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.shown.Store(nil)
	err := n.removeFile(pluginID)
	n.mu.Lock()
	if n.plugins[pluginID] == p {
		delete(n.plugins, pluginID)
	}
	n.mu.Unlock()
	return err
}

// readLocked reads the plugin's file unless that has succeeded already. The caller holds p.mu. A read that fails leaves the names
// unread, so that nothing is saved over a file that could not be read, and is reported once.
func (n *connectionNames) readLocked(p *pluginNames, pluginID string) {
	if p.shown.Load() != nil {
		return
	}
	names, err := n.read(pluginID)
	if err != nil {
		if !p.told {
			p.told = true
			n.logger.Warnw(context.Background(), "saved connection names could not be read; the source's names are shown until they can be",
				"pluginID", pluginID, "errorClass", telemetryutil.ErrorClass(err))
		}
		return
	}
	p.told = false
	p.shown.Store(&names)
}

// read is what the plugin's file holds: no names for a plugin with no file or no store. A file that this version did not write is moved
// aside and counts as empty; a failure to read is returned.
func (n *connectionNames) read(pluginID string) (map[string]string, error) {
	empty := map[string]string{}
	root, err := n.storeFn(pluginID)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return empty, nil
		}
		return nil, err
	}
	data, found, err := readConnectionNamesFile(root, n.maxFileBytes)
	if err != nil {
		return nil, err
	}
	if !found {
		return empty, nil
	}
	names, err := decodeConnectionNames(data, n.maxFileBytes)
	if err != nil {
		moved, quarantineErr := root.Quarantine(connectionNamesStoreName)
		if quarantineErr != nil {
			return nil, quarantineErr
		}
		n.logger.Warnw(context.Background(), "saved connection names could not be used; moved aside, and the source's names are shown",
			"pluginID", pluginID, "quarantine", moved, "errorClass", telemetryutil.ErrorClass(err))
		return empty, nil
	}
	return names, nil
}

// readConnectionNamesFile reads the plugin's file, up to one byte more than limit so that a file past it is known to be.
func readConnectionNamesFile(root *appstate.ScopedRoot, limit int) ([]byte, bool, error) {
	file, err := root.OpenFile(connectionNamesStoreName, os.O_RDONLY, 0)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	data, err := io.ReadAll(io.LimitReader(file, int64(limit)+1))
	// Closed before any rename of the file: Windows refuses to move one that is open.
	h3Close(file, "connection_names_store_close")
	if err != nil {
		return nil, false, err
	}
	return data, true, nil
}

// decodeConnectionNames is the names of a file: one JSON object of this version with no field of another, and names that are what a
// person could have given, within the limits. The file may have been written by another version, or by hand.
func decodeConnectionNames(data []byte, limit int) (map[string]string, error) {
	if len(data) > limit {
		return nil, errConnectionNamesFile
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var doc connectionNamesFile
	if err := decoder.Decode(&doc); err != nil {
		return nil, err
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) || doc.Version != connectionNamesVersion || len(doc.Names) > maxConnectionNames {
		return nil, errConnectionNamesFile
	}
	for id, name := range doc.Names {
		if checked, err := checkConnectionName(name); id == "" || !utf8.ValidString(id) || name == "" || err != nil || checked != name {
			return nil, errConnectionNamesFile
		}
	}
	if doc.Names == nil {
		return map[string]string{}, nil
	}
	return doc.Names, nil
}

// checkConnectionName is the name a person's text is kept as: trimmed, and empty when there is nothing to keep. A name is 1 to 120
// characters on one line, with no control character. The sentence of a refusal is the host's and never holds the text.
func checkConnectionName(name string) (string, error) {
	if !utf8.ValidString(name) {
		return "", resourcev2.NewError("INVALID_REQUEST", "A connection name is text.")
	}
	name = strings.TrimSpace(name)
	if utf8.RuneCountInString(name) > maxConnectionNameRunes {
		return "", resourcev2.NewError("INVALID_REQUEST", "A connection name is 120 characters at most.")
	}
	for _, r := range name {
		if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' {
			return "", resourcev2.NewError("INVALID_REQUEST", "A connection name is one line with no control characters.")
		}
	}
	return name, nil
}

// set gives a connection of a plugin the name, or takes the name away when it is empty, and says whether anything changed. The
// plugin must list the connection (listed), or the name must be one that is kept and is being taken away. The change is in the file
// before it is in the list: a write that fails changes nothing.
func (n *connectionNames) set(pluginID, connectionID, name string, listed func() bool) (bool, error) {
	p := n.pluginOf(pluginID)
	p.mu.Lock()
	defer p.mu.Unlock()
	n.readLocked(p, pluginID)
	shown := p.shown.Load()
	if shown == nil {
		return false, resourcev2.NewError("UNAVAILABLE", "The saved connection names could not be read, so none can be changed now.")
	}
	names := *shown
	_, kept := names[connectionID]
	if !listed() && (name != "" || !kept) {
		return false, apperror.ConnectionNotFound(pluginID, connectionID)
	}
	if names[connectionID] == name {
		return false, nil
	}
	next := make(map[string]string, len(names)+1)
	maps.Copy(next, names)
	if name == "" {
		delete(next, connectionID)
	} else {
		next[connectionID] = name
	}
	if len(next) > maxConnectionNames {
		return false, resourcev2.NewError("RESOURCE_LIMIT", "Too many connection names are saved. Clear one to give another.")
	}
	if err := n.persist(pluginID, next); err != nil {
		return false, err
	}
	p.shown.Store(&next)
	return true, nil
}

// forget takes away the name of a connection that was removed. A failure is logged and goes no further: the removal it follows has
// happened, and a name that is left is only what the connection will be called if it ever comes back.
func (n *connectionNames) forget(pluginID, connectionID string) {
	_, err := n.set(pluginID, connectionID, "", func() bool { return false })
	var missing *apperror.AppError
	if err == nil || (errors.As(err, &missing) && missing.Type == apperror.TypeConnectionNotFound) {
		return
	}
	n.logger.Warnw(context.Background(), "the name of a removed connection could not be erased from the saved connection names",
		"pluginID", pluginID, "errorClass", telemetryutil.ErrorClass(err))
}

// persist makes names the file of the plugin's store: all of it, or no file for no names.
func (n *connectionNames) persist(pluginID string, names map[string]string) error {
	if len(names) == 0 {
		return connectionNamesFailure(n.removeFile(pluginID))
	}
	data, err := json.Marshal(connectionNamesFile{Version: connectionNamesVersion, Names: names})
	if err != nil {
		return connectionNamesFailure(err)
	}
	if len(data) > n.maxFileBytes {
		return resourcev2.NewError("RESOURCE_LIMIT", "Too many connection names are saved. Clear one to give another.")
	}
	root, err := n.storeFn(pluginID)
	if err != nil {
		return connectionNamesFailure(err)
	}
	// A rename that took effect is the write: only the directory entry's durability is left unknown.
	if committed, writeErr := n.write(root, connectionNamesStoreName, data); !committed {
		return connectionNamesFailure(writeErr)
	}
	return nil
}

// removeFile removes the file of a plugin. A plugin whose store is gone has nothing left to remove.
func (n *connectionNames) removeFile(pluginID string) error {
	root, err := n.storeFn(pluginID)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	if err = root.Remove(connectionNamesStoreName); err != nil && !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, os.ErrClosed) {
		return err
	}
	return nil
}

// connectionNamesFailure is the error of a write that failed, in the host's own words: the cause stays attached for the log.
func connectionNamesFailure(err error) error {
	if err == nil {
		return nil
	}
	return apperror.Internal(err, "The connection name could not be saved")
}

// displayed is a copy of src in which each connection a person named says that name. It never changes src, which is the cache or a
// snapshot of it.
func (c *controller) displayed(pluginID string, src []types.Connection) []types.Connection {
	shown := make([]types.Connection, len(src))
	copy(shown, src)
	if names := c.names.of(pluginID); len(names) != 0 {
		for i := range shown {
			if name, named := names[shown[i].ID]; named {
				shown[i].Name = name
			}
		}
	}
	return shown
}

// displayedName is the name a window says for a connection: the person's if there is one, else sourceName.
func (c *controller) displayedName(pluginID, connectionID, sourceName string) string {
	if name, named := c.names.of(pluginID)[connectionID]; named {
		return name
	}
	return sourceName
}

// displayedStatus is the answer of a start or a check as a window reads it: the connection it carries says its displayed name.
func (c *controller) displayedStatus(pluginID string, status types.ConnectionStatus) types.ConnectionStatus {
	if status.Connection != nil {
		connection := *status.Connection
		connection.Name = c.displayedName(pluginID, connection.ID, connection.Name)
		status.Connection = &connection
	}
	return status
}

// emitConnectionSync tells every window that the connections of a plugin changed, with the list as a window reads it. It is the only
// place that builds the payload, from the cache and the names as they are when it emits and under syncMu, so that of two events the
// later never says less than the earlier did: the event of a rename, of a refresh of the source and of a start cannot cross.
func (c *controller) emitConnectionSync(pluginID string) {
	c.syncMu.Lock()
	defer c.syncMu.Unlock()
	c.emitter.Emit(pluginID+"/connection/sync", c.displayed(pluginID, c.getConnections(pluginID)))
}

// emitConnectionStatus tells every window that a connection's status changed, naming it as a window does.
func (c *controller) emitConnectionStatus(payload ConnectionStatusPayload) {
	payload.Name = c.displayedName(payload.PluginID, payload.ConnectionID, payload.Name)
	c.emitter.Emit(EventConnectionStatus, payload)
}

// RenameConnection gives a connection of a running plugin the name a person typed, which every window then says wherever it lists the
// connection, or gives the source's own name back when name is empty. The name is trimmed and is one line of 1 to 120 characters
// with no control character. It is kept by the host and is not sent to the plugin. Windows are told with the plugin's connection/sync
// event. It takes neither the profile lock nor the plugin lock, and changes nothing else of the connection.
func (c *controller) RenameConnection(ctx context.Context, pluginID, connectionID, name string) error {
	ctx, end := h3StartOperation(
		ctx,
		"resource.RenameConnection",
		attribute.String("plugin_id", pluginID),
		attribute.String("connection_id", connectionID),
	)
	target := invocation.Target{Provider: pluginID, Connection: connectionID, ResourceType: "", Object: "", Action: "", Scope: nil}
	ctx, err := c.admit(ctx, "resource.RenameConnection", target)
	if err == nil {
		err = c.renameConnection(ctx, pluginID, connectionID, name)
		finishResource(ctx, &err)
	}
	end(&err)
	return err
}

// renameConnection is RenameConnection once the call is admitted.
func (c *controller) renameConnection(ctx context.Context, pluginID, connectionID, name string) error {
	if connectionID == "" || !utf8.ValidString(connectionID) {
		return resourcev2.NewError("INVALID_REQUEST", "An explicit UTF-8 connection ID is required.")
	}
	name, err := checkConnectionName(name)
	if err != nil {
		return err
	}
	if _, err = c.getProvider(pluginID); err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	listed := func() bool {
		return slices.ContainsFunc(c.getConnections(pluginID), func(connection types.Connection) bool { return connection.ID == connectionID })
	}
	changed, err := c.names.set(pluginID, connectionID, name, listed)
	if err != nil || !changed {
		return err
	}
	c.emitConnectionSync(pluginID)
	return nil
}
