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

// GraphHistoryChangesRequest asks what changed in a window.
type GraphHistoryChangesRequest struct {
	// Target says where to look: one resource when it names one, and otherwise the connection it names. A connection
	// is required.
	Target GraphHistoryTarget `json:"target"`
	// Type limits a call about a connection to one resource type.
	Type string `json:"type"`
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

// GraphHistoryCoverageRequest asks since when, and when not, the populations of a connection were observed.
type GraphHistoryCoverageRequest struct {
	// Target names the connection. A connection is required, and a resource is not allowed.
	Target GraphHistoryTarget `json:"target"`
	// Type limits the answer to one resource type.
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

// GraphHistoryCatalogRequest asks what the history of a connection holds.
type GraphHistoryCatalogRequest struct {
	// Target is the connection to read, or every connection the caller can reach when it names none.
	Target GraphHistoryTarget `json:"target"`
}
