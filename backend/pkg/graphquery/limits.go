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
	// DefaultRelated is how many an agent is given when it names no limit.
	DefaultRelated = 1_000
)
