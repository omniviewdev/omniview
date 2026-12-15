package graphquery

import "github.com/omniviewdev/omniview/backend/pkg/graphhistory"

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
	// MaxCursorBytes is the longest cursor.
	MaxCursorBytes = graphhistory.MaxCursorBytes
)

// The limits of the live graph, which the seam does not bound.
const (
	// MaxRelated is the most resources a read of what is related to one resource returns: the cap of the live graph.
	MaxRelated = 10_000
	// DefaultRelated is how many an agent is given when it names no limit.
	DefaultRelated = 1_000
)
