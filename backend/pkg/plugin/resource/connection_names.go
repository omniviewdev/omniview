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
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	"github.com/omniviewdev/omniview/internal/appstate"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/pkg/link"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

// The names a person gave connections; docs/ui-next/status/LH3a.md has the rules and the reasons. The host says a name wherever it lists
// connections to a window, in place of the source's: the cache of a plugin's connections (controller.connections) stays what the source
// said, and shown puts a name on a copy at each place a window is answered (the list reads, GetDisplayedConnection, the results of a
// start, a stop and a check, and the events that emitConnectionSync and emitConnectionStatus build). GetConnection, which plugin contexts
// are built from, never says a name: it is the person's text and goes to no plugin.
//
// shown is also where a connection loses how it signs in, which names a profile or a role, and what it was called before:
// neither is a page's to read.
//
// The file is connection-names-v1 in the plugin's store, written whole by writeStoreFile. A list reads pluginNames.shown and takes no lock
// a change holds. The holder of pluginNames.lock changes a plugin's file, and every change takes the same steps: wait for the lock until a
// deadline (the request's, or quitWait), see that the request is alive and the plugin runs, change the file, install the names, let go. No
// wait leaves a goroutine behind. A stop does not need the lock to count: it says so first, and a change that began before it is called
// off at the last moment before it replaces or removes the file.
const (
	// connectionNamesStoreName is the file of a plugin's store that holds the names a person gave its connections.
	connectionNamesStoreName = "connection-names-v1"
	// connectionNamesVersion is the version of the file's format; a file of another version is moved aside.
	connectionNamesVersion = 1
	// maxConnectionNames is the most names kept for one plugin.
	maxConnectionNames = 4096
	// maxConnectionNameRunes is the longest name, in characters.
	maxConnectionNameRunes = 120
	// maxConnectionNameBytes is the longest text a rename reads, before it normalises it: normalising megabytes of text costs seconds.
	maxConnectionNameBytes = 4096
	// maxConnectionNamesFileBytes is the largest file that is written or read.
	maxConnectionNamesFileBytes = 4 << 20
	// connectionNamesQuitWait is how long a stop, a start, a removal and an uninstall wait for a change that is running.
	connectionNamesQuitWait = 3 * time.Second

	nameNotAcceptedTitle = "Name not accepted"
	nameNotSavedTitle    = "The name could not be saved"
)

var (
	errConnectionNamesFile = errors.New("connection names file is not what this version wrote")
	// errNamesStopped says the plugin's backend has stopped: a change did not begin, or was called off before it touched the file.
	errNamesStopped = errors.New("the plugin's connection names are stopped")
)

// connectionNamesFile is the file of a plugin's store.
type connectionNamesFile struct {
	Version int               `json:"version"`
	Names   map[string]string `json:"names"`
}

// connectionNames is the names a person gave the connections of every plugin.
type connectionNames struct {
	mu      sync.Mutex
	plugins map[string]*pluginNames
	storeFn func(pluginID string) (*appstate.ScopedRoot, error)
	logger  logging.Logger
	// write replaces a file of a plugin's store with data, unless cancelled says the write is not wanted any more; tests replace it.
	write        func(root *appstate.ScopedRoot, name string, data []byte, cancelled func() bool) (committed bool, err error)
	maxFileBytes int
	// quitWait is how long a caller with no request of its own waits for the plugin's lock; tests lower it.
	quitWait time.Duration
}

func newConnectionNames(logger logging.Logger, storeFn func(pluginID string) (*appstate.ScopedRoot, error)) *connectionNames {
	return &connectionNames{
		mu: sync.Mutex{}, plugins: make(map[string]*pluginNames), storeFn: storeFn, logger: logger,
		write: writeStoreFileUnless, maxFileBytes: maxConnectionNamesFileBytes, quitWait: connectionNamesQuitWait,
	}
}

// pluginNames is what is kept for one plugin.
type pluginNames struct {
	// lock orders the plugin's file: its read, every change and its erasure, across their disk I/O. It is a one-slot semaphore rather
	// than a mutex so that a wait for it can end (acquire).
	lock chan struct{}
	// shown is what a list says: nil until the file has been read, and then a map that nothing changes after it is installed.
	shown atomic.Pointer[map[string]string]
	// stopped says the plugin's backend has stopped, and stops counts its stops: a change that began before a stop is called off, even
	// if the plugin has started again since. A stop sets both without the lock, so that it can always say so.
	stopped atomic.Bool
	stops   atomic.Uint64
	// told says a failed read of the file was reported, so that it is reported once. Guarded by lock.
	told bool
	// mu guards removed and is held for nothing else: no I/O under it, and no wait for lock. removed holds the connections whose removal
	// has not taken their names away yet (the plugin was stopped, or the file could not be saved).
	mu      sync.Mutex
	removed map[string]struct{}
}

// existing is the names of a plugin the host has heard of, or nil. It makes none: a list names whatever plugin it is asked about.
func (n *connectionNames) existing(pluginID string) *pluginNames {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.plugins[pluginID]
}

// pluginOf is the names of a plugin, made if there are none: a plugin that starts, and a rename or a removal for one, make them.
func (n *connectionNames) pluginOf(pluginID string) *pluginNames {
	n.mu.Lock()
	defer n.mu.Unlock()
	p := n.plugins[pluginID]
	if p == nil {
		p = new(pluginNames)
		p.lock = make(chan struct{}, 1)
		p.removed = make(map[string]struct{})
		n.plugins[pluginID] = p
	}
	return p
}

// acquire takes the plugin's lock, waiting until ctx ends; it answers ctx's error if ctx had ended. The caller lets go with release.
func (p *pluginNames) acquire(ctx context.Context) error {
	select {
	case p.lock <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		p.release()
		return err
	}
	return nil
}

func (p *pluginNames) release() { <-p.lock }

// overtaken says the plugin has stopped, or has stopped since a change began at stops: that change must not touch the file.
func (p *pluginNames) overtaken(stops uint64) bool {
	return p.stopped.Load() || p.stops.Load() != stops
}

// lockFor is acquire for a caller with no request: it waits for quitWait at most, and says in the log that it gave up.
func (n *connectionNames) lockFor(p *pluginNames, what string) error {
	ctx, cancel := context.WithTimeout(context.Background(), n.quitWait)
	defer cancel()
	err := p.acquire(ctx)
	if err != nil {
		n.logger.Warnw(context.Background(), "saved connection names were still being written; the wait for them was given up", "waitedFor", what)
	}
	return err
}

// of is the names a person gave the connections of a plugin, by connection ID: a map nothing may change, and nil when there are none.
// It says what the plugin's start read and what a change has saved since: it takes no lock that a change holds and touches no disk, so
// a list never waits.
func (n *connectionNames) of(pluginID string) map[string]string {
	if p := n.existing(pluginID); p != nil {
		if shown := p.shown.Load(); shown != nil {
			return *shown
		}
	}
	return nil
}

// start is what the start of a plugin does: it accepts changes for the plugin again, reads its names before the first list of its
// connections, and takes away the names of the connections that were removed while it was stopped. The first needs no lock. For the
// rest it waits for quitWait at most; a change that gets the lock later reads the file itself.
func (n *connectionNames) start(pluginID string) {
	p := n.pluginOf(pluginID)
	p.stopped.Store(false)
	if n.lockFor(p, "the start of the plugin") == nil {
		defer p.release()
		n.readLocked(p, pluginID, p.stops.Load())
		_ = n.flushLocked(p, pluginID)
	}
}

// settle is what the stop of a plugin does: it refuses every change that has not begun, calls off the one that is running before it
// touches the file, and waits for quitWait at most for the lock, so that no change is writing under the store when the plugin's update
// moves it. A disk that hangs does not hold the stop up.
func (n *connectionNames) settle(pluginID string) {
	if p := n.existing(pluginID); p != nil {
		p.stopped.Store(true)
		p.stops.Add(1)
		if n.lockFor(p, "the stop of the plugin") == nil {
			p.release()
		}
	}
}

// erase is what an uninstall does, after the stop: the plugin's names go, in memory and on disk, after any change that is running. An
// uninstall that waits for quitWait in vain is answered with an error, and is tried again.
func (n *connectionNames) erase(pluginID string) error {
	p := n.existing(pluginID)
	if p == nil {
		return nil
	}
	if err := n.lockFor(p, "the uninstall of the plugin"); err != nil {
		return err
	}
	defer p.release()
	p.shown.Store(nil)
	p.mu.Lock()
	clear(p.removed)
	p.mu.Unlock()
	return n.removeFile(pluginID, nil)
}

// readLocked reads the plugin's file unless that has succeeded already. The caller holds the lock, and stops is the count of stops at
// which its change began. A read that fails leaves the names unread, so that nothing is saved over a file that could not be read, and is
// reported once; one that the plugin's stop calls off before it moves the file aside is neither.
func (n *connectionNames) readLocked(p *pluginNames, pluginID string, stops uint64) {
	if p.shown.Load() != nil {
		return
	}
	names, err := n.read(pluginID, func() bool { return p.overtaken(stops) })
	if errors.Is(err, errNamesStopped) {
		return
	}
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
// aside, unless cancelled says the plugin has stopped, and counts as empty, and an entry of one that is good is left out when it is not
// a name; a failure to read is returned.
func (n *connectionNames) read(pluginID string, cancelled func() bool) (map[string]string, error) {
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
		if cancelled() {
			return nil, errNamesStopped
		}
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
// writes: one JSON object of its version, with no field of another, no more than limit bytes and no more than 4,096 names, and nested
// no deeper than the decoder reads (10,000 levels). An entry is kept when its connection ID is text and its name is a string that is
// exactly what a rename would have stored; the file may have been written by another version, or by hand, and an entry of another kind
// (a number, a list, null, a number out of range) costs it that entry and no other.
func decodeConnectionNames(data []byte, limit int) (map[string]string, int, error) {
	if len(data) > limit {
		return nil, 0, errConnectionNamesFile
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var doc struct {
		Version int                        `json:"version"`
		Names   map[string]json.RawMessage `json:"names"`
	}
	if err := decoder.Decode(&doc); err != nil {
		return nil, 0, err
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) || doc.Version != connectionNamesVersion || len(doc.Names) > maxConnectionNames {
		return nil, 0, errConnectionNamesFile
	}
	names := make(map[string]string, len(doc.Names))
	leftOut := 0
	for id, raw := range doc.Names {
		var name string
		_ = json.Unmarshal(raw, &name) // a value of another kind is not a name, and no name is empty
		if canonical, err := canonicalConnectionName(name); id == "" || !utf8.ValidString(id) || err != nil || canonical != name {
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

// pluginRestarting is what a rename says when its plugin has stopped: it is restarting, and the name can be given in a moment.
func pluginRestarting(pluginID string) error {
	return renameError("UNAVAILABLE", "Plugin is restarting", pluginID+" is restarting; try again in a moment.", nil)
}

// canonicalConnectionName is what a person's text is kept as, or why it cannot be: trimmed, in Unicode normal form C, at most 120
// characters after that, on one line, with no control character, no bidirectional control and no other format character (a zero-width
// joiner and non-joiner stay, for emoji and for the scripts that need them), and with at least one character that shows (U+3164 or
// U+2800 alone, or nothing but spaces and marks, is refused).
func canonicalConnectionName(name string) (string, error) {
	// Before anything reads the text: normalising a name of megabytes costs seconds.
	if len(name) > maxConnectionNameBytes {
		return "", nameNotAccepted("A connection name is 120 characters at most.")
	}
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

// set gives a connection of a plugin the name, or takes the name away when it is empty, and says whether anything changed. The plugin
// must list the connection (listed), or the name must be one that is kept and is being taken away. A write that fails changes nothing. It
// answers errNamesStopped when the plugin has stopped, or stops before the file is replaced, and the request's error when it ended first.
// The removals recorded before it looks at the list are done first, and a failure to do them is its failure.
func (n *connectionNames) set(ctx context.Context, pluginID, connectionID, name string, listed func() bool) (bool, error) {
	p := n.pluginOf(pluginID)
	if err := p.acquire(ctx); err != nil {
		return false, err
	}
	defer p.release()
	stops := p.stops.Load()
	if p.overtaken(stops) {
		return false, errNamesStopped
	}
	// A connection that has come back is named by this rename and not taken away by a removal that was waiting.
	if err := n.flushLocked(p, pluginID); err != nil {
		return false, err
	}
	n.readLocked(p, pluginID, stops)
	shown := p.shown.Load()
	if shown == nil {
		if p.overtaken(stops) {
			return false, errNamesStopped
		}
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
	next := maps.Clone(names)
	if name == "" {
		delete(next, connectionID)
	} else {
		next[connectionID] = name
	}
	err := n.commitLocked(p, pluginID, stops, next)
	return err == nil, err
}

// commitLocked makes next the plugin's names: in the file, and then in what a list says, unless the plugin has stopped since a change
// that began at stops did. The caller holds the lock.
func (n *connectionNames) commitLocked(p *pluginNames, pluginID string, stops uint64, next map[string]string) error {
	if len(next) > maxConnectionNames {
		return tooManyNames()
	}
	if err := n.persist(pluginID, next, func() bool { return p.overtaken(stops) }); err != nil {
		return err
	}
	p.shown.Store(&next)
	return nil
}

// forget records that the removal of a connection has committed: its name goes at the next flush. It does no I/O and waits for no lock
// that is held across I/O, so the profile lock can be held while it runs.
func (n *connectionNames) forget(pluginID, connectionID string) {
	p := n.pluginOf(pluginID)
	p.mu.Lock()
	defer p.mu.Unlock()
	p.removed[connectionID] = struct{}{}
}

// flush takes the names of the removed connections away, if it can: it waits for the plugin's lock for quitWait at most. What it cannot
// do now (the plugin is stopped, a write that hangs holds the lock, the file could not be saved) is done by the next flush, which a
// plugin's start, every removal and every rename make. A name that is left is only what a connection with that ID will be called if one
// comes back.
func (n *connectionNames) flush(pluginID string) {
	p := n.pluginOf(pluginID)
	if n.lockFor(p, "the removal of a connection") == nil {
		defer p.release()
		_ = n.flushLocked(p, pluginID)
	}
}

// flushLocked is flush with the lock held: it saves the names without those of the removed connections, if the plugin runs, and then
// forgets the removals it saw (one that came in meanwhile stays). A save that fails is logged and answered, and leaves them all.
func (n *connectionNames) flushLocked(p *pluginNames, pluginID string) error {
	stops := p.stops.Load()
	p.mu.Lock()
	pending := maps.Clone(p.removed)
	p.mu.Unlock()
	if p.overtaken(stops) || len(pending) == 0 {
		return nil
	}
	n.readLocked(p, pluginID, stops)
	shown := p.shown.Load()
	if shown == nil {
		return nil
	}
	next := maps.Clone(*shown)
	for id := range pending {
		delete(next, id)
	}
	if len(next) < len(*shown) {
		if err := n.commitLocked(p, pluginID, stops, next); err != nil {
			n.logger.Warnw(context.Background(), "the names of removed connections could not be erased from the saved connection names",
				"pluginID", pluginID, "errorClass", telemetryutil.ErrorClass(err))
			return err
		}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	for id := range pending {
		delete(p.removed, id)
	}
	return nil
}

// persist makes names the file of the plugin's store: all of it, or no file for no names. A change that cancelled calls off, before the
// file is replaced or removed, changes nothing and answers errNamesStopped.
func (n *connectionNames) persist(pluginID string, names map[string]string, cancelled func() bool) error {
	if len(names) == 0 {
		return connectionNamesFailure(n.removeFile(pluginID, cancelled))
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
	committed, writeErr := n.write(root, connectionNamesStoreName, data, cancelled)
	if committed {
		return nil
	}
	if errors.Is(writeErr, errStoreWriteCancelled) {
		return errNamesStopped
	}
	return connectionNamesFailure(writeErr)
}

// removeFile removes the file of a plugin, unless cancelled (when it is not nil) says the plugin has stopped. A plugin whose store is
// gone has nothing left to remove.
func (n *connectionNames) removeFile(pluginID string, cancelled func() bool) error {
	root, err := n.storeFn(pluginID)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if cancelled != nil && cancelled() {
		return errNamesStopped
	}
	if err = root.Remove(connectionNamesStoreName); err != nil && !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, os.ErrClosed) {
		return err
	}
	return nil
}

// connectionNamesFailure is the error of a write that failed, in the host's own words: the cause stays attached for the log. A stop is
// not a failure.
func connectionNamesFailure(err error) error {
	if err == nil || errors.Is(err, errNamesStopped) {
		return err
	}
	return nameNotSaved("Omniview could not save the name in its data folder. Check that the disk has room and that the folder can be written to, then try again.", err)
}

// displayed is a copy of src as a window reads it (shown). It never changes src, which is the cache or a snapshot of it.
func (c *controller) displayed(pluginID string, src []types.Connection) []types.Connection {
	out := make([]types.Connection, len(src))
	for i, connection := range src {
		out[i] = c.shown(pluginID, connection)
	}
	return out
}

// shown is connection as a window reads it: under the name a person gave it, and without what no window reads (forWindow).
func (c *controller) shown(pluginID string, connection types.Connection) types.Connection {
	connection.Name = c.displayedName(pluginID, connection.ID, connection.Name)
	forWindow(&connection)
	return connection
}

// forWindow takes out of connection what no window reads: how it signs in, the keys of what it reaches, where a profile's
// name and a role's ARN are, and what it was called before.
func forWindow(connection *types.Connection) {
	connection.SignIn, connection.Keys, connection.FormerIDs, connection.Target = nil, nil, nil, ""
	connection.UnpromptedSignIn = ""
}

// displayedName is the name a window says for a connection: the person's if there is one, else sourceName.
func (c *controller) displayedName(pluginID, connectionID, sourceName string) string {
	if name, named := c.names.of(pluginID)[connectionID]; named {
		return name
	}
	return sourceName
}

// connectionNameOf is the name a window says for a connection the host lists, and empty when it lists none by the id. It reads the cache a listing is made
// from, and asks nothing of the plugin.
func (c *controller) connectionNameOf(pluginID, connectionID string) string {
	c.connsMu.RLock()
	listed := c.connections[pluginID]
	c.connsMu.RUnlock()
	for _, connection := range listed {
		if connection.ID == connectionID {
			return c.displayedName(pluginID, connection.ID, connection.Name)
		}
	}
	return ""
}

// connectionNamesOf is what a window calls every listed connection of a plugin, by id.
func (c *controller) connectionNamesOf(pluginID string) map[string]string {
	c.connsMu.RLock()
	listed := c.connections[pluginID]
	c.connsMu.RUnlock()
	names := make(map[string]string, len(listed))
	for _, connection := range listed {
		names[connection.ID] = c.displayedName(pluginID, connection.ID, connection.Name)
	}
	return names
}

// displayedStatus is the answer of a start or a check as a window reads it.
func (c *controller) displayedStatus(pluginID string, status types.ConnectionStatus) types.ConnectionStatus {
	if status.Connection != nil {
		connection := c.shown(pluginID, *status.Connection)
		status.Connection = &connection
	}
	return status
}

// GetDisplayedConnection is GetConnection as a window reads it (shown). The bound GetConnection is this one. GetConnection itself,
// which the plugin contexts are built from, says what the source says.
func (c *controller) GetDisplayedConnection(ctx context.Context, pluginID, connectionID string) (types.Connection, error) {
	connection, err := c.GetConnection(ctx, pluginID, connectionID)
	if err != nil {
		return connection, err
	}
	return c.shown(pluginID, connection), nil
}

// emitConnectionSync tells every window that the connections of a plugin changed, with the list as a window reads it. It is the only
// place that builds the payload, from the cache and the names as they are when it emits and under syncMu, so that of two events the
// later never says less than the earlier did: the event of a rename, of a refresh of the source and of a start cannot cross. The
// derived store's connection entities follow the same list, in the same order.
func (c *controller) emitConnectionSync(pluginID string) {
	c.syncMu.Lock()
	defer c.syncMu.Unlock()
	displayed := c.displayed(pluginID, c.getConnections(pluginID))
	c.emitter.Emit(pluginID+"/connection/sync", displayed)
	c.connectionsChanged()
	if c.visuals != nil {
		c.visuals.SetConnections(pluginID, visualConnections(displayed))
	}
	// The list that was just told is the host's list of the plugin's connections: the host environment records it, as a window shows it.
	c.graphIngest.Load().connectionsListed(pluginID)
}

// emitConnectionStatus tells every window that a connection's status changed, naming it as a window does.
func (c *controller) emitConnectionStatus(payload ConnectionStatusPayload) {
	payload.Name = c.displayedName(payload.PluginID, payload.ConnectionID, payload.Name)
	// What is noted as told is in the order it is sent: crossed, a late failure would follow a connected that stays noted,
	// and the next start would not tell the windows.
	c.statusMu.Lock()
	c.noteToldStatus(payload.PluginID, payload.ConnectionID, payload.Status)
	c.emitter.Emit(EventConnectionStatus, payload)
	c.statusMu.Unlock()
	c.connectionsChanged()
}

// noteToldStatus keeps whether the windows are told that a connection is connected.
func (c *controller) noteToldStatus(pluginID, connectionID, status string) {
	c.pluginsMu.Lock()
	defer c.pluginsMu.Unlock()
	state := c.plugins[pluginID]
	switch {
	case state == nil:
	case status != string(types.ConnectionStatusConnected):
		delete(state.toldConnected, connectionID)
	default:
		if state.toldConnected == nil {
			state.toldConnected = make(map[string]bool)
		}
		state.toldConnected[connectionID] = true
	}
}

// windowsToldConnected says that the last the windows were told of a connection is that it is connected.
func (c *controller) windowsToldConnected(pluginID, connectionID string) bool {
	c.pluginsMu.RLock()
	defer c.pluginsMu.RUnlock()
	state := c.plugins[pluginID]
	return state != nil && state.toldConnected[connectionID]
}

func (c *controller) connectionsChanged() {
	if changed := c.connectionsObserver.Load(); changed != nil {
		(*changed)()
	}
}

// ListedConnections are the ids of the connections that the host lists of each plugin, read from its own lists: no
// plugin is asked.
func ListedConnections(ctrl Controller) map[string][]string {
	implementation, ok := ctrl.(*controller)
	if !ok {
		return nil
	}
	implementation.connsMu.RLock()
	defer implementation.connsMu.RUnlock()
	out := make(map[string][]string, len(implementation.connections))
	for plugin, listed := range implementation.connections {
		ids := make([]string, len(listed))
		for i := range listed {
			ids[i] = listed[i].ID
		}
		out[plugin] = ids
	}
	return out
}

// SignInValues are the values that a connection holds from its plugin's configuration and those that it signs in with,
// of the core kinds, each in its normal form.
type SignInValues struct {
	Holds, Refers []link.ConnectionKey
}

// ListedSignIns is how the connections that the host lists sign in, by plugin and connection, for those that say it. It is
// read from the host's own lists and asks no plugin. It is for the host alone: a window is told nothing of it
// (forWindow), and a value can name a file of the person's.
func ListedSignIns(ctrl Controller) map[string]map[string]SignInValues {
	implementation, ok := ctrl.(*controller)
	if !ok {
		return nil
	}
	implementation.connsMu.RLock()
	defer implementation.connsMu.RUnlock()
	out := map[string]map[string]SignInValues{}
	for plugin, listed := range implementation.connections {
		for i := range listed {
			values := SignInValues{Holds: normalKeys(listed[i].Keys), Refers: normalKeys(signInKeys(listed[i]))}
			if len(values.Holds)+len(values.Refers) == 0 {
				continue
			}
			if out[plugin] == nil {
				out[plugin] = map[string]SignInValues{}
			}
			out[plugin][listed[i].ID] = values
		}
	}
	return out
}

// normalKeys are the keys of the core kinds among keys, each in its normal form, as a slice of its own.
func normalKeys(keys []link.ConnectionKey) []link.ConnectionKey {
	var out []link.ConnectionKey
	for _, key := range keys {
		if kind, known := link.Core().Lookup(key.Kind); known {
			if value, accepted := kind.Normalize(key.Value); accepted {
				out = append(out, link.ConnectionKey{Kind: kind.Name, Value: value})
			}
		}
	}
	return out
}

// PluginConnectionStates reads of one plugin what GetAllConnectionStates answers a window. A plugin that could not say
// its states is an error, so that no other's rows wait on it.
func PluginConnectionStates(ctx context.Context, ctrl Controller, pluginID string) ([]ConnectionState, error) {
	implementation, ok := ctrl.(*controller)
	if !ok {
		return nil, errors.New("connections are read on the host's resource controller")
	}
	read, err := implementation.DiscoverConnectionStates(ctx, pluginID)
	if err != nil {
		return nil, err
	}
	states, answered := read[pluginID]
	if !answered {
		return nil, errors.New("the plugin did not say the states of its connections")
	}
	return states, nil
}

// OnConnectionsChange has changed told whenever the windows are told that a connection, or the list of a plugin's, may
// be another. It must not block. The host has one such observer.
func OnConnectionsChange(ctrl Controller, changed func()) error {
	implementation, ok := ctrl.(*controller)
	if !ok {
		return errors.New("connections are observed on the host's resource controller")
	}
	implementation.connectionsObserver.Store(&changed)
	return nil
}

// RenameConnection gives a connection of a running plugin the name a person typed, which every window then says wherever it lists the
// connection, or gives the source's own name back when name is empty. The name is kept in its canonical form
// (canonicalConnectionName). It is kept by the host and is not sent to the plugin. Windows are told with the plugin's connection/sync
// event. It takes neither the profile lock nor the plugin lock, and changes nothing else of the connection.
func (c *controller) RenameConnection(ctx context.Context, pluginID, connectionID, name string) error {
	ctx, end := h3StartOperation(
		ctx,
		"resource.RenameConnection",
		attribute.String("plugin_id", pluginID),
		telemetryutil.ConnectionID(connectionID),
	)
	target := invocation.Target{Provider: pluginID, Connection: connectionID, ResourceType: "", Object: "", Action: "", Scope: nil}
	ctx, err := c.admit(ctx, "resource.RenameConnection", target)
	if err == nil {
		// A rename that took effect says so, whatever became of its request after: finishResource would call it a failure.
		if err = c.renameConnection(ctx, pluginID, connectionID, name); err != nil {
			finishResource(ctx, &err)
		}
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
		if p := c.names.existing(pluginID); p != nil && p.stopped.Load() {
			return pluginRestarting(pluginID)
		}
		return err
	}
	listed := func() bool {
		return slices.ContainsFunc(c.getConnections(pluginID), func(connection types.Connection) bool { return connection.ID == connectionID })
	}
	changed, err := c.names.set(ctx, pluginID, connectionID, name, listed)
	if errors.Is(err, errNamesStopped) {
		return pluginRestarting(pluginID)
	}
	if err != nil || !changed {
		return err
	}
	c.emitConnectionSync(pluginID)
	return nil
}
