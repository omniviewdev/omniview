package toolcatalog

import (
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
)

// Lane is the way an agent reaches an entry.
type Lane string

const (
	// LaneOp is an operation of the host on a resource type: get, enumerate, a query, a write or a read of telemetry.
	LaneOp Lane = "op"
	// LaneAction is a plugin's action on a resource type or on one resource.
	LaneAction Lane = "action"
	// LaneConnectionAction is a plugin's action on a connection.
	LaneConnectionAction Lane = "connection-action"
	// LanePluginAction is a plugin's action that needs no connection.
	LanePluginAction Lane = "plugin-action"
	// LaneHost is a tool of a host family.
	LaneHost Lane = "host"
)

// Hints say what a call of an entry does. They describe it to an agent and authorize nothing.
type Hints struct {
	ReadOnly    bool
	Destructive bool
	Idempotent  bool
	OpenWorld   bool
}

// ResourceFacet is what an entry of a resource lane says of its resource type. The entries of the other lanes have none.
type ResourceFacet struct {
	Type       string
	Kind       string
	Group      string
	ShortNames []string
	Categories []string
	// ActionsIndexed says that no action that can run is missing from the index: a type of a plugin that can run none
	// lacks none.
	ActionsIndexed bool
}

// Entry is one thing an agent can call. It is immutable once a generation holds it: readers share it and its slices, and change
// neither. It is a fact of what exists and authorizes nothing: no policy has filtered it.
type Entry struct {
	// ID is the readable id of the entry. It is looked up, never parsed.
	ID string
	// Plugin is the id of the plugin, or ident.HostPlugin for a host family.
	Plugin string
	Lane   Lane
	// Name is the action id, the operation or the local id of a host tool.
	Name     string
	Title    string
	Summary  string
	Keywords []string
	Resource *ResourceFacet
	Effect   sdkaction.Effect
	Hints    Hints
	// TrustedRead is true only where the host itself classifies the call as a read. See actions.AgentToolPolicy.TrustedReadOnly.
	TrustedRead bool
	Scope       sdkaction.Scope
	// Owner is the plugin whose connections a delegated connection action borrows.
	Owner string
	// Connections are the ids of the connections the entry runs on, never their names. NOT filtered by policy: a consumer
	// that shows or calls an entry applies the access of each connection itself.
	Connections []string
	// MoreConnections counts the connections that Connections left out for its limit.
	MoreConnections int
	// PolicyKey is the name a policy decides the entry under.
	PolicyKey string
	// Digest is the digest of the descriptor as declared. It is compared only within one run.
	Digest string
	// Generation is the generation that first built this object.
	Generation uint64

	descriptor *sdkaction.Descriptor
	mcpName    string
	words      entryWords
	// offline are the configured connections, in order, that the entry is of and that are not connected. They are not
	// listed, and are what a caller is asked about.
	offline []string
	// variant tells entries of one id apart where the digest of the descriptor does not: "" is the digest.
	variant string
}

// content is what tells the entries of one id apart.
func (e *Entry) content() string {
	if e.variant != "" {
		return e.variant
	}
	return e.Digest
}

// Descriptor is a copy of the admitted descriptor of an entry of the connection, plugin and host lanes, as declared.
func (e *Entry) Descriptor() (sdkaction.Descriptor, bool) {
	if e.descriptor == nil {
		var absent sdkaction.Descriptor
		return absent, false
	}
	return e.descriptor.Clone(), true
}
