package resource

import "github.com/omniviewdev/omniview/backend/pkg/graphhistory"

// GraphHistoryClearState says what stands of the clearing of the history a connection records into. A person chooses to clear a
// history, which deletes everything recorded in it for good, and the host does it a few rows at a time, so that recording is never
// held back for long.
type GraphHistoryClearState string

// What stands of the clearing of a history. They are declared together, in one block of one file: the binding generator orders the
// members of an enum by where they are declared.
const (
	// GraphHistoryClearIdle means the history is not being cleared and nothing that was cleared waits for a compaction.
	GraphHistoryClearIdle GraphHistoryClearState = "idle"
	// GraphHistoryClearing means the person chose to clear the history and the host is clearing it. Nothing is read from the history
	// and no connection records into it until the host has finished, and then each connection that records it lists its resources
	// again, which is the history from then on. Removed says how many rows have been deleted so far, and Failure why the clearing
	// stopped, when it did.
	GraphHistoryClearing GraphHistoryClearState = "clearing"
	// GraphHistoryCleared means the host cleared it. What it recorded since is what the history holds. The bytes of what was deleted may
	// stay in the files of the history until it is compacted, which Compacted says.
	GraphHistoryCleared GraphHistoryClearState = "cleared"
	// GraphHistoryClearStopped means the person stopped a clearing that could not go on, and the host opened the history again as it was: what the
	// clearing had deleted stays deleted, what it had not is there and is read, and recording goes on. Removed says how many rows were deleted. The
	// bytes of what was deleted may stay in the files of the history until it is compacted, which Compacted says.
	GraphHistoryClearStopped GraphHistoryClearState = "stopped"
)

// GraphHistoryConnectionClear is what the host says of the history one connection recorded into, for a window to offer to clear it
// and to say how far a clearing has gone. The host keeps which histories a connection recorded into, whether its recording is on or off,
// so that a person who turned recording off can still delete what was recorded. A history is shared by every connection that recorded
// the same system, so a clearing is of all of them: Also names the others. A connection the host knows no history of, because it
// never recorded one, is not listed.
type GraphHistoryConnectionClear struct {
	PluginID   string                 `json:"pluginID"`
	Connection string                 `json:"connection"`
	State      GraphHistoryClearState `json:"state"`
	// Clearable is true when the host knows a history the connection recorded into, which is what a choice to clear is about. It is false
	// for a connection that is listed for the history it was cleared of, and recorded nothing since.
	Clearable bool `json:"clearable"`
	// Histories is how many histories a choice to clear from this connection clears: every one the host knows it recorded into, which is one but
	// for a connection whose types are in other environments. A window says how many when it is more than one. It is zero for a connection that
	// is listed for the history it was cleared of and recorded nothing since.
	Histories int `json:"histories"`
	// Also are the other connections that have the same history, whether they record now or not, and whose recorded history is cleared
	// with this one's. The window names every one in the question it asks, so that a person is never told that a history stays when
	// another connection's choice cleared it.
	Also []GraphHistoryCoveredConnection `json:"also"`
	// Removed is the number of rows the host has deleted of the history so far, or in all when it has finished.
	Removed int `json:"removed"`
	// Begun is true when the history has answered a step of the clearing, so that rows of it may have been deleted whatever Removed says: a step may
	// answer that it deleted none and that more is left, and the count of a step between two is not saved before the next step is. A clearing that has
	// not begun has deleted nothing, and stopping it leaves the history as it was.
	Begun bool `json:"begun"`
	// Finished is the instant the host finished clearing the history. It is empty until the state is cleared.
	Finished graphhistory.Instant `json:"finished"`
	// Failure says why a clearing that is not finished stopped, and is empty when it did not.
	Failure GraphHistoryRemovalFailure `json:"failure,omitempty"`
	// Stoppable is true when a person may stop the clearing: it has failed several looks in a row, or its last look found the history unavailable,
	// and nobody chose to stop it yet. Stopping opens the history again as it is, partly cleared.
	Stoppable bool `json:"stoppable"`
	// Stopping is true when a person chose to stop the clearing and the history has not yet been told: it is told at the first look the history can
	// answer, and until then the history stays closed and the clearing is as it was. A window draws it as a delivery under way, and offers no second stop.
	Stopping bool `json:"stopping"`
	// Compacted is true when the history was compacted after the clearing ended, so that what was deleted is gone from its files too.
	// Until then it may remain there, in pages that the history reuses, and a person who wants it gone from the disk compacts the history.
	Compacted bool `json:"compacted"`
	// Gone is true when a person removed the connection and the host keeps a history it recorded into: its plugin no longer lists it, and a window lists
	// it as removed, under the name it had, until that history is cleared and no other connection has it. A window that lists the connection itself,
	// because it was added again, draws it as listed.
	Gone bool `json:"gone"`
	// Name is what the connection was called when it was removed. It is empty for a connection that was not, and for one the host knew no name of.
	Name string `json:"name"`
}

// GraphHistoryClearRequest is a person's choice to clear the history a connection records into. The connections it names are the ones
// the person was shown as sharing that history: the choice is for the history, and the host refuses a choice about a history that other
// connections share than the ones the person was told of, so that nothing is deleted of a connection that was not named.
type GraphHistoryClearRequest struct {
	// Target names the connection. A connection is required, and a resource is not allowed.
	Target GraphHistoryTarget `json:"target"`
	// Also are the other connections that were shown as sharing the history: every one that has it, and no other.
	Also []GraphHistoryCoveredConnection `json:"also"`
}

// GraphHistoryRecordLoss says whether the host lost its record of the choices a person made about older details and of the clearings that were under
// way: it found the file unreadable, moved it aside and began another. The host cannot know which clearing was under way, and does not hold the
// histories closed on the chance, so a history that was being cleared is read as it was left, partly cleared. A window says so once, and a person who
// wants a history cleared chooses it again.
type GraphHistoryRecordLoss struct {
	// Unreadable is the instant the host found the record unreadable and began a new one. It is empty when it never did.
	Unreadable graphhistory.Instant `json:"unreadable"`
}
