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
	// ScopeConnection is the other: the connection itself. A connection is a population of its own, so that what a caller may read of the host is decided for each connection
	// and not for each plugin: the person's switch of one connection ends the reading of its node and its keys at once, and the history of that node is read by nobody.
	ScopeConnection = "connection"
)

// The bounds on what the writer lists. A connection beyond either is not recorded: it has no node, no population and no key in the history, and [Marks.OverCap] counts it.
// Each connection is a population, and a read holds at most [graphhistory.MaxAllow] of them, so the host records a few hundred and no more.
const (
	// MaxPerPlugin is the most connections the host records of one plugin: the first ones the person records, in the order the plugin lists them.
	MaxPerPlugin = 128
	// MaxRecorded is the most connections the host records in all.
	MaxRecorded = 256
)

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
	// Keys identify what the connection reaches, as its plugin declares them: the cluster of a connection to a cluster, the account of a connection to an account, each
	// written as its kind writes it. The connection holds each, and refers to none, so that it and what it reaches are one thing seen twice. A key that refers to a value
	// is left out, as is one the history cannot hold.
	Keys []graphhistory.Key
	// Withheld counts the keys that the source left out of Keys because their kind is sensitive: the history keeps no hash of a value yet, and a plain value is never sent.
	Withheld int
}

// PluginConnections is what the host knows of the connections of one plugin.
type PluginConnections struct {
	Plugin string
	// Total is how many connections the host records of the plugin: the ones the person records, which may be more than Connections holds.
	Total int
	// Connections are the connections the host records of the plugin, at most the limit the writer asked for, in the order the plugin lists them.
	Connections []Connection
	// Removed says that the plugin is gone for good, as when it was uninstalled: its connections are closed. A plugin that is only stopped is not among the plugins the source
	// returns, and what was recorded of its connections stays as it was last seen.
	Removed bool
}

// Source says what the host knows of the connections of its plugins: those whose list it knows, or the one the topic names (a plugin) when the topic is not empty, each with at
// most limit of its recorded connections. A plugin whose list the host does not know is not among them.
type Source func(topic string, limit int) []PluginConnections

// ConnectionWriter is the writer of the connections of the host: one node for each connection, named "<plugin>/<connection id>", in a population of its own whose scope names the
// plugin and the connection, with the plugin and the name a person sees as labels and the keys that identify what it reaches as keys it holds. Its topic is the plugin, so that a
// change of one plugin's list is listed for that plugin and no other.
//
// A connection that the person records is listed, and the first [MaxPerPlugin] of a plugin and [MaxRecorded] in all are: the others have no node. A connection that the plugin
// no longer lists, or that the person no longer records, is ended, as are all the connections of a plugin that was uninstalled. A plugin that is not running is not vouched for:
// what was recorded of its connections stays as it was last seen, and is read by nobody until the plugin lists again.
type ConnectionWriter struct {
	source Source

	// mu guards the fields below and nothing else.
	mu sync.Mutex
	// listed holds the plugin of each scope the writer listed and has not ended.
	listed map[string]string
	// over holds, for each plugin, how many of its recorded connections have no node, and withheld, for each scope, how many keys the source left out.
	over     map[string]int
	withheld map[string]int
}

// NewConnectionWriter returns the writer of the connections of the host over a source.
func NewConnectionWriter(source Source) *ConnectionWriter {
	return &ConnectionWriter{source: source, mu: sync.Mutex{}, listed: make(map[string]string), over: make(map[string]int), withheld: make(map[string]int)}
}

// Name is the type of the connections.
func (*ConnectionWriter) Name() string { return ConnectionType }

// Sensitivity is recorded: a connection holds a plugin, a name a person gave it and the keys of what it reaches. It never holds a credential.
func (*ConnectionWriter) Sensitivity() Sensitivity { return Recorded }

// Lists says what the host sees of the connections of the plugins the topic names.
func (w *ConnectionWriter) Lists(_ context.Context, topic string) ([]Listing, error) {
	// The source reaches into the host, so it is asked before the lock of the writer is taken, and never under it.
	plugins := w.source(topic, MaxPerPlugin)
	slices.SortFunc(plugins, func(a, b PluginConnections) int { return cmp.Compare(a.Plugin, b.Plugin) })
	called := make(map[string]struct{}, len(plugins))
	for _, plugin := range plugins {
		called[plugin.Plugin] = struct{}{}
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	room := MaxRecorded
	for _, plugin := range w.listed {
		if _, named := called[plugin]; !named {
			room--
		}
	}
	var listings []Listing
	for _, plugin := range plugins {
		if plugin.Plugin == "" {
			continue
		}
		if plugin.Removed {
			listings = w.end(listings, plugin.Plugin, nil)
			delete(w.over, plugin.Plugin)
			continue
		}
		kept := make(map[string]struct{}, len(plugin.Connections))
		budget := max(0, min(MaxPerPlugin, room))
		for _, connection := range plugin.Connections {
			scope := ConnectionScope(plugin.Plugin, connection.ID)
			member, ok := memberOf(plugin.Plugin, connection)
			if _, twice := kept[scope]; !ok || twice || len(kept) == budget {
				continue
			}
			kept[scope] = struct{}{}
			w.listed[scope], w.withheld[scope] = plugin.Plugin, connection.Withheld
			listings = append(listings, Listing{Scope: scope, Members: []graphhistory.Upsert{member}, Fate: Listed})
		}
		room -= len(kept)
		w.over[plugin.Plugin] = max(0, plugin.Total-len(kept))
		listings = w.end(listings, plugin.Plugin, kept)
	}
	// A plugin that the call did not name, and that the topic asks about, is not running: nothing is said of what it holds.
	for _, scope := range slices.Sorted(maps.Keys(w.listed)) {
		if _, named := called[w.listed[scope]]; !named && (topic == "" || topic == w.listed[scope]) {
			listings = append(listings, Listing{Scope: scope, Members: nil, Fate: Unvouched})
		}
	}
	return listings, nil
}

// end ends the scopes of a plugin that the writer listed and that kept does not hold, and forgets them.
func (w *ConnectionWriter) end(listings []Listing, plugin string, kept map[string]struct{}) []Listing {
	for _, scope := range slices.Sorted(maps.Keys(w.listed)) {
		if _, stays := kept[scope]; w.listed[scope] != plugin || stays {
			continue
		}
		listings = append(listings, Listing{Scope: scope, Members: nil, Fate: Ended})
		delete(w.listed, scope)
		delete(w.withheld, scope)
	}
	return listings
}

// Marks counts the connections the writer left out for its bounds, and the keys it was told were withheld.
func (w *ConnectionWriter) Marks() Marks {
	w.mu.Lock()
	defer w.mu.Unlock()
	var marks Marks
	for _, count := range w.over {
		marks.OverCap += count
	}
	for _, count := range w.withheld {
		marks.Withheld += count
	}
	return marks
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
	return graphhistory.Upsert{
		Scope: "", Name: plugin + "/" + connection.ID, Incarnation: "", Keys: holds(connection.Keys), Labels: labels, WithheldLabels: withheld,
		Attributes: nil, SourceRevision: "", EventTime: "", Edges: nil, EdgeOrigins: nil,
	}, true
}

// holds returns the keys a connection holds: those that identify, once each, that the history can hold, at most as many as a resource carries.
func holds(keys []graphhistory.Key) []graphhistory.Key {
	var held []graphhistory.Key
	for _, key := range keys {
		if key.Refers() || key.Validate() != nil || slices.Contains(held, key) {
			continue
		}
		if len(held) == graphhistory.MaxKeys {
			break
		}
		held = append(held, key)
	}
	return held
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
