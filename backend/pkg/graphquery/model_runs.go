package graphquery

// ChangeRun is an action run in the window of a read of changes: the run as a watch tells it (see [RunChange]), and the instant the history recorded it at, in the clock that the
// changes are stamped with and not the host's time of finishing, so that a window sets it beside the changes of the same page. At one instant the changes come first, then the
// runs by their identifier. A run names the resources that the read is of and no others, and what it says of the session that made it and of its parameters is for a person at a
// window of the host, as for every read of runs.
type ChangeRun struct {
	RunChange
	// At is the instant the history recorded the run at.
	At Instant `json:"at"`
}

// ActionRunsRequest asks for the completed attempts of actions that touched resources, in one of two forms. A request whose Target names a resource asks for the runs linked to that
// one incarnation, newest first, by the time they finished, a page at a time: its members are those of a request for the versions of a resource, and it names no unit. A request
// whose Target names a connection and no resource asks for the runs that touched resources of its populations, which are the types it names as Units in the scopes it names, and
// every population of the connection that the caller may read when it names none: they come oldest first, in the order the history recorded them, and its window is the one of a read
// of changes, after From and up to To, by the instant of the recording. Exactly one form is set.
type ActionRunsRequest struct {
	// Target names the connection, and the resource of the form that is about one.
	Target Target `json:"target"`
	// Units name the populations of the connection of the form that is about populations: each a type, in one scope or in every scope of the type. A resource names none.
	Units []Unit `json:"units,omitempty"`
	// From and To are the window. For the runs of one resource From is the earliest instant, inclusive, and empty for the start of the history, To is the end, exclusive, and empty for
	// now, and the window applies to the time the run finished. For populations From is the start, exclusive, and To the end, inclusive, and an empty To is fixed by the first page.
	From Instant `json:"from"`
	To   Instant `json:"to"`
	// Limit is the page size: 50 when zero, at most MaxActionRuns.
	Limit int `json:"limit"`
	// Cursor continues an answer: the next of the page before it.
	Cursor string `json:"cursor"`
	// TrimRuns asks for keyed run names and no private details even when the window could read them.
	TrimRuns bool `json:"trimRuns,omitempty"`
}
