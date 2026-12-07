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
// about the history as a whole, and one that names a connection has that connection admitted and reads its history start.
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
}

// GraphHistoryRequest asks for the versions of one resource, newest first.
type GraphHistoryRequest struct {
	// Target names the connection and the resource. The resource is required.
	Target GraphHistoryTarget `json:"target"`
	// From is the earliest instant, inclusive, and empty for the start of the history. To is the end, exclusive, and empty
	// for now.
	From graphhistory.Instant `json:"from"`
	To   graphhistory.Instant `json:"to"`
	// Limit is the number of versions of a page: 50 when zero, at most 500.
	Limit int `json:"limit"`
	// Cursor continues a result: the next of the page before it.
	Cursor string `json:"cursor"`
}

// GraphHistoryNeighbourhoodRequest asks for the resources around one resource.
type GraphHistoryNeighbourhoodRequest struct {
	// Target names the connection and the resource. The resource is required.
	Target GraphHistoryTarget `json:"target"`
	// At is the instant to read, and now when empty.
	At graphhistory.Instant `json:"at"`
	// Up and Down are how far to follow the edges that point at the resource and the edges that start at it, from zero to
	// five.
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
type GraphHistoryResource struct {
	PluginID  string                       `json:"pluginID"`
	Route     resourcev2.AccessRoute       `json:"route"`
	Reference resourcev2.ResourceReference `json:"reference"`
}

// GraphHistoryNode is one resource of a neighbourhood.
type GraphHistoryNode struct {
	Resource GraphHistoryResource `json:"resource"`
	// Depth is the distance from the resource that was asked about: zero for it, negative above it, positive below it.
	Depth int `json:"depth"`
	// State says whether the resource exists now. A view offers a live link only to a resource that is live.
	State graphhistory.NodeState `json:"state"`
}

// GraphHistoryEdge is a relationship between two nodes of a neighbourhood, as it was recorded.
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
	// Up and Down are how far to follow the edges that point at the resource and the edges that start at it, from zero to
	// five. Zero and zero is the resource alone.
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
	Kind     graphhistory.ChangeKind `json:"kind"`
	At       graphhistory.Instant    `json:"at"`
	Resource GraphHistoryResource    `json:"resource"`
}

// GraphHistoryEdgeChange is a change of one relationship.
type GraphHistoryEdgeChange struct {
	Kind   graphhistory.ChangeKind `json:"kind"`
	At     graphhistory.Instant    `json:"at"`
	Source GraphHistoryResource    `json:"source"`
	Target GraphHistoryResource    `json:"target"`
	Type   string                  `json:"type"`
	Label  string                  `json:"label"`
}

// GraphHistoryChanges is a page of changes in order of time.
type GraphHistoryChanges struct {
	Nodes []GraphHistoryNodeChange `json:"nodes"`
	Edges []GraphHistoryEdgeChange `json:"edges"`
	// Next is the cursor of the next page, empty when this is the last.
	Next       string                  `json:"next"`
	Coverage   graphhistory.Coverage   `json:"coverage"`
	Truncation graphhistory.Truncation `json:"truncation"`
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
}

// GraphHistoryCatalogRequest asks what the history of a connection holds.
type GraphHistoryCatalogRequest struct {
	// Target is the connection to read, or every connection the caller can reach when it names none.
	Target GraphHistoryTarget `json:"target"`
}
