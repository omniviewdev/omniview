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
	"time"
	"unicode"
	"unicode/utf8"

	"go.opentelemetry.io/otel/attribute"
	"golang.org/x/text/unicode/norm"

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
// GetAllConnectionStates, LoadConnections), the bound GetConnection (GetDisplayedConnection), the results of a start, a stop and a
// check, the events that carry a list (the plugin's connection/sync, built only by emitConnectionSync) and the events that carry a
// name (connection/status, built only by emitConnectionStatus). What reads the cache to act on a connection never sees a name:
// GetConnection, which every plugin context is built from (exec, logs, metric, networker, the MCP relay's tool calls), the
// connections another plugin borrows, the profiles a person edits and the plugin applies, and the signature that decides an automatic
// connection is started again. The name is the person's text, and it is sent to no plugin.
//
// The name. It is kept in its canonical form: trimmed, in Unicode normal form C, at most 120 characters counted after that, on one
// line, with no control character, no bidirectional control and no other format character (a zero-width joiner and non-joiner stay,
// for emoji and for the scripts that need them), and with at least one character that shows (U+3164 or U+2800 alone, or nothing but
// spaces and marks, is refused). An empty name gives the source's own back. Two connections may have the same name: the connection ID
// is the key, and a list sorts by name and then by ID.
//
// What is kept. One file in the plugin's store, connection-names-v1: {"version":1,"names":{"<connection id>":"<name>"}}, at most 4,096
// names. A name outlives the source listing its connection, so that it is there when the connection is back (a connection ID that is
// used again has it too); RemoveConnection and an uninstall erase it.
//
// File operations. Read: the file, with a limit on its size, when the plugin starts and before a name is given or erased, and never
// by a list, which says what was read. Write: a name given or cleared writes the whole file with writeStoreFile (a private temporary
// file, fsync, rename over the file, fsync of the directory), so that a reader sees the old file or the new and a crash leaves at most
// a temporary file; clearing the last name removes the file. A file that is not what this version wrote as a whole (not JSON, another
// version, a field it does not know, a second document, more than 4,096 names, past the size limit) is moved aside with Quarantine,
// counts as empty and is reported in one line of the log. An entry in a file that is otherwise good (an empty connection ID, a name
// that is not in its canonical form or is not one) is left out, the rest are shown, and that is reported in one line. A file that
// cannot be read is left alone: the source's names are shown, no name can be given until it can be read, and that is reported once.
// Catalog B-81 (a save that overlaps a plugin update fails on Windows) is a hazard of this store as of the profile store: both write
// through writeStoreFile, and the fix, a bounded retry of its rename, is theirs.
//
// Locking. connectionNames.mu guards the map of plugins and nothing else: it is a leaf. Each plugin has pluginNames.mu, which orders
// its file and is held across the disk I/O of a read, a write and an erase; under it only controller.connsMu (a read of the cache, a
// leaf) and connectionNames.mu are taken. A list never waits for it: it reads pluginNames.shown, which a change installs after its
// write has committed and which nothing changes, and it never makes an entry for a plugin it has not heard of. A rename takes
// pluginsMu only to find the plugin running, before it takes pluginNames.mu, and takes no profilesMu: it does not wait for the
// refresh of a source or for a start, and a provider may call it from inside a start. It emits its event after it lets go of
// pluginNames.mu, under syncMu, which orders every event that carries a list.
//
// Stop and uninstall. The stop of a plugin settles its names (settle): it waits, for 3 seconds at most, for the write that is
// running, and no write begins after it until the plugin starts again, so none opens a file under a store that an update is moving.
// An uninstall erases them (erase): the file goes, and the plugin stays marked gone, which refuses every write, until it is installed
// and started again, so a write that was waiting for the lock cannot bring the file back.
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
	// connectionNamesQuitWait is how long the stop of a plugin waits for a write that is running.
	connectionNamesQuitWait = 3 * time.Second

	nameNotAcceptedTitle = "Name not accepted"
	nameNotSavedTitle    = "The name could not be saved"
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
	// quitWait is how long settle waits for a write that is running; tests lower it.
	quitWait time.Duration
}

func newConnectionNames(logger logging.Logger, storeFn func(pluginID string) (*appstate.ScopedRoot, error)) *connectionNames {
	return &connectionNames{
		mu: sync.Mutex{}, plugins: make(map[string]*pluginNames), storeFn: storeFn, logger: logger,
		write: writeStoreFile, maxFileBytes: maxConnectionNamesFileBytes, quitWait: connectionNamesQuitWait,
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
	// stopped says the plugin's backend has stopped: no change begins until the plugin starts again. gone says the plugin was
	// uninstalled: the same, and nothing is kept for it. stopped is set before the stop waits for the lock; gone is guarded by mu.
	stopped atomic.Bool
	gone    bool
}

// existing is the names of a plugin the host has heard of, or nil. It makes none: a list names whatever plugin it is asked about.
func (n *connectionNames) existing(pluginID string) *pluginNames {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.plugins[pluginID]
}

// pluginOf is the names of a plugin, made if there are none. A plugin that starts and a rename of one that runs are the callers.
func (n *connectionNames) pluginOf(pluginID string) *pluginNames {
	n.mu.Lock()
	defer n.mu.Unlock()
	p := n.plugins[pluginID]
	if p == nil {
		p = &pluginNames{mu: sync.Mutex{}, shown: atomic.Pointer[map[string]string]{}, told: false, stopped: atomic.Bool{}, gone: false}
		n.plugins[pluginID] = p
	}
	return p
}

// of is the names a person gave the connections of a plugin, by connection ID: a map nothing may change, and nil when there are none.
// It says what the plugin's start read and what a change has saved since: it takes no lock that a write holds and touches no disk, so
// a list never waits.
func (n *connectionNames) of(pluginID string) map[string]string {
	if p := n.existing(pluginID); p != nil {
		if shown := p.shown.Load(); shown != nil {
			return *shown
		}
	}
	return nil
}

// start reads a plugin's names when the plugin starts, before the first list of its connections, and accepts writes for it again.
func (n *connectionNames) start(pluginID string) {
	p := n.pluginOf(pluginID)
	p.stopped.Store(false)
	p.mu.Lock()
	defer p.mu.Unlock()
	p.gone = false
	n.readLocked(p, pluginID)
}

// settle is what the stop of a plugin does: it refuses every write that has not begun, and waits for the one that has, so that none is
// writing under the store when the plugin's update moves it. A disk that hangs does not hold the stop up: the wait is given up after
// quitWait.
func (n *connectionNames) settle(pluginID string) {
	p := n.existing(pluginID)
	if p == nil {
		return
	}
	p.stopped.Store(true)
	n.within("the stop of the plugin", func() {
		// A write that began before the flag was set holds the lock: this ends when it has.
		p.mu.Lock()
		defer p.mu.Unlock()
	})
}

// erase is what an uninstall does: the plugin's names go, in memory and on disk, after any write that is running, and the plugin
// stays marked gone until it starts again, so that no write that was waiting for the lock puts the file back.
func (n *connectionNames) erase(pluginID string) error {
	p := n.existing(pluginID)
	if p == nil {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.gone = true
	p.shown.Store(nil)
	return n.removeFile(pluginID)
}

// within runs f and waits for it for the longest a stop may wait, and says whether it ended.
func (n *connectionNames) within(what string, f func()) bool {
	done := make(chan struct{})
	go func() {
		defer close(done)
		f()
	}()
	timer := time.NewTimer(n.quitWait)
	defer timer.Stop()
	select {
	case <-done:
		return true
	case <-timer.C:
		n.logger.Warnw(context.Background(), "saved connection names were still being written; the wait for them was given up", "waitedFor", what)
		return false
	}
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
// aside and counts as empty, and an entry of one that is good is left out when it is not a name; a failure to read is returned.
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
	names, leftOut, err := decodeConnectionNames(data, n.maxFileBytes)
	if err != nil {
		moved, quarantineErr := root.Quarantine(connectionNamesStoreName)
		if quarantineErr != nil {
			return nil, quarantineErr
		}
		n.logger.Warnw(context.Background(), "saved connection names could not be used; moved aside, and the source's names are shown",
			"pluginID", pluginID, "quarantine", moved, "errorClass", telemetryutil.ErrorClass(err))
		return empty, nil
	}
	if leftOut > 0 {
		n.logger.Warnw(context.Background(), "saved connection names held entries that are not names; they are left out and the others are shown",
			"pluginID", pluginID, "leftOut", leftOut)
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

// decodeConnectionNames is the names of a file, and how many entries were left out. The file as a whole must be what this version
// writes: one JSON object of its version, with no field of another, no more than limit bytes and no more than 4,096 names. An entry
// is kept when its connection ID is text and its name is exactly what a rename would have stored; the file may have been written by
// another version, or by hand.
func decodeConnectionNames(data []byte, limit int) (map[string]string, int, error) {
	if len(data) > limit {
		return nil, 0, errConnectionNamesFile
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var doc connectionNamesFile
	if err := decoder.Decode(&doc); err != nil {
		return nil, 0, err
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) || doc.Version != connectionNamesVersion || len(doc.Names) > maxConnectionNames {
		return nil, 0, errConnectionNamesFile
	}
	names := make(map[string]string, len(doc.Names))
	leftOut := 0
	for id, name := range doc.Names {
		canonical, err := canonicalConnectionName(name)
		if id == "" || !utf8.ValidString(id) || err != nil || canonical != name {
			leftOut++
			continue
		}
		names[id] = name
	}
	return names, leftOut, nil
}

// renameError is an error of a rename in the host's own words: its own title and a sentence a person can act on, and never the
// person's text. cause stays attached for the log and is not shown.
func renameError(code, title, sentence string, cause error) error {
	return &resourcev2.ResourceOperationError{Err: cause, Code: code, Title: title, Message: sentence, Suggestions: nil}
}

func nameNotAccepted(sentence string) error {
	return renameError("INVALID_REQUEST", nameNotAcceptedTitle, sentence, nil)
}

func nameNotSaved(sentence string, cause error) error {
	return renameError("UNAVAILABLE", nameNotSavedTitle, sentence, cause)
}

func tooManyNames() error {
	return renameError("RESOURCE_LIMIT", "Too many names", "Omniview keeps at most 4,096 connection names for one plugin. Reset a name to make room for another.", nil)
}

// canonicalConnectionName is what a person's text is kept as, or why it cannot be. See the comment at the head of the file for the rules.
func canonicalConnectionName(name string) (string, error) {
	if !utf8.ValidString(name) {
		return "", nameNotAccepted("A connection name must be valid text.")
	}
	name = norm.NFC.String(strings.TrimSpace(name))
	if utf8.RuneCountInString(name) > maxConnectionNameRunes {
		return "", nameNotAccepted("A connection name is 120 characters at most.")
	}
	shows := false
	for _, r := range name {
		switch {
		case unicode.IsControl(r), r == '\u2028', r == '\u2029', isFormatCharacter(r):
			return "", nameNotAccepted("A connection name is one line of text, with no tabs, line breaks or invisible formatting characters.")
		case showsAsText(r):
			shows = true
		}
	}
	if !shows {
		return "", nameNotAccepted("A connection name needs at least one character that shows.")
	}
	return name, nil
}

// isFormatCharacter says r is a format character that a name does not hold: the bidirectional controls, the zero-width space and
// the byte order mark, the word joiner, the tag characters and the rest of the Cf category, but not the zero-width joiner and
// non-joiner, which emoji and some scripts are written with.
func isFormatCharacter(r rune) bool {
	return unicode.Is(unicode.Cf, r) && r != '\u200c' && r != '\u200d'
}

// showsAsText says r is a character that is seen when it is drawn: a letter, a number, a punctuation mark or a symbol, other than
// the ones that draw as nothing (the Hangul fillers, the blank braille pattern and the rest of the default-ignorable ones).
func showsAsText(r rune) bool {
	return (unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.IsPunct(r) || unicode.IsSymbol(r)) &&
		r != '\u2800' && !unicode.Is(unicode.Other_Default_Ignorable_Code_Point, r)
}

// set gives a connection of a plugin the name, or takes the name away when it is empty, and says whether anything changed. The
// plugin must list the connection (listed), or the name must be one that is kept and is being taken away. The change is in the file
// before it is in the list: a write that fails changes nothing.
func (n *connectionNames) set(pluginID, connectionID, name string, listed func() bool) (bool, error) {
	p := n.pluginOf(pluginID)
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.stopped.Load() || p.gone {
		return false, apperror.PluginNotFound(pluginID)
	}
	n.readLocked(p, pluginID)
	shown := p.shown.Load()
	if shown == nil {
		return false, nameNotSaved("The names saved earlier could not be read, so none can be changed now. Check that Omniview's data folder can be read, then try again.", nil)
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
		return false, tooManyNames()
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
		return tooManyNames()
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
	return nameNotSaved("Omniview could not save the name in its data folder. Check that the disk has room and that the folder can be written to, then try again.", err)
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

// GetDisplayedConnection is GetConnection as a window reads it: the connection says the name a person gave it. The bound GetConnection
// is this one. GetConnection itself, which the plugin contexts are built from, says the source's name.
func (c *controller) GetDisplayedConnection(ctx context.Context, pluginID, connectionID string) (types.Connection, error) {
	connection, err := c.GetConnection(ctx, pluginID, connectionID)
	if err != nil {
		return connection, err
	}
	connection.Name = c.displayedName(pluginID, connection.ID, connection.Name)
	return connection, nil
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
// connection, or gives the source's own name back when name is empty. The name is kept in its canonical form (see the comment at the
// head of the file). It is kept by the host and is not sent to the plugin. Windows are told with the plugin's connection/sync event.
// It takes neither the profile lock nor the plugin lock, and changes nothing else of the connection.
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
		return nameNotAccepted("A connection ID is required to give a connection a name.")
	}
	if name != "" {
		canonical, err := canonicalConnectionName(name)
		if err != nil {
			return err
		}
		name = canonical
	}
	if _, err := c.getProvider(pluginID); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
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
