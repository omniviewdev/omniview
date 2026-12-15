package hostgraph

import (
	"context"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

// ConnectionType is the type of the connections of the host in the host environment, and the name of the writer that records them.
const ConnectionType = Prefix + "connection"

// The labels of a connection, and the dimension of its scope.
const (
	// LabelPlugin is the label that names the plugin that serves the connection.
	LabelPlugin = "plugin"
	// LabelName is the label that holds the name a person sees for the connection.
	LabelName = "name"
	// ScopePlugin is the dimension of the scope of a connection: its plugin.
	ScopePlugin = "plugin"
)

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
}

// PluginConnections is the connections of one plugin whose list the host knows: every connection the plugin lists, which may be none. A plugin whose list the host does not
// know is not among them, and what the host recorded of its connections stays as it was last seen.
type PluginConnections struct {
	Plugin      string
	Connections []Connection
}

// NewConnectionWriter returns the writer of the connections of the host: one node for each connection, named "<plugin>/<connection id>" in the scope of its plugin, with the
// plugin and the name a person sees as labels and the keys that identify what it reaches as keys it holds. Each plugin is a population of its own, listed completely whenever
// the host knows the plugin's list, so that a connection that is added is recorded, one that is removed is closed, and the connections of a plugin whose list is not known
// are neither claimed nor closed. The source says which connections the host records: the writer records them all.
func NewConnectionWriter(source func() []PluginConnections) Writer {
	return connectionWriter{source: source}
}

type connectionWriter struct {
	source func() []PluginConnections
}

func (connectionWriter) Name() string { return ConnectionType }

// Sensitivity is recorded: a connection holds a plugin, a name a person gave it and the keys of what it reaches. It never holds a credential.
func (connectionWriter) Sensitivity() Sensitivity { return Recorded }

func (w connectionWriter) Lists(context.Context) ([]Listing, error) {
	plugins := w.source()
	listings := make([]Listing, 0, len(plugins))
	for _, plugin := range plugins {
		if plugin.Plugin == "" {
			continue
		}
		members := make([]graphhistory.Upsert, 0, len(plugin.Connections))
		for _, connection := range plugin.Connections {
			if member, ok := memberOf(plugin.Plugin, connection); ok {
				members = append(members, member)
			}
		}
		scope := graphhistory.ScopeKey([]graphhistory.ScopeEntry{{Dimension: ScopePlugin, Value: plugin.Plugin}})
		listings = append(listings, Listing{Scope: scope, Members: members})
	}
	return listings, nil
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
