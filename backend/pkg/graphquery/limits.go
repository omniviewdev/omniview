package graphquery

import (
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// The limits of every read of the graph. The ones below the seam are the seam's own bounds, read from it, so that nothing is edited here when
// the seam moves one. Every other place that holds a graph to a limit imports it from here: there is no second definition of a depth or of a
// number of nodes.
const (
	// MaxNeighbourhoodDepth is the deepest a walk goes, in each direction.
	MaxNeighbourhoodDepth = graphhistory.MaxNeighbourhoodDepth
	// MaxNeighbourhoodNodes is the most nodes a walk holds, the one it starts from included.
	MaxNeighbourhoodNodes = graphhistory.MaxNeighbourhoodNodes
	// MaxRelationshipFilters is the most relationships a walk is limited to.
	MaxRelationshipFilters = graphhistory.MaxRelationshipFilters
	// MaxHistoryVersions is the most versions one page of a history holds.
	MaxHistoryVersions = graphhistory.MaxHistoryVersions
	// MaxChangeEntries is the most entries one page of changes holds, nodes and edges together.
	MaxChangeEntries = graphhistory.MaxChangeEntries
	// MaxFindResults is the most resources one page of a find holds.
	MaxFindResults = graphhistory.MaxFindResults
	// MaxFindLabels is the most labels a find may name.
	MaxFindLabels = graphhistory.MaxFindLabels
	// MaxPathHops is the most relationships a path crosses.
	MaxPathHops = graphhistory.MaxPathHops
	// MaxActionRuns is the most action runs one page holds.
	MaxActionRuns = graphhistory.MaxActionRuns
	// MaxStatementRows is the most rows a statement returns.
	MaxStatementRows = graphhistory.MaxStatementRows
	// MaxStatementBytes is the longest statement text.
	MaxStatementBytes = graphhistory.MaxStatementBytes
	// MaxStatementParamsBytes is the longest encoding of the parameters of a statement.
	MaxStatementParamsBytes = graphhistory.MaxStatementParamsBytes
	// MaxCoverageUnits is the most populations one coverage read names.
	MaxCoverageUnits = graphhistory.MaxCoverageUnits
	// MaxUnobserved is the most populations a coverage lists as not observed.
	MaxUnobserved = graphhistory.MaxUnobserved
	// MaxCatalogEntries is the most entries each list of a catalog holds.
	MaxCatalogEntries = graphhistory.MaxCatalogEntries
	// MaxAllow is the most populations a caller may read in one call.
	MaxAllow = graphhistory.MaxAllow
	// MaxText is the longest plugin, connection, type or relationship a request names.
	MaxText = graphhistory.MaxNameBytes
	// MaxCursorBytes is the longest cursor a window is given or gives back: the longest cursor of the seam, sealed by the hub (the nonce and the tag are added to it) and
	// written in base 64 without padding. It is the one bound of the hub that is not the seam's own. The cursor of a read that spans environments begins with the tag of its
	// environment, which is [tagChars] characters more; the bound holds for the sealed cursor that follows it.
	MaxCursorBytes = ((sealedNonceBytes+graphhistory.MaxCursorBytes+sealedTagBytes)*bitsPerByte + bitsPerCharacter - 1) / bitsPerCharacter
)

// The bits of a byte, and of a character of base 64, from which the longest cursor is counted: n bytes are written in the next whole number above 8n/6 characters.
const (
	bitsPerByte      = 8
	bitsPerCharacter = 6
)

// The limit of the explanation of how two resources are related, which the seam does not bound.
const (
	// DefaultExplainHops is how many relationships an explanation looks across when its request names no number of hops: whether the two are related directly.
	DefaultExplainHops = 1
	// anchoredHops is the most relationships an explanation crosses from the resource of another plugin that a plugin's UI names as its anchor: a chain that crossed more would cross the resources of the
	// anchor's population, which the caller may not read, and the shortest of the chains that the history found could be one of them.
	anchoredHops = 1
)

// The limits of the reads that name recorded facts, count, list the links of several resources at once and count dependents. The first are the seam's own bounds, read from it.
const (
	// MaxAttributeNames is the most recorded facts a read may name.
	MaxAttributeNames = graphhistory.MaxAttributeNames
	// MaxAttributesDepth bounds nested objects and arrays in a recorded fact.
	MaxAttributesDepth = graphhistory.MaxAttributesDepth
	// MaxCount bounds a count that reads no node: the resources of a type in a scope, the first hop around a resource, the versions of a resource in a window. Past it a count is at least that many.
	MaxCount = graphhistory.MaxCount
	// MaxTally bounds a count that reads nodes: by the value of a fact, deeper than one hop, the dependents of a resource. Past it a count is at least that many.
	MaxTally = graphhistory.MaxTally
	// MaxCountTypes is the most types a find may count, and a linked read may name for the far ends of its links.
	MaxCountTypes = graphhistory.MaxKindFilters
	// MaxLinkedRoots is the most resources one linked read names.
	MaxLinkedRoots = graphhistory.MaxLinkedRoots
	// DefaultLinkedPerRoot is how many resources are listed for each root of a linked read when its request names no number.
	DefaultLinkedPerRoot = graphhistory.DefaultLinkedPerRoot
	// MaxLinkedPerRoot is the most resources a linked read lists for one root.
	MaxLinkedPerRoot = graphhistory.MaxLinkedPerRoot
	// DefaultDependentsDepth is how far a count of dependents reaches when its request names no depth.
	DefaultDependentsDepth = 3
	// MaxDependentsDepth is the furthest a count of dependents reaches.
	MaxDependentsDepth = MaxNeighbourhoodDepth
)

// The limits of the answer to a statement, which the seam states in words and does not bound in bytes. The hub holds an answer to them before it reads any of it.
const (
	// DefaultStatementRows is how many rows a statement returns when its request leaves MaxRows at zero.
	DefaultStatementRows = 1_000
	// MaxStatementEnvelopeBytes is the largest envelope the hub takes for one statement: a kibibyte for each of the most rows a request may ask for, which holds the rows, and
	// the nodes and the edges that they name, of a answer of a hundred labels to a node. It is more than the page takes in.
	MaxStatementEnvelopeBytes = MaxStatementRows * statementRowBytes
	// statementRowBytes is how much of the envelope a row of an answer may take.
	statementRowBytes = 1 << 10
)

// The limits of the live graph, which the seam does not bound.
const (
	// MaxRelated is the most resources a read of what is related to one resource returns: the cap of the live graph.
	MaxRelated = 10_000
	// MaxLiveResultBytes bounds the encoded result of a live graph read.
	MaxLiveResultBytes = 8 << 20
)

// The limits of the watches. They are the hub's own: the seam bounds none of them.
const (
	// WatchInterval is the least time between two nudges of one watch: a quarter of a second, four a second at most. It is the span of the history's own live commits (a
	// busy population is committed about four times a second) and the Graph page's floor between two refreshes, so a faster nudge would only be merged again, and it keeps
	// what a busy cluster costs every open window to a few hundred bytes a second for each watch. It is also the least time between two reads that the hub makes for one entry
	// of the registry.
	WatchInterval = 250 * time.Millisecond
	// MaxWatchWait is the longest a call of Next waits for a change: an agent calls tools in turns, so it blocks for a change for as long as a tool call may, and a longer wait
	// would outlast the call that holds it.
	MaxWatchWait = 30 * time.Second
	// MaxWatchesWindow is how many watches one window may hold: a window shows a few connections, and a page that leaves watches behind meets this bound only through the
	// eviction of the watches of its earlier loads.
	MaxWatchesWindow = 64
	// MaxWatchesHost is how many watches the host's own calls may hold: the checks engine holds one population watch for each enabled type of each open connection, which is a
	// few dozen connections of a few dozen types.
	MaxWatchesHost = 1_024
	// MaxWatchesGuest is how many watches every other kind of caller may hold: a plugin, its pages, an agent session or an automation follows a few things at a time.
	MaxWatchesGuest = 16
	// MaxRetiredOwners is how many owners that were retired the registry remembers, so that a call of theirs that was still running when they were retired cannot take a
	// watch afterwards.
	MaxRetiredOwners = 256
	// MaxWatchLoad is the longest identifier of a page load.
	MaxWatchLoad = 64
	// MaxWatchTargets is the most connections, and types of a connection, one watch names: it is the most connections one reach reads.
	MaxWatchTargets = access.MaxConnections
	// MaxWatchRunLinks is the most resources of a watch that one action run of a delta lists: a run that linked more says that it was cut with the cause of rows.
	MaxWatchRunLinks = 32
	// A plugin gets a handle and a reference for each end of each change
	// and each run link. Keep the two feeds together within an ordinary
	// plugin reply. The cursor continues both feeds; only a link cut loses
	// detail, and is marked on the delta.
	pluginWatchEntries = 32
	pluginWatchRuns    = 8
	pluginWatchLinks   = 8
	// The budgets of the kinds of caller: how many watches all the owners of one kind hold together, over the limit of each owner. Each kind has a budget of its own and none is shared,
	// so that a flood of one kind (the pages of a browser, the sessions of an agent) refuses its own callers and takes the room of no other kind: the host's own watches are never
	// starved by windows, nor a plugin's by an agent. The registry holds at most the sum of them, 9,216, so that callers that are many (an agent session is an owner) cannot make it
	// grow without bound.
	//
	// MaxWatchOwners is how many owners of a kind the budgets are sized for: the realm serves 64 windows at the most (a page of a browser is a window), and the host runs no more
	// plugins or agent sessions than that at once.
	MaxWatchOwners = 64
	// MaxWatchesAllWindows is 4,096: 64 windows that each hold the 64 they may. It is the whole of what the windows could hold, which they alone could once fill; no person's windows
	// come near it, and a flood of pages that does meets the end of its own kind's room and no other.
	MaxWatchesAllWindows = MaxWatchOwners * MaxWatchesWindow
	// MaxWatchesAllHost is 1,024, which is MaxWatchesHost: the host's own calls are one owner, so its budget is its limit, and nothing but the host takes any of it.
	MaxWatchesAllHost = MaxWatchesHost
	// MaxWatchesAllGuests is 1,024 for each of the other kinds, plugin UIs, plugins, agent sessions and automations: 64 owners that each hold the 16 they may.
	MaxWatchesAllGuests = MaxWatchOwners * MaxWatchesGuest
	// A state-only registration takes no read slot. Bound concurrent snapshots before checking a connection or reading the host's record.
	// Once admitted, state-only watches count against the same limits as data watches: 64 per window and 4,096 across all windows.
	MaxStateAdmissionsOwner = 4
	MaxStateAdmissions      = 64
	// MaxReachWorkers is how many computations of the reach of an entry run at once, off the pump: each asks the host what a connection observes, which after a change asks the
	// plugin of the connection for its catalog, for as long as pumpReadTimeout. The pump never does, so that a plugin that is slow, or one that keeps restarting, holds up nothing
	// that is told to a watcher; a few at a time are enough, since the host shares one catalog read among the computations that wait for it.
	MaxReachWorkers = 8
	// MaxWatchWaiters is how many calls of Next may wait for one watch at once: a watch is read by the one page or tool that holds it, and a few that overlap are a retry that has not
	// noticed the call before it. Each waiter holds a goroutine of its caller and a timer, and the watch is produced for as long as one waits.
	MaxWatchWaiters = 4
	// MaxPeeksPerStep is the most reads of the history that one turn of the pump makes for the watches of neighbourhoods, so that what the other watches are owed, the inputs of the
	// host and the end of the registry wait for this many reads at the most; the entries that are not read are read by the turns that follow, the one that was served longest ago
	// first.
	MaxPeeksPerStep = 16
	// maxEndedPending is how many watches that were let go of are held until the registry has told their pages, which it does at once: a caller that would let go of more than
	// this waits for the registry to tell them, and is refused for room until it has.
	maxEndedPending = 2 * MaxWatchesHost
	// maxPositionBytes is the longest position a cursor of a watch holds: the signature of its reach, the grant generation, two instants, two feed cursors and their framing.
	maxPositionBytes = 2*maxReachChars + 2*maxInstantChars + 2*graphhistory.MaxCursorBytes + positionFraming
	// maxInstantChars is the most characters of an instant, maxReachChars those of the signature of a reach (a 64-bit number) with the colon that ends it, and positionFraming what a
	// position writes besides its parts.
	maxInstantChars = 19
	maxReachChars   = 21
	// Include three projected prefix lengths (at most four digits each),
	// three separators and the prefix marker for a split follow page.
	positionFraming = 16 + 3*5 + 1
	// MaxWatchCursorBytes is the longest cursor a watch gives or is given: its position sealed by the hub (the nonce and the tag are added to it) and written in base 64 without
	// padding.
	MaxWatchCursorBytes = ((sealedNonceBytes+maxPositionBytes+sealedTagBytes)*bitsPerByte + bitsPerCharacter - 1) / bitsPerCharacter
)

// WatchBudget is how many watches all the owners of a kind may hold together: the budget of the kind (see MaxWatchesAllWindows). A kind that reads no graph has none to hold, which
// the policy refuses before it is asked.
func WatchBudget(kind invocation.Kind) int {
	switch kind {
	case invocation.KindWindow:
		return MaxWatchesAllWindows
	case invocation.KindHost:
		return MaxWatchesAllHost
	case invocation.KindPluginUI, invocation.KindPlugin, invocation.KindAgent, invocation.KindAutomation:
		return MaxWatchesAllGuests
	}
	return 0
}

// WatchLimit is how many watches one owner of a kind may hold.
func WatchLimit(kind invocation.Kind) int {
	switch kind {
	case invocation.KindWindow:
		return MaxWatchesWindow
	case invocation.KindHost:
		return MaxWatchesHost
	case invocation.KindPluginUI, invocation.KindPlugin, invocation.KindAgent, invocation.KindAutomation:
	}
	return MaxWatchesGuest
}

// The guest budget of a statement: the most that the plan of a statement may cost an agent, and a window that is not the person's own (see [GuestStatementBudget]), in the four numbers
// that the history says of a plan before it runs. They are the hub's own: the seam bounds none of them. The person's own windows and the host have no budget of the hub's.
const (
	// GuestStatementRounds is the most rounds of reads the plan of a guest's statement may make.
	GuestStatementRounds = 2
	// GuestStatementOperations is the most reads of the history the plan of a guest's statement may ask for.
	GuestStatementOperations = 6
	// GuestStatementAnchors is the most resources the plan of a guest's statement may search for its start.
	GuestStatementAnchors = 50
	// GuestStatementRows is the most rows the plan of a guest's statement may return.
	GuestStatementRows = 500
)
