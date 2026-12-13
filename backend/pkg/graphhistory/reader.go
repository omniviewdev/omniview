package graphhistory

import (
	"context"
	"encoding/json"
)

// Hard bounds of the reads. The host holds a request to them before it asks the implementation, which holds itself to
// them too, and every result says when a bound cut it.
const (
	// DefaultHistoryVersions is the page size of a history that leaves Limit at zero.
	DefaultHistoryVersions = 50
	// MaxHistoryVersions is the most versions one page of a history holds.
	MaxHistoryVersions = 500
	// MaxNeighbourhoodDepth is the deepest a neighbourhood goes, in each direction.
	MaxNeighbourhoodDepth = 5
	// MaxNeighbourhoodNodes is the most nodes a neighbourhood holds, the root included. A neighbourhood that leaves
	// MaxNodes at zero gets this many.
	MaxNeighbourhoodNodes = 250
	// MaxRelationshipFilters is the most relationships a neighbourhood may be limited to.
	MaxRelationshipFilters = 64
	// DefaultChangeEntries is the page size of changes that leaves Limit at zero.
	DefaultChangeEntries = 200
	// MaxChangeEntries is the most entries one page of changes holds, nodes and links together.
	MaxChangeEntries = 1000
	// DefaultFindResults is the page size of a find that leaves Limit at zero.
	DefaultFindResults = 50
	// MaxFindResults is the most resources one page of a find holds.
	MaxFindResults = 250
	// MaxCursorBytes is the longest cursor. It is long enough to hold the longest scope key and the longest name of a
	// resource, which a find continues from, with room for what an implementation adds.
	MaxCursorBytes = 2*MaxNameBytes + 128
	// MaxUnobserved is the most populations a [Coverage] lists as not observed.
	MaxUnobserved = 100
	// MaxCoverageGaps is the most gaps one population of a coverage result lists.
	MaxCoverageGaps = 200
	// MaxCoverageUnits is the most units one coverage read names.
	MaxCoverageUnits = 256
	// MaxDiagnosticRunes is the longest message of a [Diagnostic], in characters.
	MaxDiagnosticRunes = 256
	// MaxCatalogEntries is the most entries each list of a catalog holds.
	MaxCatalogEntries = 1000
	// MaxStatementBytes is the longest statement text.
	MaxStatementBytes = 16 << 10
	// MaxStatementParamsBytes is the longest encoding of the parameters of a statement.
	MaxStatementParamsBytes = 16 << 10
	// MaxStatementRows is the most rows a statement returns. A statement that leaves MaxRows at zero gets 1000.
	MaxStatementRows = 10_000
)

// Reader answers the reads of the history. Every call carries a context with a deadline, and returns when it ends.
//
// Every read but Info carries an allow list: the populations the caller may read, computed by the host from the caller's
// permissions at the time of the call. An implementation reads nothing outside it. A resource, an edge or a
// coverage entry that belongs to a population the list leaves out does not exist for the read: it is not returned, not
// counted, not expanded through and not named in a result, and a root it leaves out is [ErrNotFound], as is a resource that never
// was recorded, so that the two cannot be told apart. An empty list admits nothing and is [ErrInvalid]; see
// [ValidateAllow].
//
// A read at an instant, or over a window, that reaches before the history start is not an error: it returns what the
// history holds from its start on, with [Coverage.BeforeHistoryStart] set, or an empty result when the instant itself
// lies before it. A read never takes what was not observed for what did not change: [Coverage] says which populations
// were not observed and when.
type Reader interface {
	// Info says whether the history can be served, and how large it is. It is the one call that needs no allow list, and
	// it never returns [ErrUnavailable]: an unavailable backend answers with Available false and a Reason.
	Info(ctx context.Context) (Info, error)
	// History returns the versions of one resource, newest first, a page at a time.
	History(ctx context.Context, query HistoryQuery) (HistoryResult, error)
	// ActionRuns pages terminal attempts that link to one exact identity and incarnation. It returns only links
	// that match that identity, even when the caller may read a run's other links. It does not resolve other runs
	// or require the resource to still exist. An unauthorized root or unknown or clearing environment is [ErrNotFound].
	// An error returns no rows or continuation, never part of a page.
	ActionRuns(ctx context.Context, query ActionRunsQuery) (ActionRunsResult, error)
	// Neighbourhood returns the resources around one resource, in both directions, as of an instant or now.
	Neighbourhood(ctx context.Context, query NeighbourhoodQuery) (NeighbourhoodResult, error)
	// Find returns the resources of one type whose names begin with a prefix, as of an instant or now, in order of scope key
	// and name, a page at a time. See [FindQuery].
	Find(ctx context.Context, query FindQuery) (FindResult, error)
	// Changes returns what changed in a window among one resource and its neighbours, as slim entries. See
	// [ChangesQuery] for what the neighbours are, in time.
	Changes(ctx context.Context, query ChangesQuery) (ChangesResult, error)
	// Coverage returns, for the populations a query names, or for those it finds when it names none, since when each
	// has been observed and when it was not, within a window. See [CoverageQuery].
	Coverage(ctx context.Context, query CoverageQuery) (CoverageResult, error)
	// Statement runs one bounded, read-only statement and returns its result as a versioned envelope, which the host checks
	// with [StatementResult.Validate] and the window reads: the package documentation says what it holds ("What a statement
	// answers"), and that the implementation translates whatever it keeps in a form of its own. A statement it refuses is
	// [ErrInvalid], and when the implementation can say what is wrong with the text, the error is the one [RefuseStatement]
	// returns: see [Diagnostic].
	Statement(ctx context.Context, query StatementQuery) (StatementResult, error)
	// Catalog lists the types, relationships and label keys the allowed populations hold, with counts.
	Catalog(ctx context.Context, query CatalogQuery) (CatalogResult, error)
}

// Coverage tells how far to trust a result. A result that lacks what a person expects can be empty because nothing
// was there, or because nobody was looking: this is how the two are told apart.
type Coverage struct {
	// Partial is true when the answer depends on populations that were not observed at the instant of the read, or
	// throughout its window.
	Partial bool `json:"partial"`
	// Unobserved lists those populations, once each, at most MaxUnobserved of them, and only populations of the
	// allow list.
	Unobserved []Population `json:"unobserved"`
	// UnobservedTotal is the number of populations not observed, before the cap on Unobserved. It is zero exactly when
	// Partial is false.
	UnobservedTotal int `json:"unobservedTotal"`
	// HistoryStart is the earliest instant from which the history answers for what the read depends on. For one environment it
	// is the start of its history. A read that reaches before the first observation of a population its answer depends on
	// ([PopulationCoverage.FirstObserved]) names the latest of the start of the environment and of those first observations,
	// the first instant from which every population it depends on has a history. It is set whenever it is known, and always
	// when BeforeHistoryStart is.
	HistoryStart Instant `json:"historyStart"`
	// BeforeHistoryStart is true when the instant or the window of the read reaches before HistoryStart, so that the
	// answer covers only the part from HistoryStart on. It is never true of a result that is complete. A find that asks for
	// the resources that were removed ([FindQuery.IncludeRemoved]) reaches back without a bound, so it is true of it whenever
	// the retention has deleted history, whether or not a removed resource was left out.
	BeforeHistoryStart bool `json:"beforeHistoryStart"`
}

// Cause is a bound that cut a result.
type Cause string

// The bounds that cut a result. A result cut by several reports all of them.
const (
	// CauseDepth means a resource at the deepest level has a link to a resource the result lacks.
	CauseDepth Cause = "depth"
	// CauseNodes means the cap on nodes withheld a node.
	CauseNodes Cause = "nodes"
	// CauseEdges means the cap on links withheld a link.
	CauseEdges Cause = "edges"
	// CauseFanOut means a resource had more links in a direction than the implementation follows.
	CauseFanOut Cause = "fanOut"
	// CauseRows means the cap on rows or entries of the page was reached.
	CauseRows Cause = "rows"
	// CauseScan means the bound on the work of the read ended it before the answer was complete: a find did not examine every
	// resource of its scope, or a history, changes or find read did not read all the gaps of observation of its entries.
	CauseScan Cause = "scan"
)

// Truncation says whether a bound cut a result, and which. A result that is not truncated is the complete answer.
type Truncation struct {
	// Truncated is true exactly when Causes is not empty.
	Truncated bool `json:"truncated"`
	// Causes lists every bound that withheld something, and no other.
	Causes []Cause `json:"causes"`
}

// Cut returns the truncation by the given causes: not truncated when there are none.
func Cut(causes ...Cause) Truncation {
	return Truncation{Truncated: len(causes) > 0, Causes: append([]Cause{}, causes...)}
}

// EndReason says why a version ended. A version that is still current has none.
type EndReason string

// The reasons a version ends.
const (
	// EndChanged means a newer version replaced it.
	EndChanged EndReason = "changed"
	// EndRemoved means the source reported the resource gone.
	EndRemoved EndReason = "removed"
	// EndRecreated means the same name came back as another object, with another incarnation.
	EndRecreated EndReason = "recreated"
	// EndAbsent means an exhaustive listing no longer named it.
	EndAbsent EndReason = "absent"
)

// HistoryQuery asks for the versions of one resource.
type HistoryQuery struct {
	Node Ref `json:"node"`
	// From is the earliest instant of the window, inclusive. Empty puts no lower bound: the history reaches back to its
	// start.
	From Instant `json:"from"`
	// To is the end of the window, exclusive. Empty means now.
	To Instant `json:"to"`
	// Limit is the number of versions of a page: DefaultHistoryVersions when zero, at most MaxHistoryVersions.
	Limit int `json:"limit"`
	// Cursor continues a result: the Next of the page before it. It is opaque to the host.
	Cursor string `json:"cursor"`
	// Allow is what the caller may read.
	Allow []Population `json:"allow"`
}

// HistoryResult is a page of the versions of one resource.
type HistoryResult struct {
	// Versions are newest first.
	Versions []Version `json:"versions"`
	// Next is the cursor of the next page, empty when this is the last.
	Next       string     `json:"next"`
	Coverage   Coverage   `json:"coverage"`
	Truncation Truncation `json:"truncation"`
	// Settled is the instant up to which this answer is complete for the populations of Allow: see "What an answer is complete up
	// to" in the package documentation. Empty when the implementation cannot say.
	Settled Instant `json:"settled,omitempty"`
}

// Version is one state of a resource, over the interval in which it was current.
type Version struct {
	// From is the instant the version began, as the history noticed it.
	From Instant `json:"from"`
	// FromGap is set when the history noticed the version only at the first complete listing after a period in which its
	// population was not observed: the version began some time after FromGap, the last instant the population was observed
	// before that period, and no later than From. It is empty when the history saw the version begin, and for a version noticed
	// at the first listing of its population, which ends no gap. A result whose truncation names [CauseScan] may leave it empty
	// for a version that was found after a gap, because the history reads the gaps of the populations of a page within a bound.
	FromGap Instant `json:"fromGap"`
	// To is the instant it ended, empty while it is current.
	To Instant `json:"to"`
	// ToGap says of To what FromGap says of From: the version ended some time after ToGap and no later than To. It is empty
	// while the version is current, and when the history saw it end.
	ToGap Instant `json:"toGap"`
	// Incarnation is the plugin's identifier of the object, empty when none was given.
	Incarnation string `json:"incarnation"`
	// Labels are the labels of the version whose values the history holds. A label with an empty value is one of them, and no
	// value holds a control character: see [ValidLabelValue].
	Labels map[string]string `json:"labels"`
	// WithheldLabels are the keys, in the order of the keys, of the labels the resource carried in this version and whose
	// values the history does not hold: see [Upsert.WithheldLabels]. A view says that the resource has the label and that
	// its value is not recorded, and never that it has none or an empty one. A key is in Labels or here and never both.
	// The list is empty, never null, when there is none.
	WithheldLabels []string `json:"withheldLabels"`
	// Attributes is the recorded projection of the version, a JSON object, or empty for none. A fact its plugin declares as
	// last known holds the value it had when the version began. While the host goes on observing the resource's type a
	// change of such facts alone opens no version, and the first listing after it starts observing the type again may open
	// one for a resource whose only difference from its live version is one of them: see [Upsert.Attributes].
	Attributes json.RawMessage `json:"attributes"`
	// EndReason says why the version ended, and is empty while it is current.
	EndReason EndReason `json:"endReason"`
	// SourceRevision is the plugin's revision of the version, evidence only.
	SourceRevision string `json:"sourceRevision"`
	// EventTime is the plugin's own time for the change that began the version, evidence only. It never bounds or orders
	// versions, and is empty when the plugin gave none.
	EventTime Instant `json:"eventTime"`
	// EndEventTime is the plugin's time for the removal that ended the version, evidence only.
	EndEventTime Instant `json:"endEventTime"`
}

// NeighbourhoodQuery asks for the resources around one resource.
//
// The reads agree with each other. A read of the state now (At empty) and a read of the instant now are the same read: a
// resource with nothing live is removed in both. A root that has no version at the instant that was read is answered in two ways
// only. When it was removed before the instant it is returned as the last state it had, standing removed, or historical when its
// name is another object now. When a relationship names it at the instant it is returned as a node that is [Node.Unresolved].
// For any other root the answer holds no node, and its coverage says why: the instant lies before the history of its
// population ([Coverage.BeforeHistoryStart]), or the population was not observed then ([Coverage.Partial]).
type NeighbourhoodQuery struct {
	Root Ref `json:"root"`
	// At is the instant to read, and now when empty.
	At Instant `json:"at"`
	// Up and Down say how far to follow the edges around the root, at most MaxNeighbourhoodDepth each. An edge is followed
	// in the sense of its relationship, which is not always the direction it is stored in. A relationship reads from one
	// resource to another: "owns" reads from the owner to what it owns. Down follows an edge from the resource its
	// relationship reads from to the one it reads to, and Up follows it the other way: from a pod, Up reaches the
	// resources that own it, and from a deployment, Down reaches the pods it owns. An edge is stored on its holder,
	// pointing at its target, and reads from the holder to the target unless it is [Edge.Inverse], when it reads from the
	// target to the holder. So Down crosses a stored edge from its holder to its target, and an inverse one from its
	// target to its holder, and Up crosses each the other way.
	Up   int `json:"up"`
	Down int `json:"down"`
	// Relationships limits the edges followed to these stored relationships. Empty follows every relationship.
	Relationships []string `json:"relationships"`
	// MaxNodes is the most nodes the result holds, the root included. Zero takes MaxNeighbourhoodNodes, and a larger
	// value is lowered to it.
	MaxNodes int `json:"maxNodes"`
	// Allow is what the caller may read. A resource outside it does not exist for the read: it is not a node of the result and
	// is not walked through, and a link is returned only when both of its ends are in the list, so that no link names a node
	// that is not returned. A population outside it is not named in the coverage of the result.
	Allow []Population `json:"allow"`
}

// NodeState says how a resource of a neighbourhood or of a find stands now, compared with the state that was returned of it:
// the state it had at the instant that was read or, for a resource that a find returns as removed because it did not exist
// then (see [Match.Removed]), the last state it had before. A node that is [Node.Unresolved] has no state that was returned: its
// name is compared with nothing, and stands live when something of that name exists now and removed when nothing does.
type NodeState string

// The states of a node.
const (
	// NodeLive means the resource exists now, as the object that state is of.
	NodeLive NodeState = "live"
	// NodeHistorical means the name of the resource exists now as another object: the state that was returned is from the
	// past, and a live view of the name shows something else.
	NodeHistorical NodeState = "historical"
	// NodeRemoved means the resource does not exist now.
	NodeRemoved NodeState = "removed"
)

// Node is one resource of a neighbourhood.
//
// Two questions are told apart that are easily taken for one. Unresolved asks whether the history holds a state of the resource
// at the instant that was read, and State asks how its name stands now. These are all the answers that go together:
//
//	Unresolved  State       the node
//	false       live        existed at the instant, and exists now as the same object
//	false       historical  existed at the instant, and its name now holds another object
//	false       removed     existed at the instant, and has been removed since
//	true        live        a relationship names it at the instant, the history holds no state of it then, and something of that name exists now
//	true        removed     a relationship names it at the instant, the history holds no state of it then, and nothing of that name exists now
//
// An unresolved node whose State is historical does not exist: there is no earlier state for the name to differ from.
type Node struct {
	Ref Ref `json:"ref"`
	// Depth is the distance from the root in edges followed in the sense of their relationships: zero for the root,
	// negative for the nodes reached by Up, positive for the nodes reached by Down. See [NeighbourhoodQuery.Up].
	Depth int `json:"depth"`
	// State says how the resource stands now.
	State NodeState `json:"state"`
	// Incarnation is the plugin's identifier of the object at the instant that was read, empty when none was given, and always
	// empty for a node that is Unresolved.
	Incarnation string `json:"incarnation"`
	// Unresolved is true when the history holds no state of the resource at the instant that was read, and the node is in the
	// result only because a relationship names it: the resource was never listed, or not yet listed then. A view draws it as a
	// resource that a relationship refers to and the history has not recorded, and offers no history of it at that instant. False
	// says that the resource existed at the instant. The root of a neighbourhood is unresolved only when it has no state at the
	// instant and a relationship names it then.
	Unresolved bool `json:"unresolved"`
}

// Link is an edge as the history returns it, in the orientation it was stored: from the resource that holds it to its
// target. Inverse says which way its relationship reads.
type Link struct {
	Source Ref `json:"source"`
	Target Ref `json:"target"`
	// Relationship is the name the edge was stored under, unchanged from [Edge.Relationship].
	Relationship string `json:"relationship"`
	// Inverse is [Edge.Inverse] as it was stored: true when Relationship reads from Target to Source, against the
	// direction of the link. Up and Down follow the link in the sense it reads in, and a view that presents it in that
	// sense swaps the two ends of a link that is inverse.
	Inverse bool   `json:"inverse"`
	Label   string `json:"label"`
	// From is the instant the edge began, and To the instant it ended, empty while it is current.
	From Instant `json:"from"`
	To   Instant `json:"to"`
}

// NeighbourhoodResult is the resources around a root and the links between them.
type NeighbourhoodResult struct {
	// Nodes holds the root first, then the others in the order of their distance. Every link has both of its ends
	// among the nodes.
	Nodes      []Node     `json:"nodes"`
	Links      []Link     `json:"links"`
	Coverage   Coverage   `json:"coverage"`
	Truncation Truncation `json:"truncation"`
	// Settled is the instant up to which this answer is complete for the populations of Allow: see "What an answer is complete up
	// to" in the package documentation. Empty when the implementation cannot say.
	Settled Instant `json:"settled,omitempty"`
}

// FindQuery asks which resources of one type have a name that begins with a prefix.
//
// The scope of the read is the resources of one type of one environment. Scope narrows it to one scope key, and when it is
// empty the read covers every scope of the type that Allow admits, as an empty scope does in a [Population]. No whole
// environment is a scope: no implementation can answer for one exactly. A name matches when it begins with Prefix, byte for
// byte: there is no wildcard and no folding of case, every character stands for itself, and an empty Prefix matches every
// name, which lists the type. A type, or a scope, that Allow leaves out is [ErrNotFound], as a root it leaves out is: the
// host never asks that.
//
// The read is as of At, or now when At is empty, and a match is a resource that exists then: one that was removed before At,
// or began after it, is not found, unless IncludeRemoved asks for the resources that were removed as well. A match says how it
// stands now (see [Match.State]), so that a read as of an instant before a resource was removed finds it, and says that it is
// gone.
//
// Matches come in ascending order of scope key and then name, byte for byte, a page at a time. A cursor holds no state of the
// history: it names where the order was left, so that following Next until it is empty returns every match once. A read of the
// state now is not a snapshot: a resource that is added or removed between two pages is found or missed according to where it
// sorts, and none is returned twice.
type FindQuery struct {
	Environment Environment `json:"environment"`
	// Type is the resource type token of the plugin's catalog. It is required.
	Type string `json:"type"`
	// Scope is a scope key. The empty scope means every scope of the type that Allow admits.
	Scope string `json:"scope"`
	// Prefix is what a name begins with, at most MaxNameBytes bytes of valid text: see [ValidText].
	Prefix string `json:"prefix"`
	// At is the instant to read, and now when empty.
	At Instant `json:"at"`
	// Limit is the page size: DefaultFindResults when zero, at most MaxFindResults.
	Limit int `json:"limit"`
	// Cursor continues a result: the Next of the page before it. It is opaque to the host.
	Cursor string `json:"cursor"`
	// Allow is what the caller may read. A resource outside it does not exist for the read.
	Allow []Population `json:"allow"`
	// IncludeRemoved asks for the resources that were removed as well: those that did not exist at the instant and had existed
	// before it, each returned as its last state, with [Match.Removed] set. A resource that never existed before the instant is
	// not one of them, and neither is one whose last state ended before the history start, which the retention deleted.
	//
	// A find without it examines the resources that exist at the instant, the live ones when At is empty. A find with it must
	// consider every resource of its scope that the history recorded, so the work of the read may follow the size of the scope
	// and not what is live in it, and a find of a whole type, or with a short prefix, may meet the bound on that work often. The
	// page that bound ends holds fewer matches than its limit, or none, and has a Next, and its truncation names [CauseScan]:
	// the caller continues from Next, page after page, until it is empty, and never takes an empty page for the end of the
	// list. A find that names its scope and a long prefix is the least likely to be cut.
	//
	// The history keeps only what its retention keeps. Once the retention has deleted history, a find with the option has
	// [Coverage.BeforeHistoryStart] set and [Coverage.HistoryStart] says since when the resources that were removed are found,
	// whether or not any was left out. A find without the option never reaches before the instant it reads.
	IncludeRemoved bool `json:"includeRemoved"`
}

// Match is one resource of a find.
//
// A find returns the resources that exist at the instant that was read, each as it was then. A find that asks for the
// resources that were removed ([FindQuery.IncludeRemoved]) returns, with them, those that did not exist at the instant and
// had existed before it, each as its last state: Removed is set, and RemovedAt says when that state ended.
//
// Two questions are told apart that are easily taken for one. Removed asks whether the resource existed at the instant that
// was read, and State asks how its name stands now, compared with the state that was returned of it. These are all the
// answers that go together:
//
//	Removed  State       the resource
//	false    live        existed at the instant, and exists now as the same object
//	false    historical  existed at the instant, and its name now holds another object
//	false    removed     existed at the instant, and has been removed since
//	true     removed     did not exist at the instant, its last state having ended, and does not exist now
//	true     live        did not exist at the instant, its last state having ended, and is back now as the same object
//	true     historical  did not exist at the instant, its last state having ended, and its name now holds another object
//
// A find of the state now, with no instant, returns the first and the fourth of these only: what it finds is live, or is
// removed.
type Match struct {
	Ref Ref `json:"ref"`
	// State says how the resource stands now, compared with the state that was returned of it, as it does for a node of a
	// neighbourhood: see [NodeState], and the table above.
	State NodeState `json:"state"`
	// Removed is true when the resource did not exist at the instant that was read, and Ref names one that had existed before
	// it. It is true only in a find that asked for the resources that were removed.
	Removed bool `json:"removed"`
	// RemovedAt is the instant the last state of a removed resource ended, as the history noticed it: at or before the instant
	// that was read. It is empty when Removed is false.
	RemovedAt Instant `json:"removedAt"`
	// RemovedGap says of RemovedAt what [Version.ToGap] says of To: the resource was removed some time after RemovedGap and no
	// later than RemovedAt. It is empty when the history saw the removal, and when Removed is false. A result whose truncation
	// names [CauseScan] may leave it empty for a removal that was found after a gap.
	RemovedGap Instant `json:"removedGap"`
}

// FindResult is a page of the resources a find matched, in ascending order of scope key and then name, byte for byte. Its
// truncation names CauseRows when the page limit cut the answer, and CauseScan when the bound on the work of the read did.
type FindResult struct {
	Matches []Match `json:"matches"`
	// Next is the cursor of the next page, empty when this is the last. A page may hold fewer matches than its limit, or
	// none, and still have a Next, when the bound on the work of the read ended it: an empty page is not the end of the list.
	Next       string     `json:"next"`
	Coverage   Coverage   `json:"coverage"`
	Truncation Truncation `json:"truncation"`
	// Settled is the instant up to which this answer is complete for the populations of Allow: see "What an answer is complete up
	// to" in the package documentation. Empty when the implementation cannot say.
	Settled Instant `json:"settled,omitempty"`
}

// ChangesQuery asks what changed among one resource and its neighbours in a window.
//
// The scope of the read is one resource, Root, and the resources around it, followed as [NeighbourhoodQuery] follows
// them: Up and Down give how far, Relationships which edges, and Allow what may be read. Zero and zero is the resource
// alone. No whole type and no whole environment is a scope: no implementation can answer for one exactly.
//
// In time, the scope is the union of two neighbourhoods of Root: the one as it was at the start of the window (at
// From, or at the start of the history when From is empty), and the one as it was at its end (at To, or now when To is
// empty). Each holds at most MaxNeighbourhoodNodes resources. The result holds the changes inside the window of every
// resource of the union, and of every link between two of them, whether or not the resource was a neighbour of Root
// while the change happened. A resource that was linked to Root only inside the window, and is no longer linked at its
// end, is in neither neighbourhood, so its changes may be missing: a result is not every change that touched a
// neighbour of Root in the window, and a view that shows it says so.
//
// The truncation of a result names the bounds that cut either neighbourhood, as that of [NeighbourhoodResult] does,
// except [CauseDepth]: the depth is what the caller chose as the scope, not a bound that cut it.
type ChangesQuery struct {
	Root Ref `json:"root"`
	// Up and Down are followed as [NeighbourhoodQuery] follows them, each edge in the sense of its relationship rather
	// than the direction it is stored in: at most MaxNeighbourhoodDepth each. See [NeighbourhoodQuery.Up].
	Up   int `json:"up"`
	Down int `json:"down"`
	// Relationships limits the edges followed to these stored relationships. Empty follows every relationship.
	Relationships []string `json:"relationships"`
	// From is the start of the window, exclusive, and To its end, inclusive. Empty To means now.
	From Instant `json:"from"`
	To   Instant `json:"to"`
	// Limit is the page size, nodes and links together: DefaultChangeEntries when zero, at most MaxChangeEntries.
	Limit int `json:"limit"`
	// Cursor continues a result: the Next of the page before it.
	Cursor string `json:"cursor"`
	// Allow is what the caller may read. A resource outside it is not in the scope, and a link is in it only when
	// both of its ends are.
	Allow []Population `json:"allow"`
}

// ChangeKind says what happened to a resource or a link.
type ChangeKind string

// The kinds of change.
const (
	// ChangeAdded means it began to exist in the window.
	ChangeAdded ChangeKind = "added"
	// ChangeRemoved means it stopped existing in the window.
	ChangeRemoved ChangeKind = "removed"
	// ChangeModified means a resource changed in the window: its labels or attributes differ.
	ChangeModified ChangeKind = "modified"
)

// NodeChange is a change of one resource, slim: it carries no labels and no attributes. A history of the resource
// holds them.
type NodeChange struct {
	Kind ChangeKind `json:"kind"`
	At   Instant    `json:"at"`
	// AtGap says of At what [Version.FromGap] says of From: the change happened some time after AtGap and no later than At.
	AtGap Instant `json:"atGap"`
	Ref   Ref     `json:"ref"`
	// Incarnation is the plugin's identifier of the object after the change, and before it for a removal.
	Incarnation string `json:"incarnation"`
}

// LinkChange is a change of one link.
type LinkChange struct {
	Kind ChangeKind `json:"kind"`
	At   Instant    `json:"at"`
	// AtGap is as [NodeChange.AtGap] is, for the population of the resource that holds the link: its Source.
	AtGap Instant `json:"atGap"`
	Link  Link    `json:"link"`
}

// ChangesResult is a page of changes in order of time.
type ChangesResult struct {
	Nodes []NodeChange `json:"nodes"`
	Links []LinkChange `json:"links"`
	// Next is the cursor of the next page, empty when this is the last.
	Next       string     `json:"next"`
	Coverage   Coverage   `json:"coverage"`
	Truncation Truncation `json:"truncation"`
	// Settled is the instant up to which this answer is complete for the populations of Allow: see "What an answer is complete up
	// to" in the package documentation. Empty when the implementation cannot say.
	Settled Instant `json:"settled,omitempty"`
}

// CoverageQuery asks since when, and when not, populations of an environment were observed.
//
// It has two forms. A query that names Units asks about exactly those populations, and the answer holds an entry for
// each that was ever observed, however long ago; a unit with no entry was never observed. A query that names none asks
// to discover what is observed: the populations of the environment that are observed now or hold a resource that is
// live now, all of them or, with Type, those of one type. A population that was observed only in the past is not found
// by discovery, because nothing marks it now: it appears only when named.
//
// Allow is permission, never selection: it limits what either form may return, and it names nothing to ask about.
type CoverageQuery struct {
	Environment Environment `json:"environment"`
	// Units names the populations to ask about, at most MaxCoverageUnits, each within Allow: see [ValidateUnits]. A
	// unit named twice is answered once. Empty asks to discover.
	Units []Unit `json:"units"`
	// Type limits discovery to one type. It is [ErrInvalid] together with Units.
	Type string `json:"type"`
	// From and To are the window to look for gaps in. Empty To means now, and empty From the start of the history of each
	// population: the instant it was first observed ([PopulationCoverage.FirstObserved]). Time before that is not a gap.
	From Instant `json:"from"`
	To   Instant `json:"to"`
	// Allow is what the caller may read. A unit outside it does not exist for the read, and is [ErrNotFound] as a root
	// outside it is: the host never asks that. A query that names no unit discovers populations, and discovers only those that
	// the list holds, in the scopes it names: a population outside the list is not found, whichever connection recorded it.
	Allow []Population `json:"allow"`
}

// Gap is an interval in which a population was not observed, after the population was first observed: the time before its first
// observation ([PopulationCoverage.FirstObserved]) is before its history, and is never a gap.
type Gap struct {
	From Instant `json:"from"`
	To   Instant `json:"to"`
}

// PopulationCoverage is how well one population was observed.
type PopulationCoverage struct {
	Population Population `json:"population"`
	// FirstObserved is the instant the population was first observed: when its first complete listing ended. It is the start
	// of its history. Before it the history holds nothing of the population, and that is not a gap. It is set for every
	// population that was ever observed, however long ago, and empty for one that never was, such as a population that
	// discovery lists because a resource of it is live and which has not been listed: the whole window is a gap then.
	FirstObserved Instant `json:"firstObserved"`
	// ObservedSince is the instant observation of the population began and has gone on since, empty when it is not
	// observed now. It is never before FirstObserved.
	ObservedSince Instant `json:"observedSince"`
	// Gaps are the intervals of the window in which the population was not observed, oldest first, at most
	// MaxCoverageGaps. When more exist the result is truncated by CauseRows. No gap begins before FirstObserved.
	Gaps []Gap `json:"gaps"`
}

// CoverageResult is the coverage of the populations of an environment.
type CoverageResult struct {
	Populations []PopulationCoverage `json:"populations"`
	Coverage    Coverage             `json:"coverage"`
	Truncation  Truncation           `json:"truncation"`
	// Settled is the instant up to which this answer is complete for the populations of Allow: see "What an answer is complete up
	// to" in the package documentation. Empty when the implementation cannot say.
	Settled Instant `json:"settled,omitempty"`
}

// StatementQuery asks for one statement to be run.
type StatementQuery struct {
	// Text is the statement, at most MaxStatementBytes bytes. It is read-only: a statement that writes is [ErrInvalid].
	Text string `json:"text"`
	// Params are the parameters of the statement, a JSON object of at most MaxStatementParamsBytes bytes, opaque to
	// the host. Empty means none.
	Params json.RawMessage `json:"params"`
	// At is the instant the statement reads as of, and now when empty. It is a parameter of the request, so that the text
	// stays as the person wrote it: the host never edits a statement. A statement whose text says AS OF reads as of that
	// instant, which overrides At, and a statement that reads a window (a procedure that takes its instants as arguments)
	// has no instant to apply. The envelope's meta says which instant the answer is as of. An instant before the history
	// starts has no history to read: the statement is [ErrNotFound].
	At Instant `json:"at"`
	// Explain asks for the plan of the statement instead of its rows.
	Explain bool `json:"explain"`
	// MaxRows bounds the rows: 1000 when zero, at most MaxStatementRows.
	MaxRows int `json:"maxRows"`
	// Allow is what the caller may read. The statement reads nothing outside it: no resource, relationship or population,
	// whatever its text asks. The host checks the resources and populations of the envelope against the list
	// ([StatementResult.ValidateWithin]), which is why every node and every end of a relationship carries its reference; the
	// text and numbers of the rows name no resource, and rest on the implementation.
	Allow []Population `json:"allow"`
}

// StatementResult is the result of a statement.
type StatementResult struct {
	// EnvelopeVersion is the version of the envelope: [StatementEnvelopeVersion], the only one the host reads. The window
	// rejects a version it does not know, and [StatementResult.Validate] refuses another.
	EnvelopeVersion int `json:"envelopeVersion"`
	// Envelope is the JSON document of the result, which the package documentation describes ("What a statement answers").
	// Its meta says how far to trust the answer, and which instant it is as of. The host reads only what Validate checks, and
	// passes the rest on.
	Envelope json.RawMessage `json:"envelope"`
	// Settled is the instant up to which this answer is complete for the populations of Allow: see "What an answer is complete up
	// to" in the package documentation. Empty when the implementation cannot say.
	Settled Instant `json:"settled,omitempty"`
}

// CatalogQuery asks what the allowed populations hold.
type CatalogQuery struct {
	// Allow is what the caller may read. The catalog counts nothing outside it, and lists no type that no population of it
	// holds. The host checks the type names against the list.
	Allow []Population `json:"allow"`
}

// CatalogEntry is a name with how many times it occurs.
type CatalogEntry struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

// CatalogResult lists what the allowed populations hold now, for completion and filters.
type CatalogResult struct {
	// Types are the resource types, with the number of resources of each.
	Types []CatalogEntry `json:"types"`
	// Relationships are the stored relationships, with the number of live edges of each.
	Relationships []CatalogEntry `json:"relationships"`
	// LabelKeys are the label keys, with the number of resources that hold each.
	LabelKeys  []CatalogEntry `json:"labelKeys"`
	Coverage   Coverage       `json:"coverage"`
	Truncation Truncation     `json:"truncation"`
	// Settled is the instant up to which this answer is complete for the populations of Allow: see "What an answer is complete up
	// to" in the package documentation. Empty when the implementation cannot say.
	Settled Instant `json:"settled,omitempty"`
}
