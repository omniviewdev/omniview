package hostgraph

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

// ConnectionType is the type of the connections of the host in the host environment, and the name of the writer that records them.
const ConnectionType = Prefix + "connection"

// The labels of a connection, and the dimensions of its scope.
const (
	// LabelPlugin is the label that names the plugin that serves the connection.
	LabelPlugin = "plugin"
	// LabelName is the label that holds the name a person sees for the connection.
	LabelName = "name"
	// ScopePlugin is a dimension of the scope of a connection: its plugin.
	ScopePlugin = "plugin"
	// LabelDamagedBinding is the label, "true", of a connection whose record of bindings cannot be read.
	LabelDamagedBinding = "damagedBinding"
	// ScopeConnection is the other: the connection itself. A connection is a population of its own, so that what a caller may read of the host is decided for each connection
	// and not for each plugin: the person's switch of one connection ends the reading of its node and its keys at once, and the history of that node is read by nobody.
	ScopeConnection = "connection"
)

// The bounds on what the writer lists. A connection beyond either is not recorded: it has no node, no population and no key in the history, and [Marks.OverCap] counts it.
// Each connection is a population, and a read holds at most [graphhistory.MaxAllow] of them, so the host records a few hundred and no more.
const (
	// MaxPerPlugin is the most connections the host records of one plugin.
	MaxPerPlugin = 128
	// MaxRecorded is the most connections the host records in all.
	MaxRecorded = 256
)

// The relationship of a connection to the credential bound to one of its slots, and the origin of those edges.
const (
	relAuthenticatesWith = "authenticates_with"
	bindingOrigin        = "connection/binding"
)

// Binding is the credential that a slot of a connection is bound to.
type Binding struct {
	Slot       string
	Credential string
}

// ConnectionScope returns the scope key of the population of a connection of a plugin.
func ConnectionScope(plugin, connection string) string {
	return graphhistory.ScopeKey([]graphhistory.ScopeEntry{{Dimension: ScopePlugin, Value: plugin}, {Dimension: ScopeConnection, Value: connection}})
}

// ConnectionOf returns the plugin and the connection that a scope key of the connection type names, and reports false for a scope that is none of them.
func ConnectionOf(scope string) (string, string, bool) {
	entries, err := graphhistory.ParseScopeKey(scope)
	if err != nil || len(entries) != 2 || entries[0].Dimension != ScopeConnection || entries[1].Dimension != ScopePlugin {
		return "", "", false
	}
	return entries[1].Value, entries[0].Value, true
}

// Connection is one connection of the host as its writer records it: what the host knows of it and shows a person, and nothing that a credential is made of.
type Connection struct {
	// ID is the identifier of the connection in its plugin.
	ID string
	// Name is the name a person sees for the connection.
	Name string
	// Keys identify what the connection reaches, each written as its kind writes it: the origin and the certificate authority of the cluster of a connection to a cluster, the account
	// of a connection to an account. They come from two sources. The keys that the plugin lists with the connection from its own configuration exist whether or not the connection
	// is connected, so they are listed always. The keys that the plugin declares in its catalog exist while the connection is connected, so they are listed then. A key that both give is
	// one. The source puts the configured keys first, so that they are the ones inside the bound when there are more keys than a node holds. The connection holds each, and refers to none,
	// so that it and what it reaches are one thing seen twice. A key that refers to a value is left out, as is one the history cannot hold.
	Keys []graphhistory.Key
	// References are the values that the connection refers to and does not hold: what its configuration says it signs in with. Each names its relationship; one that names none is left out, as is one
	// the history cannot hold. They are inside the bound of a node after the keys that it holds.
	References []graphhistory.Key
	// Withheld counts the keys that the source left out of Keys because their kind is sensitive and the host had no key to hash a value with (the key custody was not available): a plain value is never sent.
	Withheld int
	// Refused counts the keys that the plugin listed from its own configuration and the source left out of Keys because the table of core kinds refuses them: a kind that is not a core kind,
	// or a value that its kind does not accept.
	Refused int
	// Bindings are the credentials bound to the slots of the connection, and BindingsKnown says that the host knows them all: while
	// it does not, what was recorded of them is left as it was. DamagedBinding says that the record of them cannot be read. The
	// source gives the bindings in the order of the slots, so that a connection that did not change is not written again.
	Bindings       []Binding
	BindingsKnown  bool
	DamagedBinding bool
}

// PluginConnections is what the host knows of the connections of one plugin.
type PluginConnections struct {
	Plugin string
	// Total is how many connections the host records of the plugin: the ones the person records, which may be more than Connections holds.
	Total int
	// Connections are the connections the host records of the plugin, at most the limit the writer asked for: the first by identifier, whatever order the plugin lists them
	// in, so that which of them are inside a bound never depends on when the plugin listed.
	Connections []Connection
	// Removed says that the plugin is gone for good, as when it was uninstalled: the writer closes every connection it listed of the plugin before this call, those the
	// plugin lists again too. A plugin that came back before the writer was told is returned a second time, as one that is listed, and its connections are then new. A plugin
	// that is only stopped is not among the plugins the source returns, and what was recorded of its connections stays as it was last seen.
	Removed bool
}

// Source says what the host knows of the connections of its plugins: those whose list it knows, or the one the topic names (a plugin) when the topic is not empty, each with
// at most limit of its recorded connections, the first by identifier. A plugin whose list the host does not know is not among them.
type Source func(topic string, limit int) []PluginConnections

// Installed says which plugins are installed: those the host knows of, whether they run or not, and whether it knows them yet. It does not before the plugin system has
// initialized, and until it does the writer closes the connections of no plugin that does not run: a plugin that has not started is no plugin that is gone.
type Installed func() (map[string]struct{}, bool)

// entry is a connection the writer may list: its scope, its node, and how many keys the source left out of it, by why.
type entry struct {
	scope    string
	member   graphhistory.Upsert
	withheld int
	refused  int
}

// heard is what the writer holds of a plugin whose list the host knows: the connections it may list, the first by identifier, and how many the person records in all.
type heard struct {
	total   int
	entries []entry
}

// pick is a connection that is inside the bounds, and the plugin it belongs to.
type pick struct {
	plugin string
	entry  entry
}

// ConnectionWriter is the writer of the connections of the host: one node for each connection, named "<plugin>/<connection id>", in a population of its own whose scope names the
// plugin and the connection, with the plugin and the name a person sees as labels and the keys that identify what it reaches as keys it holds. Its topic is the plugin, so that a
// change of one plugin's list is listed for that plugin and no other.
//
// Which connections are inside the bounds ([MaxPerPlugin] of a plugin, [MaxRecorded] in all) is decided from what the writer holds of every plugin that runs, in the order of
// the plugin and then of the connection, and never by who listed first: a plugin that lists later takes the places of the connections after it, and a plugin that lists fewer
// gives its places to the connections that were cut, whatever the topic of the call. A connection that is outside, that the plugin no longer lists or that the person no longer
// records is ended, as are all the connections of a plugin that was uninstalled, whether it was while the host ran or while it did not: the writer is told what the history holds
// from the runs before ([ConnectionWriter.Remembers]), and ends what no plugin that is installed lists any more. A plugin that is not running is not vouched for: what was
// recorded of its connections stays as it was last seen, and is read by nobody until the plugin lists again, or is found to be gone.
type ConnectionWriter struct {
	source    Source
	installed Installed

	// mu guards the fields below and nothing else.
	mu sync.Mutex
	// plugins holds what the writer heard of each plugin that runs and whose list the host knows.
	plugins map[string]heard
	// listed holds the plugin of each scope the writer listed and has not ended.
	listed map[string]string
	// withheld and refused hold, for each scope listed, how many keys the source left out of it, by why, and over how many recorded connections are outside the bounds.
	withheld map[string]int
	refused  map[string]int
	over     int
}

// NewConnectionWriter returns the writer of the connections of the host over a source and what it knows of the plugins that are installed.
func NewConnectionWriter(source Source, installed Installed) *ConnectionWriter {
	return &ConnectionWriter{
		source: source, installed: installed, mu: sync.Mutex{}, plugins: make(map[string]heard), listed: make(map[string]string), withheld: make(map[string]int), refused: make(map[string]int), over: 0,
	}
}

// Remembers takes in the connections the history holds a live node of, as connections the writer listed: it ends those that nothing lists now.
func (w *ConnectionWriter) Remembers(scopes []string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, scope := range scopes {
		if plugin, _, ok := ConnectionOf(scope); ok {
			if _, listed := w.listed[scope]; !listed {
				w.listed[scope] = plugin
			}
		}
	}
}

// Name is the type of the connections.
func (*ConnectionWriter) Name() string { return ConnectionType }

// Sensitivity is recorded: a connection holds a plugin, a name a person gave it and the keys of what it reaches. It never holds a credential.
func (*ConnectionWriter) Sensitivity() Sensitivity { return Recorded }

// Lists says what the host sees of the connections of the plugins the topic names, and of the other plugins what the bounds change: the connections that fall outside them are
// ended, and the ones that come inside are listed. What ends comes first.
func (w *ConnectionWriter) Lists(_ context.Context, topic string) ([]Listing, error) {
	// A topic with a "/" is another writer's, no plugin's: the source is not asked, so that nothing follows of it.
	if strings.Contains(topic, "/") {
		return nil, nil
	}
	// The source reaches into the host, so it is asked before the lock of the writer is taken, and never under it.
	named := w.source(topic, MaxPerPlugin)
	installed, known := w.installed()
	w.mu.Lock()
	defer w.mu.Unlock()
	gone := w.learn(topic, named)
	if known {
		w.leftBehind(gone, installed)
	}
	chosen := w.choose()
	var ended, unvouched, listed []Listing
	for _, scope := range slices.Sorted(maps.Keys(w.listed)) {
		plugin := w.listed[scope]
		_, running := w.plugins[plugin]
		_, inside := chosen[scope]
		_, removed := gone[plugin]
		switch {
		case removed, running && !inside:
			ended = append(ended, Listing{Scope: scope, Members: nil, Fate: Ended, Owner: ""})
		case !running && (topic == "" || topic == plugin):
			// A plugin that is not running is not vouched for: nothing is said of what it holds.
			unvouched = append(unvouched, Listing{Scope: scope, Members: nil, Fate: Unvouched, Owner: ""})
		}
	}
	for _, scope := range slices.Sorted(maps.Keys(chosen)) {
		each := chosen[scope]
		_, was := w.listed[scope]
		_, removed := gone[each.plugin]
		if topic == "" || topic == each.plugin || !was || removed {
			listed = append(listed, Listing{Scope: scope, Members: []graphhistory.Upsert{each.entry.member}, Fate: Listed, Owner: each.plugin})
		}
	}
	for _, listing := range ended {
		delete(w.listed, listing.Scope)
		delete(w.withheld, listing.Scope)
		delete(w.refused, listing.Scope)
	}
	for _, listing := range listed {
		each := chosen[listing.Scope]
		w.listed[listing.Scope], w.withheld[listing.Scope], w.refused[listing.Scope] = each.plugin, each.entry.withheld, each.entry.refused
	}
	return slices.Concat(ended, unvouched, listed), nil
}

// leftBehind adds to gone the plugins of which the writer holds a scope, that do not run and are not installed: they are gone for good, though no one said so while the host ran.
func (w *ConnectionWriter) leftBehind(gone, installed map[string]struct{}) {
	for _, plugin := range w.listed {
		if _, running := w.plugins[plugin]; running {
			continue
		}
		if _, present := installed[plugin]; !present {
			gone[plugin] = struct{}{}
		}
	}
}

// learn takes in what the source said of the plugins the topic names, and returns the plugins it said are gone for good. A plugin the source did not name is not running, or
// its list is not known: the writer holds nothing of it any more.
func (w *ConnectionWriter) learn(topic string, named []PluginConnections) map[string]struct{} {
	if topic == "" {
		clear(w.plugins)
	} else {
		delete(w.plugins, topic)
	}
	gone := make(map[string]struct{})
	for _, plugin := range named {
		switch {
		case plugin.Plugin == "":
		case plugin.Removed:
			gone[plugin.Plugin] = struct{}{}
		default:
			w.plugins[plugin.Plugin] = heard{total: max(plugin.Total, len(plugin.Connections)), entries: entriesOf(plugin)}
		}
	}
	return gone
}

// choose decides which connections are inside the bounds, from what the writer holds of the plugins that run, in the order of the plugin and then of the connection, and counts
// the recorded connections that are outside.
func (w *ConnectionWriter) choose() map[string]pick {
	chosen := make(map[string]pick)
	room := MaxRecorded
	w.over = 0
	for _, plugin := range slices.Sorted(maps.Keys(w.plugins)) {
		held := w.plugins[plugin]
		take := max(0, min(len(held.entries), MaxPerPlugin, room))
		for _, each := range held.entries[:take] {
			chosen[each.scope] = pick{plugin: plugin, entry: each}
		}
		room -= take
		w.over += max(0, held.total-take)
	}
	return chosen
}

// entriesOf returns the connections of a plugin that the history can hold, the first by identifier: a connection with no identifier is none, and one that is named twice is
// one.
func entriesOf(plugin PluginConnections) []entry {
	entries := make([]entry, 0, len(plugin.Connections))
	named := make(map[string]struct{}, len(plugin.Connections))
	for _, connection := range plugin.Connections {
		member, ok := memberOf(plugin.Plugin, connection)
		scope := ConnectionScope(plugin.Plugin, connection.ID)
		if _, twice := named[scope]; !ok || twice {
			continue
		}
		named[scope] = struct{}{}
		entries = append(entries, entry{scope: scope, member: member, withheld: connection.Withheld, refused: connection.Refused})
	}
	slices.SortFunc(entries, func(a, b entry) int { return cmp.Compare(a.member.Name, b.member.Name) })
	return entries
}

// Marks counts the connections the writer left out for its bounds, as they stand, and the keys it was told were withheld or refused. It counts only what it listed: a connection that
// the person does not record, or that is outside the bounds, is none of the counts.
func (w *ConnectionWriter) Marks() Marks {
	w.mu.Lock()
	defer w.mu.Unlock()
	marks := Marks{OverCap: w.over, Withheld: 0, Invalid: 0, KeysRefused: 0}
	for _, count := range w.withheld {
		marks.Withheld += count
	}
	for _, count := range w.refused {
		marks.KeysRefused += count
	}
	return marks
}

// Keyed returns the connections that the writer listed and has not ended, of the plugins that run, each that carries a key.
func (w *ConnectionWriter) Keyed() []Node {
	w.mu.Lock()
	defer w.mu.Unlock()
	var nodes []Node
	for _, plugin := range w.plugins {
		for i := range plugin.entries {
			each := &plugin.entries[i]
			if _, listed := w.listed[each.scope]; listed && len(each.member.Keys) > 0 {
				nodes = append(nodes, Node{Type: ConnectionType, Scope: each.scope, Name: each.member.Name, Keys: each.member.Keys})
			}
		}
	}
	return nodes
}

// memberOf is the node of a connection, which the history holds when the connection has an identifier.
func memberOf(plugin string, connection Connection) (graphhistory.Upsert, bool) {
	var none graphhistory.Upsert
	if connection.ID == "" {
		return none, false
	}
	labels, withheld := map[string]string{LabelPlugin: clamp(plugin)}, []string(nil)
	// A name with a control character is not text a person reads in a history: its key is kept, and its value is not.
	if name := clamp(connection.Name); graphhistory.ValidLabelValue(name) {
		labels[LabelName] = name
	} else {
		withheld = append(withheld, LabelName)
	}
	member := graphhistory.Upsert{
		Scope: "", Name: plugin + "/" + connection.ID, Incarnation: "", Keys: keysOf(connection.Keys, connection.References), Labels: labels, WithheldLabels: withheld,
		Attributes: nil, SourceRevision: "", EventTime: "", Edges: nil, EdgeOrigins: nil,
	}
	switch {
	case connection.DamagedBinding:
		labels[LabelDamagedBinding] = "true"
	case connection.BindingsKnown:
		member.EdgeOrigins, member.Edges = []string{bindingOrigin}, bindingEdges(connection.Bindings)
	}
	return member, true
}

// bindingEdges are the edges of a connection to the credentials of its slots, in the order the source gives them. They name
// their targets in no environment: the host fills in its own.
func bindingEdges(bindings []Binding) []graphhistory.Edge {
	var edges []graphhistory.Edge
	for _, binding := range bindings {
		if binding.Slot == "" || binding.Credential == "" {
			continue
		}
		edges = append(edges, graphhistory.Edge{
			Relationship: relAuthenticatesWith, Sense: graphhistory.SenseForward, Label: binding.Slot,
			Target: graphhistory.Ref{Environment: "", Type: CredentialType, Scope: CredentialScope(), Name: binding.Credential},
			Origin: bindingOrigin, Attributes: nil,
		})
	}
	return edges
}

// keysOf returns the keys of the node of a connection: those it holds and then those of the values it refers to, once each, that the history can hold, at most as many as a resource carries.
func keysOf(held, references []graphhistory.Key) []graphhistory.Key {
	var keys []graphhistory.Key
	add := func(listed []graphhistory.Key, refers bool) {
		for _, key := range listed {
			if len(keys) < graphhistory.MaxKeys && key.Refers() == refers && key.Validate() == nil && !slices.Contains(keys, key) {
				keys = append(keys, key)
			}
		}
	}
	add(held, false)
	add(references, true)
	return keys
}

// clamp returns as much of the text as a name of the history holds: valid text, cut at a character.
func clamp(text string) string {
	text = strings.ToValidUTF8(text, "")
	if len(text) <= graphhistory.MaxNameBytes {
		return text
	}
	cut := graphhistory.MaxNameBytes
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	return text[:cut]
}
