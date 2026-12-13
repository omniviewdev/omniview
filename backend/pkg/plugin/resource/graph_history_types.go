package resource

import (
	"encoding/json"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// GraphHistoryTarget names what a call is about, in the host's terms: a plugin, one of its connections and, for a
// call about one resource, the resource. Every field is a claim of the caller, admitted by the host before it is used.
type GraphHistoryTarget struct {
	PluginID string                 `json:"pluginID"`
	Route    resourcev2.AccessRoute `json:"route"`
	// Reference names one resource. A call that is about a connection, or about every connection the caller can reach,
	// leaves it out.
	Reference *resourcev2.ResourceReference `json:"reference,omitempty"`
}

// GraphHistoryInfoRequest asks whether the history can be served. A request that names no plugin and no connection asks
// about the history as a whole, and one that names a connection also asks whether recording is on for it.
type GraphHistoryInfoRequest struct {
	PluginID string                 `json:"pluginID"`
	Route    resourcev2.AccessRoute `json:"route"`
}

// GraphHistoryInfo is what a window learns before it asks for any history.
type GraphHistoryInfo struct {
	// Available is true when the history can be read for what the request names. When it is false, Reason says why and
	// no other field is set.
	Available bool                `json:"available"`
	Reason    graphhistory.Reason `json:"reason,omitempty"`
	// Version names the implementation and the layout of what it keeps.
	Version string `json:"version,omitempty"`
	// Usage says how large the history is, in bytes.
	Usage graphhistory.Usage `json:"usage"`
	// HistoryStart is the earliest instant the history answers for the connection the request names, and empty when the
	// request names none or nothing has been recorded for it.
	HistoryStart graphhistory.Instant `json:"historyStart"`
	// Settings lists what the implementation runs with, for a person to read.
	Settings []graphhistory.Setting `json:"settings"`
	// Promptness is how soon the history commits what the host reports: the level the person chose, as the history says it runs
	// with it. Empty when the history does not say, which a window takes for one that cannot follow changes as they happen.
	Promptness graphhistory.Promptness `json:"promptness"`
	// NeighbourhoodDepth is how many steps around a resource a graph view shows to begin with: the person's setting.
	NeighbourhoodDepth int `json:"neighbourhoodDepth"`
	// Recording says what the host records of the connection the request names, when recording is on for it.
	Recording *GraphHistoryRecording `json:"recording,omitempty"`
}

// GraphHistoryRecording says what the host records of one connection whose recording is on, and what it leaves out.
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
	Cleared graphhistory.Instant `json:"cleared"`
	// Clearing is true while a person's choice to clear the history the connection records into is waiting or being done and the connection has no
	// other history to read: Environment is false then, and no kind of the connection is recorded, until the host has finished. A window says it in place of
	// "starting": the history is not starting, it is being cleared, and records again when it has been. A connection with another history that is not being
	// cleared says Environment and not this, and is read from that one.
	Clearing bool `json:"clearing"`
	// Types says, for each type the host decided about, whether it records it, and why not when it does not.
	Types []GraphHistoryRecordedType `json:"types"`
	// UnrecordedRelationships lists the relationship types the plugin declares of which the host records no edge: the ones
	// that select by labels, and the ones the plugin leaves to its own resolution.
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

// GraphHistoryRequest asks for versions or action runs of one resource, newest first.
type GraphHistoryRequest struct {
	// Target names the connection and the resource. Action runs require an exact incarnation.
	Target GraphHistoryTarget `json:"target"`
	// From is the earliest instant, inclusive, and empty for the start of the history. To is the end, exclusive, and empty
	// for now. For action runs the window applies to the time the run finished.
	From graphhistory.Instant `json:"from"`
	To   graphhistory.Instant `json:"to"`
	// Limit is the page size: 50 when zero, at most 500 versions or 200 action runs.
	Limit int `json:"limit"`
	// Cursor continues a result: the next of the page before it.
	Cursor string `json:"cursor"`
}

// GraphActionRun describes a run only in relation to the requested incarnation.
type GraphActionRun struct {
	RunID        string               `json:"runID"`
	ActionID     string               `json:"actionID"`
	ActorKind    string               `json:"actorKind"`
	SessionLabel string               `json:"sessionLabel"`
	Started      graphhistory.Instant `json:"started"`
	Finished     graphhistory.Instant `json:"finished"`
	Outcome      string               `json:"outcome"`
	Role         string               `json:"role"`
	Disposition  string               `json:"disposition"`
	Incomplete   bool                 `json:"incomplete"`
}

// GraphActionRunsResult is a page of action runs at the requested incarnation.
type GraphActionRunsResult struct {
	Runs []GraphActionRun `json:"runs"`
	Next string           `json:"next"`
}

// GraphHistoryNeighbourhoodRequest asks for the resources around one resource.
type GraphHistoryNeighbourhoodRequest struct {
	// Target names the connection and the resource. The resource is required.
	Target GraphHistoryTarget `json:"target"`
	// At is the instant to read, and now when empty.
	At graphhistory.Instant `json:"at"`
	// Up and Down are how far to follow the edges around the resource, from zero to five. Each edge is followed in the
	// sense of its relationship, which reads from one resource to another whichever end the history stores it on: Down
	// follows it from the resource it reads from to the one it reads to, and Up the other way. From a pod, Up reaches the
	// resources that own it and Down the node it runs on; from a deployment, Down reaches the pods it owns.
	Up   int `json:"up"`
	Down int `json:"down"`
	// Relationships limits the edges followed. Empty follows every relationship.
	Relationships []string `json:"relationships"`
	// MaxNodes is the most nodes the result holds, the resource included: 250 when zero, at most 250.
	MaxNodes int `json:"maxNodes"`
}

// GraphHistoryResource names a recorded resource the way the host names every resource, for one of the caller's
// connections. A resource of the history carries the current authority of its connection, so a view can open it live
// when it still exists.
//
// The service names every resource it returns this way, and adds the key of its address to each.
type GraphHistoryResource struct {
	PluginID  string                       `json:"pluginID"`
	Route     resourcev2.AccessRoute       `json:"route"`
	Reference resourcev2.ResourceReference `json:"reference"`
	// AddressKey is the host's canonical key of the address of the resource, the value a live record of the same resource
	// carries as its address key. A window draws the visual the host assigns to this very resource from it
	// (`resourceVisualKey`), and compares resources by it; it never builds one. It is computed from the address that the
	// resource has now, with the current authority of its connection, for a resource that no longer exists as for one that
	// does: the host keeps no visual for a resource that is gone, so a window that asks for it is answered with the default
	// of its type, and a view that opens it live may find nothing. Whether to open it is for the view to decide, from the
	// state the answer gave.
	AddressKey string `json:"addressKey"`
}

// GraphHistoryNode is one resource of a neighbourhood.
type GraphHistoryNode struct {
	Resource GraphHistoryResource `json:"resource"`
	// Depth is the distance from the resource that was asked about, in edges followed in the sense of their relationships:
	// zero for it, negative for the resources reached by Up, positive for the ones reached by Down.
	Depth int `json:"depth"`
	// State says whether the resource exists now. A view offers a live link only to a resource that is live.
	State graphhistory.NodeState `json:"state"`
	// Unresolved is true when the history holds no state of the resource at the instant that was read, and the resource is in
	// the answer only because a relationship names it: it was never listed, or not yet listed then. A view draws it as a
	// resource that a relationship refers to and the history has not recorded, and offers no history of it at that instant. Its
	// State says only how the name stands now: live when something of that name exists now, removed when nothing does. See
	// graphhistory.Node.
	Unresolved bool `json:"unresolved"`
}

// GraphHistoryEdge is a relationship between two nodes of a neighbourhood, as it was recorded. It reads from Source to
// Target in the sense Type has, whichever end the history stored it on: for "owns", Source is the owner.
type GraphHistoryEdge struct {
	// Source and Target are positions in Nodes.
	Source int `json:"source"`
	Target int `json:"target"`
	// Type is the relationship under which the edge was recorded.
	Type  string `json:"type"`
	Label string `json:"label"`
	// From is the instant the edge began, and To the instant it ended, empty while it is current.
	From graphhistory.Instant `json:"from"`
	To   graphhistory.Instant `json:"to"`
}

// GraphHistoryNeighbourhood is the resources around one resource and the edges between them. The first node is the
// resource that was asked about.
type GraphHistoryNeighbourhood struct {
	Nodes      []GraphHistoryNode      `json:"nodes"`
	Edges      []GraphHistoryEdge      `json:"edges"`
	Coverage   graphhistory.Coverage   `json:"coverage"`
	Truncation graphhistory.Truncation `json:"truncation"`
	// Settled is the instant up to which this answer is complete for what the caller may read: every change the history was given at
	// or before it had been committed before the answer was read, so an answer as of now holds all of them and nothing recorded later
	// can add to what happened at or before it. It is the history's claim for this answer and this caller alone, never broadcast, and
	// the instants of two answers compare only when what the caller could read was the same for both. Empty when the history cannot
	// say; a window then claims nothing of how complete the answer is. See graphhistory.HistoryResult.Settled.
	Settled graphhistory.Instant `json:"settled,omitempty"`
}

// GraphHistoryFindRequest asks which resources of one type have a name that begins with a prefix, as of an instant or now.
//
// The read is of one type of one connection, within one scope or within every scope the caller may read. It finds the
// resources that exist at the instant: one that was removed before it, or began after it, is not found, unless the request
// asks for the resources that were removed too (IncludeRemoved). Each match says whether it still exists now. Something that
// no longer exists is found as of an instant at which it did, or by asking for the removed resources.
type GraphHistoryFindRequest struct {
	// Target names the connection. A connection is required, and a resource is not allowed.
	Target GraphHistoryTarget `json:"target"`
	// Type is the resource type token of the plugin's catalog. It is required.
	Type string `json:"type"`
	// Scope is the identity dimensions of the resources, as their addresses have them. Empty means every scope of the type
	// that the caller may read.
	Scope []resourcev2.ScopeEntry `json:"scope"`
	// Prefix is what the name of a resource begins with, byte for byte: no wildcard and no folding of case. Empty lists the
	// type. At most 512 bytes.
	Prefix string `json:"prefix"`
	// At is the instant to read, and now when empty.
	At graphhistory.Instant `json:"at"`
	// Limit is the page size: 50 when zero, at most 250.
	Limit int `json:"limit"`
	// Cursor continues a result: the next of the page before it.
	Cursor string `json:"cursor"`
	// IncludeRemoved asks for the resources that were removed before the instant as well: each is returned as its last state,
	// with removed set. A find of a whole type, or with a short prefix, may meet the bound on the work of the read often, and
	// its page is then short, or empty, and has a cursor: follow the cursor until it is empty, and never take an empty page
	// for the end of the list. See graphhistory.FindQuery.
	IncludeRemoved bool `json:"includeRemoved"`
}

// GraphHistoryMatch is one resource of a find: one that exists at the instant that was read, as it was then or, when the find
// asked for the resources that were removed, one that did not exist then and had existed before it, as its last state. What
// each combination of Removed and State means is set out in the documentation of graphhistory.Match.
type GraphHistoryMatch struct {
	Resource GraphHistoryResource `json:"resource"`
	// State says whether the resource exists now, compared with the state that was returned of it. A view offers a live link
	// only to a resource that is live.
	State graphhistory.NodeState `json:"state"`
	// Removed is true when the resource did not exist at the instant that was read. Only a find that asked for the removed
	// resources has such a match.
	Removed bool `json:"removed"`
	// RemovedAt is when the last state of a removed resource ended, as the host noticed it: at or before the instant that was
	// read. It is empty when Removed is false.
	RemovedAt graphhistory.Instant `json:"removedAt"`
	// RemovedGap says of RemovedAt what AtGap says of the instant of a change: the resource was removed some time after
	// RemovedGap and no later than RemovedAt. It is empty when the host saw the removal, and when Removed is false.
	RemovedGap graphhistory.Instant `json:"removedGap"`
}

// GraphHistoryMatches is a page of the resources a find matched, in ascending order of scope and then name, byte for byte.
// Its truncation names rows when the page limit cut the answer, and scan when the bound on the work of the read did. A find
// that asked for the removed resources of a history that the retention has trimmed has beforeHistoryStart in its coverage:
// the resources that were removed before historyStart are not found, whether or not there were any.
type GraphHistoryMatches struct {
	Matches []GraphHistoryMatch `json:"matches"`
	// Next is the cursor of the next page, empty when this is the last. A page may hold fewer matches than its limit, or
	// none, and still have one, when the bound on the work of the read ended it: an empty page is not the end of the list.
	Next       string                  `json:"next"`
	Coverage   graphhistory.Coverage   `json:"coverage"`
	Truncation graphhistory.Truncation `json:"truncation"`
	// Settled is the instant up to which this answer is complete for what the caller may read: see GraphHistoryNeighbourhood.Settled.
	Settled graphhistory.Instant `json:"settled,omitempty"`
}

// GraphHistoryChangesRequest asks what changed among one resource and its neighbours in a window.
//
// The scope is the resource of the target and the resources around it, as a neighbourhood has them. In time, it is the
// union of the neighbourhood as it was at the start of the window and as it was at its end. A resource that was linked
// to the target only inside the window, and is no longer linked at its end, is in neither, so its changes may be
// missing: a view that shows the result says so. No whole type and no whole connection is a scope.
type GraphHistoryChangesRequest struct {
	// Target names the connection and the resource. The resource is required.
	Target GraphHistoryTarget `json:"target"`
	// Up and Down are how far to follow the edges around the resource, from zero to five, as a neighbourhood follows
	// them: each edge in the sense of its relationship (see GraphHistoryNeighbourhoodRequest). Zero and zero is the
	// resource alone.
	Up   int `json:"up"`
	Down int `json:"down"`
	// Relationships limits the edges followed. Empty follows every relationship.
	Relationships []string `json:"relationships"`
	// From is the start of the window, exclusive, and To its end, inclusive. Empty To means now.
	From graphhistory.Instant `json:"from"`
	To   graphhistory.Instant `json:"to"`
	// Limit is the page size: 200 when zero, at most 1000.
	Limit int `json:"limit"`
	// Cursor continues a result: the next of the page before it.
	Cursor string `json:"cursor"`
}

// GraphHistoryNodeChange is a change of one resource, without its labels and attributes.
type GraphHistoryNodeChange struct {
	Kind graphhistory.ChangeKind `json:"kind"`
	At   graphhistory.Instant    `json:"at"`
	// AtGap is the start of the gap in which the change lies, and empty when it was seen as it happened: see
	// [graphhistory.NodeChange.AtGap].
	AtGap    graphhistory.Instant `json:"atGap"`
	Resource GraphHistoryResource `json:"resource"`
}

// GraphHistoryEdgeChange is a change of one relationship. Like [GraphHistoryEdge], it reads from Source to Target in the
// sense Type has.
type GraphHistoryEdgeChange struct {
	Kind graphhistory.ChangeKind `json:"kind"`
	At   graphhistory.Instant    `json:"at"`
	// AtGap is the start of the gap in which the change lies, and empty when it was seen as it happened: see
	// [graphhistory.NodeChange.AtGap]. It is the gap of the resource that holds the relationship in the history, which is
	// Source or Target according to the sense of the relationship.
	AtGap  graphhistory.Instant `json:"atGap"`
	Source GraphHistoryResource `json:"source"`
	Target GraphHistoryResource `json:"target"`
	Type   string               `json:"type"`
	Label  string               `json:"label"`
}

// GraphHistoryChanges is a page of changes in order of time.
type GraphHistoryChanges struct {
	Nodes []GraphHistoryNodeChange `json:"nodes"`
	Edges []GraphHistoryEdgeChange `json:"edges"`
	// Next is the cursor of the next page, empty when this is the last.
	Next       string                  `json:"next"`
	Coverage   graphhistory.Coverage   `json:"coverage"`
	Truncation graphhistory.Truncation `json:"truncation"`
	// Settled is the instant up to which this answer is complete for what the caller may read: see GraphHistoryNeighbourhood.Settled.
	// A window that has the changes up to the Settled of an answer reads the next ones after it, from the same list of what the
	// caller may read.
	Settled graphhistory.Instant `json:"settled,omitempty"`
}

// GraphHistoryUnit names a population of a connection: the resources of one type in one scope.
type GraphHistoryUnit struct {
	// Type is the resource type token of the plugin's catalog.
	Type string `json:"type"`
	// Scope is the identity dimensions of the resources, as their addresses have them. Empty means every scope of the
	// type.
	Scope []resourcev2.ScopeEntry `json:"scope"`
}

// GraphHistoryCoverageRequest asks since when, and when not, populations of a connection were observed.
//
// A request that names units asks about exactly those, and the answer holds an entry for each that was ever observed,
// however long ago. A request that names none asks to discover what is observed now: the populations of the connection
// that are being observed or hold a resource that is live, all of them or those of one type. A population observed
// only in the past is not found by discovery: it appears only when named. A unit the caller may not read is not found,
// as a resource the caller may not read is not.
type GraphHistoryCoverageRequest struct {
	// Target names the connection. A connection is required, and a resource is not allowed.
	Target GraphHistoryTarget `json:"target"`
	// Units are the populations to ask about, at most 256. Empty asks to discover.
	Units []GraphHistoryUnit `json:"units"`
	// Type limits discovery to one resource type. It is refused together with units.
	Type string `json:"type"`
	// From and To are the window to look for gaps in. Empty To means now.
	From graphhistory.Instant `json:"from"`
	To   graphhistory.Instant `json:"to"`
}

// GraphHistoryStatementRequest asks for one read-only statement to be run over what the caller may read.
type GraphHistoryStatementRequest struct {
	// Target is the connection to read, or every connection the caller can reach when it names none.
	Target GraphHistoryTarget `json:"target"`
	// Text is the statement, at most 16 KiB.
	Text string `json:"text"`
	// Params are the parameters of the statement, a JSON object of at most 16 KiB, opaque to the host.
	Params json.RawMessage `json:"params"`
	// At is the instant the statement reads as of, and now when empty. It is a parameter of the request: the host never edits the
	// text of a statement to apply it. A statement whose text says AS OF reads as of that instant instead.
	At graphhistory.Instant `json:"at"`
	// Explain asks for the plan of the statement instead of its rows.
	Explain bool `json:"explain"`
	// MaxRows bounds the rows: 1000 when zero, at most 10000.
	MaxRows int `json:"maxRows"`
}

// GraphHistoryStatementResult is the answer to a statement: the envelope of its result, or the diagnostic of its
// refusal, and never both.
type GraphHistoryStatementResult struct {
	// EnvelopeVersion is the version of the envelope. A window rejects a version it does not know. It is zero when the
	// statement was refused.
	EnvelopeVersion int `json:"envelopeVersion"`
	// Envelope is the JSON document of the result, null when the statement was refused.
	Envelope json.RawMessage `json:"envelope"`
	// Diagnostic says what is wrong with a statement that was refused, and where. It is null when the statement ran.
	// A statement refused without a diagnostic is not a result: it is the host's error for an invalid request. A
	// diagnostic describes the statement the caller wrote and holds nothing else, so a window may show it beside the text.
	Diagnostic *graphhistory.Diagnostic `json:"diagnostic"`
	// Settled is the instant up to which this answer is complete for what the caller may read: see GraphHistoryNeighbourhood.Settled.
	Settled graphhistory.Instant `json:"settled,omitempty"`
}

// GraphHistoryCatalogRequest asks what the history of a connection holds.
type GraphHistoryCatalogRequest struct {
	// Target is the connection to read, or every connection the caller can reach when it names none.
	Target GraphHistoryTarget `json:"target"`
}
