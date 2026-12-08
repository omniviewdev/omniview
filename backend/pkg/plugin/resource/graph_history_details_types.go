package resource

import "github.com/omniviewdev/omniview/backend/pkg/graphhistory"

// GraphHistoryOlderDetailsState says what stands of the details that the host recorded of a type before its plugin declared the
// type sensitive. The history keeps them until the host is asked to remove them, and the host asks the person first: nothing
// is removed before the person has been told and has chosen.
type GraphHistoryOlderDetailsState string

// What stands of the older details of a type.
const (
	// GraphHistoryOlderDetailsAwaiting means the details are still in the history and can be read, and nobody has said what to do
	// with them. The person is told, and nothing is removed until the person chooses.
	GraphHistoryOlderDetailsAwaiting GraphHistoryOlderDetailsState = "awaiting"
	// GraphHistoryOlderDetailsRemoving means the person chose to remove them and the host is removing them, a few versions at a
	// time, so that recording is never held back for long. Removed says how many versions have lost their details so far, and
	// Failure why the removal stopped, when it did.
	GraphHistoryOlderDetailsRemoving GraphHistoryOlderDetailsState = "removing"
	// GraphHistoryOlderDetailsRemoved means they were removed: no version of the type that began before Before holds a label or a
	// recorded fact any more. Their bytes may stay in the files of the history until it is compacted, which Compacted says.
	GraphHistoryOlderDetailsRemoved GraphHistoryOlderDetailsState = "removed"
	// GraphHistoryOlderDetailsKept means the person chose to keep them: they stay readable in the history, and the person may still
	// choose to remove them.
	GraphHistoryOlderDetailsKept GraphHistoryOlderDetailsState = "kept"
)

// GraphHistoryRemovalFailure says why the removal of older details stopped, in words that a window chooses its sentence from. It
// carries no path and no count. The host goes on again later, and a failure that passes is no longer said.
type GraphHistoryRemovalFailure string

// Why a removal stopped.
const (
	// GraphHistoryRemovalUnavailable means the history could not be used just now: it is busy, its file cannot be opened, or this
	// build has none.
	GraphHistoryRemovalUnavailable GraphHistoryRemovalFailure = "unavailable"
	// GraphHistoryRemovalLimit means the history is over a limit of its own, which for a removal is the room left on the disk.
	GraphHistoryRemovalLimit GraphHistoryRemovalFailure = "limit"
	// GraphHistoryRemovalTimedOut means a step took longer than the host waits for one.
	GraphHistoryRemovalTimedOut GraphHistoryRemovalFailure = "timedOut"
	// GraphHistoryRemovalFailed means any other failure.
	GraphHistoryRemovalFailed GraphHistoryRemovalFailure = "failed"
)

// GraphHistoryOlderDetails is what the host says of the details of one type of one connection that were recorded before the
// plugin declared the type sensitive. The host recorded the labels and the facts of such a type until it applied the declaration,
// and records none since; what it recorded before is still in the history, and readable there, until it is removed.
//
// The history cannot say whether a version ever held details, so this is the host's own record: what it knows of how it
// recorded the type, and what the person decided. A history written before the host kept that record is said so: Recorded is empty.
type GraphHistoryOlderDetails struct {
	// Type is the resource type token.
	Type string `json:"type"`
	// Name is what the plugin calls the type, as the host last saw it, and the token when it has no name.
	Name  string                        `json:"name"`
	State GraphHistoryOlderDetailsState `json:"state"`
	// Recorded says how the host recorded the details of the type until its plugin declared it sensitive: recorded or undeclared,
	// as GraphHistoryDetails says. It is empty when the host cannot say, because the history was written before it kept a record
	// of how it recorded each type: the history may then hold details of the type, or none.
	Recorded GraphHistoryDetails `json:"recorded,omitempty"`
	// Stopped is the instant from which the host records no details of the type, empty when it cannot say. What it recorded
	// before is what this is about.
	Stopped graphhistory.Instant `json:"stopped"`
	// Decided is the instant the person chose: to keep the details, or to remove them. It is empty while the state is awaiting.
	Decided graphhistory.Instant `json:"decided"`
	// Before is the instant a removal removes the details recorded before: the versions that began before it. It is empty until the
	// removal has begun.
	Before graphhistory.Instant `json:"before"`
	// Removed is the number of versions that have lost their details to a removal, so far or in all. A removal that finds none
	// to remove says zero.
	Removed int `json:"removed"`
	// Finished is the instant a removal ended. It is empty until the state is removed.
	Finished graphhistory.Instant `json:"finished"`
	// Failure says why a removal that is not finished stopped, and is empty when it did not.
	Failure GraphHistoryRemovalFailure `json:"failure,omitempty"`
	// Compacted is true when the history was compacted after the removal ended, so that the removed details are gone from its
	// files too. Until then they may remain there, in pages that the history reuses, and a person who wants them gone from the
	// disk compacts the history.
	Compacted bool `json:"compacted"`
	// Also are the other connections the same question is about: connections to the same history, whose type is asked about once,
	// so that a choice made here is made for them too. The answer names every one, so that a person is never told that details of a
	// connection stay when another connection's choice removed them.
	Also []GraphHistoryCoveredConnection `json:"also"`
	// Previous is true when this is the history the connection used before the one it uses now, which a recreated cluster behind the
	// connection leaves behind: the question about it stays, and a choice about it is for that history.
	Previous bool `json:"previous"`
}

// GraphHistoryCoveredConnection names a connection that a question about older details is also about.
type GraphHistoryCoveredConnection struct {
	PluginID   string `json:"pluginID"`
	Connection string `json:"connection"`
}

// GraphHistoryConnectionOlderDetails lists the types of one connection that the host has something to say of: older details to
// decide about, to remove, removed, or kept. A connection with none is not listed.
type GraphHistoryConnectionOlderDetails struct {
	PluginID   string `json:"pluginID"`
	Connection string `json:"connection"`
	// Types are the types, sorted by their tokens.
	Types []GraphHistoryOlderDetails `json:"types"`
}

// GraphHistoryOlderDetailsQuestion is the question a person was shown about the older details of a type: the type, and the instant
// from which the host recorded no details of it, which is what tells that question from another about the same type. A question that
// is another by now is refused, so that a choice is never applied to details the person was not told about.
type GraphHistoryOlderDetailsQuestion struct {
	// Type is the type token.
	Type string `json:"type"`
	// Stopped is the Stopped of the older details that were shown, empty when they said none.
	Stopped graphhistory.Instant `json:"stopped"`
}

// GraphHistoryOlderDetailsDecision says what a person chooses for the older details of some types of one connection. The questions
// are the ones the person was shown: a type that is not among them is not decided, whatever its state is by then.
type GraphHistoryOlderDetailsDecision struct {
	// Target names the connection. A connection is required, and a resource is not allowed.
	Target GraphHistoryTarget `json:"target"`
	// Types are the questions the choice is for, at least one and at most as many types as the host keeps of one connection.
	Types []GraphHistoryOlderDetailsQuestion `json:"types"`
}
