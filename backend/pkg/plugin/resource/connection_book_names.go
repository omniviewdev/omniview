package resource

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"strings"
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

// The names a person gave connections. The host says a name wherever it lists
// connections to a window, in place of the source's: the cache of a plugin's connections (connectionBook.connections) stays what the source
// said, and shown puts a name on a copy at each place a window is answered (the list reads, GetDisplayedConnection, the results of a
// start, a stop and a check, and the events that emitConnectionSync and emitConnectionStatus build). GetConnection, which plugin contexts
// are built from, never says a name: it is the person's text and goes to no plugin.
//
// shown is also where a connection loses how it signs in, which names a profile or a role, and what it was called before:
// neither is a page's to read.
//
// The file is connection-names-v1 in the plugin's store; connection_store.go says how it is read and changed.
const (
	// connectionNamesStoreName is the file of a plugin's store that holds the names a person gave its connections.
	connectionNamesStoreName = "connection-names-v1"
	// connectionNamesVersion is the version of the file's format; a file of another version is moved aside.
	connectionNamesVersion = 1
	// maxConnectionNameRunes is the longest name, in characters.
	maxConnectionNameRunes = 120
	// maxConnectionNameBytes is the longest text a rename reads, before it normalises it: normalising megabytes of text costs seconds.
	maxConnectionNameBytes = 4096

	nameNotAcceptedTitle = "Name not accepted"
	nameNotSavedTitle    = "The name could not be saved"
)

var errConnectionNamesFile = errors.New("connection names file is not what this version wrote")

// connectionNamesFile is the file of a plugin's store.
type connectionNamesFile struct {
	Version int               `json:"version"`
	Names   map[string]string `json:"names"`
}

// connectionNames is the names a person gave the connections of every plugin.
type connectionNames struct {
	*connectionStore[string]
}

func newConnectionNames(logger logging.Logger, storeFn func(pluginID string) (*appstate.ScopedRoot, error)) *connectionNames {
	return &connectionNames{newConnectionStore(logger, storeFn, storeKind[string]{
		file: connectionNamesStoreName, entries: "names", maxEntries: maxConnectionNames, maxBytes: maxConnectionNamesBytes,
		encode: func(names map[string]string) ([]byte, error) {
			return json.Marshal(connectionNamesFile{Version: connectionNamesVersion, Names: names})
		},
		decode: decodeConnectionNames, notSaved: nameNotSaved, tooMany: tooManyNames, hold: nil,
	})}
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

func nameNotSaved(cause error) error {
	if errors.Is(cause, errStoreUnread) {
		return renameError("UNAVAILABLE", nameNotSavedTitle,
			"The names saved earlier could not be read, so none can be changed now. Check that Omniview's data folder can be read, then try again.", nil)
	}
	return renameError("UNAVAILABLE", nameNotSavedTitle,
		"Omniview could not save the name in its data folder. Check that the disk has room and that the folder can be written to, then try again.", cause)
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
// must list the connection (listed), or the name must be one that is kept and is being taken away.
func (n *connectionNames) set(ctx context.Context, pluginID, connectionID, name string, listed func() bool) (bool, error) {
	_, changed, err := n.replace(ctx, pluginID, connectionID, name, nil, listed)
	return changed, err
}

// replace is set, and answers the name that was kept too, empty for none. With only, it changes nothing unless that is the name.
func (n *connectionNames) replace(
	ctx context.Context, pluginID, connectionID, name string, only *string, listed func() bool,
) (string, bool, error) {
	var was string
	changed, err := n.change(ctx, pluginID, func(names map[string]string) (map[string]string, bool, error) {
		var kept bool
		was, kept = names[connectionID]
		if !listed() && (name != "" || !kept) {
			return nil, false, apperror.ConnectionNotFound(pluginID, connectionID)
		}
		if was == name || (only != nil && was != *only) {
			return nil, false, nil
		}
		next := maps.Clone(names)
		if name == "" {
			delete(next, connectionID)
		} else {
			next[connectionID] = name
		}
		return next, true, nil
	})
	return was, changed, err
}

// displayed is a copy of src as a window reads it (shown). It never changes src, which is the cache or a snapshot of it.
func (b *connectionBook) displayed(pluginID string, src []types.Connection) []types.Connection {
	out := make([]types.Connection, len(src))
	for i, connection := range src {
		out[i] = b.shown(pluginID, connection)
	}
	return out
}

// shown is connection as a window reads it: under the name a person gave it, and without what no window reads (forWindow).
func (b *connectionBook) shown(pluginID string, connection types.Connection) types.Connection {
	connection.Name = b.displayedName(pluginID, connection.ID, connection.Name)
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
func (b *connectionBook) displayedName(pluginID, connectionID, sourceName string) string {
	if name, named := b.identities.names.of(pluginID)[connectionID]; named {
		return name
	}
	return sourceName
}

// connectionNameOf is the name a window says for a connection the host lists, and empty when it lists none by the id. It reads the cache a listing is made
// from, and asks nothing of the plugin.
func (b *connectionBook) connectionNameOf(pluginID, connectionID string) string {
	b.connsMu.RLock()
	listed := b.connections[pluginID]
	b.connsMu.RUnlock()
	for _, connection := range listed {
		if connection.ID == connectionID {
			return b.displayedName(pluginID, connection.ID, connection.Name)
		}
	}
	return ""
}

// connectionNamesOf is what a window calls every listed connection of a plugin, by id.
func (b *connectionBook) connectionNamesOf(pluginID string) map[string]string {
	b.connsMu.RLock()
	listed := b.connections[pluginID]
	b.connsMu.RUnlock()
	names := make(map[string]string, len(listed))
	for _, connection := range listed {
		names[connection.ID] = b.displayedName(pluginID, connection.ID, connection.Name)
	}
	return names
}

// displayedStatus is the answer of a start or a check as a window reads it.
func (b *connectionBook) displayedStatus(pluginID string, status types.ConnectionStatus) types.ConnectionStatus {
	if status.Connection != nil {
		connection := b.shown(pluginID, *status.Connection)
		status.Connection = &connection
	}
	return status
}

// GetDisplayedConnection is GetConnection as a window reads it (shown). The bound GetConnection is this one. GetConnection itself,
// which the plugin contexts are built from, says what the source says.
func (b *connectionBook) GetDisplayedConnection(ctx context.Context, pluginID, connectionID string) (types.Connection, error) {
	connection, err := b.GetConnection(ctx, pluginID, connectionID)
	if err != nil {
		return connection, err
	}
	return b.shown(pluginID, connection), nil
}

// emitConnectionSync tells every window that the connections of a plugin changed, with the list as a window reads it. It is the only
// place that builds the payload, from the cache and the names as they are when it emits and under syncMu, so that of two events the
// later never says less than the earlier did: the event of a rename, of a refresh of the source and of a start cannot cross. The
// derived store's connection entities follow the same list, in the same order.
func (b *connectionBook) emitConnectionSync(pluginID string) {
	b.syncMu.Lock()
	defer b.syncMu.Unlock()
	displayed := b.displayed(pluginID, b.getConnections(pluginID))
	b.emitter.Emit(pluginID+"/connection/sync", displayed)
	b.connectionsChanged()
	b.identities.style(pluginID, displayed)
	// The list that was just told is the host's list of the plugin's connections: the host environment records it, as a window shows it.
	b.history().connectionsListed(pluginID)
}

// emitConnectionStatus tells every window that a connection's status changed, naming it as a window does.
func (b *connectionBook) emitConnectionStatus(payload ConnectionStatusPayload) {
	payload.Name = b.displayedName(payload.PluginID, payload.ConnectionID, payload.Name)
	// What is noted as told is in the order it is sent: crossed, a late failure would follow a connected that stays noted,
	// and the next start would not tell the windows.
	b.statusMu.Lock()
	turned := b.noteToldStatus(payload.PluginID, payload.ConnectionID, payload.Status)
	b.emitter.Emit(EventConnectionStatus, payload)
	b.statusMu.Unlock()
	if turned {
		b.evidence.tellShown(payload.PluginID)
	}
	b.connectionsChanged()
}

// noteToldStatus keeps whether the windows are told that a connection is connected, and says whether they were told otherwise before.
func (b *connectionBook) noteToldStatus(pluginID, connectionID, status string) bool {
	b.generations.pluginsMu.Lock()
	defer b.generations.pluginsMu.Unlock()
	state, connected := b.generations.plugins[pluginID], status == string(types.ConnectionStatusConnected)
	if state == nil || state.toldConnected[connectionID] == connected {
		return false
	}
	if !connected {
		delete(state.toldConnected, connectionID)
		return true
	}
	if state.toldConnected == nil {
		state.toldConnected = make(map[string]bool)
	}
	state.toldConnected[connectionID] = true
	return true
}

// windowsToldConnected says that the last the windows were told of a connection is that it is connected.
func (b *connectionBook) windowsToldConnected(pluginID, connectionID string) bool {
	b.generations.pluginsMu.RLock()
	defer b.generations.pluginsMu.RUnlock()
	state := b.generations.plugins[pluginID]
	return state != nil && state.toldConnected[connectionID]
}

func (b *connectionBook) connectionsChanged() {
	b.viewOwners.connectionsChanged()
	if changed := b.connectionsObserver.Load(); changed != nil {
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

// DisplayedConnectionName is what a window calls a connection that its plugin calls source. It answers from memory.
func DisplayedConnectionName(ctrl Controller, pluginID, connectionID, source string) string {
	if implementation, ok := ctrl.(*controller); ok {
		return implementation.displayedName(pluginID, connectionID, source)
	}
	return source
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
func (b *connectionBook) RenameConnection(ctx context.Context, pluginID, connectionID, name string) error {
	ctx, end := h3StartOperation(
		ctx,
		"resource.RenameConnection",
		attribute.String("plugin_id", pluginID),
		telemetryutil.ConnectionID(connectionID),
	)
	target := invocation.Target{Provider: pluginID, Connection: connectionID, ResourceType: "", Object: "", Action: "", Scope: nil}
	ctx, err := b.generations.admit(ctx, "resource.RenameConnection", target)
	if err == nil {
		// A rename that took effect says so, whatever became of its request after: finishResource would call it a failure.
		if err = b.renameConnection(ctx, pluginID, connectionID, name); err != nil {
			finishResource(ctx, &err)
		}
	}
	end(&err)
	return err
}

// acceptedConnectionName is what a person's text is kept as (canonicalConnectionName). Empty is the source's own name, and stays empty.
func acceptedConnectionName(name string) (string, error) {
	if name == "" {
		return "", nil
	}
	return canonicalConnectionName(name)
}

// renameConnection is RenameConnection once the call is admitted.
func (b *connectionBook) renameConnection(ctx context.Context, pluginID, connectionID, name string) error {
	if connectionID == "" || !utf8.ValidString(connectionID) {
		return nameNotAccepted("A connection ID is required to give a connection a name.")
	}
	name, err := acceptedConnectionName(name)
	if err != nil {
		return err
	}
	if err = b.identities.running(pluginID); err != nil {
		return err
	}
	changed, err := b.identities.names.set(ctx, pluginID, connectionID, name, b.identities.listed(pluginID, connectionID))
	if errors.Is(err, errStoreStopped) {
		return pluginRestarting(pluginID)
	}
	if err != nil || !changed {
		return err
	}
	b.identities.tellRenamed(pluginID)
	return nil
}

// tellRenamed tells that a name changed: who keeps the names that the host says, and then the windows. Every way of naming a connection ends here.
func (i *connectionIdentities) tellRenamed(pluginID string) {
	if i.book.evidence.renamed != nil {
		i.book.evidence.renamed(pluginID)
	}
	i.book.emitConnectionSync(pluginID)
}
