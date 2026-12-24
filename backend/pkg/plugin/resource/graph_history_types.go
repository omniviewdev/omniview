package resource

import (
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
)

// GraphHistoryRecording says what the host records of one connection whose recording is on, and what it leaves out. It is what the host says of its own work, and
// not of the graph: the graph query service adds it to the answer of Info for the connection the request names.
type GraphHistoryRecording struct {
	// Connected is false while the connection is not connected: nothing is observed then, and what was recorded before is
	// not read.
	Connected bool `json:"connected"`
	// Environment is true when the history has named the environment of the connection, which every read needs. It is false while the
	// history is being cleared: a person chose to clear it, and it is closed to every read until the host has finished.
	Environment bool `json:"environment"`
	// Cleared is the instant a person last chose to clear the history the connection records into, and empty when none was chosen since
	// the host kept a record of it. A window that reads it compares it with what it read before: a different instant says that what the
	// window holds of the history is gone, and that the history is what the connection records from then on.
	Cleared graphquery.Instant `json:"cleared"`
	// Clearing is true while a person's choice to clear the history the connection records into is waiting or being done and the connection has no
	// other history to read: Environment is false then, and no kind of the connection is recorded, until the host has finished. A window says it in place of
	// "starting": the history is not starting, it is being cleared, and records again when it has been. A connection with another history that is not being
	// cleared says Environment and not this, and is read from that one.
	Clearing bool `json:"clearing"`
	// Types says, for each type the host decided about, whether it records it, and why not when it does not.
	Types []GraphHistoryRecordedType `json:"types"`
	// UnrecordedRelationships lists the relationship types the plugin declares of which the host records no edge now: the ones the
	// plugin leaves to its own resolution, the ones the host refuses (a relation named for another plugin), the ones that point only
	// at types the host does not record, and the ones that select by labels while the type they select is not recorded yet.
	UnrecordedRelationships []string `json:"unrecordedRelationships"`
}

// GraphHistoryRecordedType is what the host does with one type.
type GraphHistoryRecordedType struct {
	Type  string                `json:"type"`
	State GraphHistoryTypeState `json:"state"`
	// Partial is true when what the host records of the type can never be complete: the plugin lists the members of the
	// type as they are met, scope by scope, so a scope that was never listed is a gap that cannot be ruled out. The type is
	// recorded, and its history says what was seen and never that nothing else existed.
	Partial bool `json:"partial"`
	// Details says what the host records of the labels and the facts of the resources of the type, beyond what it records
	// of every type it follows: identity, incarnation, revision and relationships. It is empty for a type the host does not
	// follow.
	Details GraphHistoryDetails `json:"details,omitempty"`
	// OlderDetails says what stands of the details the host recorded of the type before its plugin declared it sensitive: they are
	// still in the history, and readable there, until the person has chosen to remove them and the host has. It is absent when
	// the host has nothing to say of any.
	OlderDetails *GraphHistoryOlderDetails `json:"olderDetails,omitempty"`
}

// GraphHistoryDetails says what the host records of the labels and the facts of the resources of a type it follows. The
// plugin of the type decides it, by what it declares of the type, and the host applies the declaration from the next
// observation on.
type GraphHistoryDetails string

// What is recorded of the details of a type.
const (
	// GraphHistoryDetailsRecorded means the labels are recorded as the plugin declares them recordable, some of them by their
	// key alone, and so are the facts it declares: a change of a fact it declares as tracked makes a version, and a fact it
	// declares as last known is recorded with the version that another change makes. While the host goes on observing the
	// type, a change of such facts alone makes no version; the first listing after it starts observing the type again (after
	// a restart, a reconnect, recording turned off and on, or a change of the plugin's catalog) may make one for a resource
	// whose last-known facts moved meanwhile.
	GraphHistoryDetailsRecorded GraphHistoryDetails = "recorded"
	// GraphHistoryDetailsUndeclared means the plugin does not declare which of the facts of the type to track, as a plugin
	// built on an older SDK does not. Each fact is kept as last known, so while the host goes on observing the type only a
	// change of labels or of relationships makes a version, and the first listing after it starts observing the type again
	// may make one for a change of facts alone. Labels are recorded as they are for a declared type.
	GraphHistoryDetailsUndeclared GraphHistoryDetails = "undeclared"
	// GraphHistoryDetailsSensitive means the plugin declares the type sensitive: the host records its identity, incarnation,
	// revision and relationships, and no label and no fact.
	GraphHistoryDetailsSensitive GraphHistoryDetails = "sensitive"
)

// GraphHistoryTypeState says what the host does with a type of a connection: it follows it, or it says why not.
type GraphHistoryTypeState string

// What a type is in.
const (
	// GraphHistoryTypeRecording means the host follows the type and what it wrote is current.
	GraphHistoryTypeRecording GraphHistoryTypeState = "recording"
	// GraphHistoryTypeStarting means the host has not listed the type yet.
	GraphHistoryTypeStarting GraphHistoryTypeState = "starting"
	// GraphHistoryTypeInterrupted means the host lost its place or was refused, and lists the type again after a wait.
	GraphHistoryTypeInterrupted GraphHistoryTypeState = "interrupted"
	// GraphHistoryTypeStopped means the host can no longer read the type, and records nothing of it until it can.
	GraphHistoryTypeStopped GraphHistoryTypeState = "stopped"
	// GraphHistoryTypeNoEnvironment means the type declares no strong environment fingerprint that the history can hold, so
	// what it holds has no identity that outlives the connection.
	GraphHistoryTypeNoEnvironment GraphHistoryTypeState = "noEnvironment"
	// GraphHistoryTypeOverLimit means more types qualified than the host records for one connection.
	GraphHistoryTypeOverLimit GraphHistoryTypeState = "overLimit"
	// GraphHistoryTypeUnsupportedScope means the type has no single list of its members that the host can name by scope, or
	// its name or its scope is one the history cannot hold.
	GraphHistoryTypeUnsupportedScope GraphHistoryTypeState = "unsupportedScope"
	// GraphHistoryTypeIncomplete means the host follows the type but holds no complete listing of it: the plugin could list only
	// part of it. The host records what it sees, and the history of the type is not read for the connection until a listing is
	// complete.
	GraphHistoryTypeIncomplete GraphHistoryTypeState = "incomplete"
)
