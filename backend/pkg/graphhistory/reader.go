package graphhistory

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"unicode/utf8"
)

// Hard bounds of the reads. The host holds a request to them before it asks the implementation, which holds itself to
// them too, and every result says when a bound cut it.
const (
	// DefaultHistoryVersions is the page size of a history that leaves Limit at zero.
	DefaultHistoryVersions = 50
	// MaxHistoryVersions is the most versions one page of a history holds.
	MaxHistoryVersions = 1000
	// MaxNeighbourhoodDepth is the deepest a neighbourhood goes, in each direction.
	MaxNeighbourhoodDepth = 5
	// MaxNeighbourhoodNodes is the most nodes a neighbourhood holds, the root included. A neighbourhood that leaves
	// MaxNodes at zero gets this many.
	MaxNeighbourhoodNodes = 250
	// MaxRelationshipFilters is the most relationships a neighbourhood may be limited to.
	MaxRelationshipFilters = 64
	// DefaultChangeEntries is the page size of changes that leaves Limit at zero.
	DefaultChangeEntries = 200
	// MaxChangeEntries is the most entries one page of changes holds, nodes, links and keys together. It is also the most entries a diff holds.
	MaxChangeEntries = 1000
	// DefaultFindResults is the page size of a find that leaves Limit at zero.
	DefaultFindResults = 50
	// MaxFindResults is the most resources one page of a find holds.
	MaxFindResults = 250
	// MaxFindLabels is the most labels a find may name.
	MaxFindLabels = 16
	// MaxAttributeNames is the most recorded facts a projection may name.
	MaxAttributeNames = 16
	// MaxAttributeNameBytes is the longest name of a recorded fact.
	MaxAttributeNameBytes = 64
	// MaxCount bounds each population count, a count of versions and a one-hop count without a breakdown by fact.
	MaxCount = 50_000
	// MaxTally bounds a count that reads node details or follows more than one hop.
	MaxTally = 1_000
	// MaxCountScan bounds the steps examined by one Count, Tally or Linked read, across all its populations or
	// roots in request order. A Count step is one admitted resource identity in scope and name order,
	// including a dead one, now as at a past instant. A walk step is one admitted directed edge interval in
	// walk order. Charge it before checking time (even a closed interval), relationship, far kind or whether
	// it reaches a new resource. Nothing outside Allow consumes a step. A link that keys made is a step only
	// while it holds at the instant (see [LinkedQuery]). See [Count].
	MaxCountScan = 100_000
	// MaxKindFilters is the most far types a tally or a linked read may name.
	MaxKindFilters = 64
	// MaxLinkedRoots is the most roots one linked read may name.
	MaxLinkedRoots = 50
	// DefaultLinkedPerRoot is the limit when PerRoot is zero.
	DefaultLinkedPerRoot = 10
	// MaxLinkedPerRoot is the most neighbours listed for any one root.
	MaxLinkedPerRoot = 100
	// MaxCursorBytes is the longest cursor. It is long enough to hold the longest environment handle, resource type, scope key and name of a
	// resource, which a find continues from, with room for what an implementation adds.
	MaxCursorBytes = 4*MaxNameBytes + 128
	// MaxUnobserved is the most populations a [Coverage] lists as not observed.
	MaxUnobserved = 100
	// MaxCoverageGaps is the most gaps one population of a coverage result lists.
	MaxCoverageGaps = 200
	// MaxCoverageUnits is the most units one coverage read names.
	MaxCoverageUnits = 256
	// MaxDiagnosticRunes is the longest message of a [Diagnostic], in characters.
	MaxDiagnosticRunes = 256
	// MaxDiagnosticCode is the longest code of a [Diagnostic], in characters.
	MaxDiagnosticCode = 32
	// MaxCatalogEntries is the most entries each list of a catalog holds.
	MaxCatalogEntries = 1000
	// MaxStatementBytes is the longest statement text.
	MaxStatementBytes = 16 << 10
	// MaxStatementParamsBytes is the longest encoding of the parameters of a statement.
	MaxStatementParamsBytes = 16 << 10
	// MaxStatementRows is the most rows a statement returns. A statement that leaves MaxRows at zero gets 1000.
	MaxStatementRows = 10_000
	// MaxPathHops is the most relationships a path crosses. A path that leaves MaxHops at zero is held to this many.
	MaxPathHops = 6
	// MaxPathNodes is the most resources a search for a path examines. A search that this bound ends before it found a path says so.
	MaxPathNodes = 1000
)

// Reader answers the reads of the history. Every call carries a context with a deadline, and returns when it ends.
// One read sees one snapshot. In particular, a concurrent change cannot split the presence of a root from
// its relationships, counts or facts, or split a Linked batch across different states of the history.
//
// Every read but Info carries an allow list: the populations the caller may read, computed by the host from the caller's
// permissions at the time of the call. An implementation reads nothing outside it. A resource, an edge or a
// coverage entry that belongs to a population the list leaves out does not exist for the read: it is not returned, not
// counted, not expanded through and not named in a result, and a root it leaves out is [ErrNotFound], as is a resource that never
// was recorded, so that the two cannot be told apart. Linked answers both with Found false in the root's place instead.
// An empty list admits nothing and is [ErrInvalid]; see
// [ValidateAllow]. The only exception is the existence of a key match described by [NeighbourhoodQuery.Beyond], never a resource or a value.
//
// A read at an instant, or over a window, that reaches before the history start is not an error: it returns what the
// history holds from its start on, with [Coverage.BeforeHistoryStart] set, or an empty result when the instant itself
// lies before it. Tally requires a root with state even then, and Linked answers Found false for a root without one.
// A read never takes what was not observed for what did not change: [Coverage] says which populations
// were not observed and when.
type Reader interface {
	// Info says whether the history can be served, and how large it is. It is the one call that needs no allow list, and
	// it never returns [ErrUnavailable]: an unavailable backend answers with Available false and a Reason.
	Info(ctx context.Context) (Info, error)
	// History returns the versions of one resource, newest first, a page at a time, or counts them in a window.
	History(ctx context.Context, query HistoryQuery) (HistoryResult, error)
	// ActionRuns pages terminal attempts that link to one exact identity and incarnation. It returns only links
	// that match that identity, even when the caller may read a run's other links. It does not resolve other runs
	// or require the resource to still exist. An unauthorized root or unknown or clearing environment is [ErrNotFound].
	// An error returns no rows or continuation, never part of a page.
	ActionRuns(ctx context.Context, query ActionRunsQuery) (ActionRunsResult, error)
	// PopulationActionRuns pages the terminal action attempts that link resources of populations, in order of time over a window, with a cursor
	// of its own. See [PopulationActionRunsQuery].
	PopulationActionRuns(ctx context.Context, query PopulationActionRunsQuery) (PopulationActionRunsResult, error)
	// Neighbourhood returns the resources around one resource, in both directions, as of an instant or now.
	Neighbourhood(ctx context.Context, query NeighbourhoodQuery) (NeighbourhoodResult, error)
	// Path returns the shortest chain of relationships between two resources, as of an instant or now. See [PathQuery].
	Path(ctx context.Context, query PathQuery) (PathResult, error)
	// Find returns the resources that hold a key or a name, carry labels or have a name that begins with a prefix, as of an instant or now,
	// in order of environment, type, scope key and name, a page at a time. See [FindQuery].
	Find(ctx context.Context, query FindQuery) (FindResult, error)
	// Count counts the resources of each population of the allow list at one instant.
	Count(ctx context.Context, query CountQuery) (CountResult, error)
	// Tally counts the resources a walk reaches, without listing them.
	Tally(ctx context.Context, query TallyQuery) (TallyResult, error)
	// Linked lists and counts the first hop of several roots in one read.
	Linked(ctx context.Context, query LinkedQuery) (LinkedResult, error)
	// Changes returns what changed in a window among one resource and its neighbours, as slim entries. See
	// [ChangesQuery] for what the neighbours are, in time.
	Changes(ctx context.Context, query ChangesQuery) (ChangesResult, error)
	// Diff returns what differs between two instants among one resource and its neighbours: the net of the changes between them. See
	// [DiffQuery].
	Diff(ctx context.Context, query DiffQuery) (DiffResult, error)
	// PopulationChanges returns what changed in a window in the resources of populations, in order of time and a page at a time: the feed that
	// a watch reads. See [PopulationChangesQuery].
	PopulationChanges(ctx context.Context, query PopulationChangesQuery) (ChangesResult, error)
	// KeyChanges returns the keys that began or ended in a window, of the resources the allow list holds, in order of time and a page at a
	// time: the feed that wakes a watch on a link when a resource of another plugin gains or loses the key that the link is made of. See
	// [KeyChangesQuery].
	KeyChanges(ctx context.Context, query KeyChangesQuery) (KeyChangesResult, error)
	// Coverage returns, for the populations a query names, or for those it finds when it names none, since when each
	// has been observed and when it was not, within a window. See [CoverageQuery].
	Coverage(ctx context.Context, query CoverageQuery) (CoverageResult, error)
	// Statement runs one bounded, read-only statement and returns its result as a versioned envelope, which the host checks
	// with [StatementResult.Validate] and the window reads: the package documentation says what it holds ("What a statement
	// answers"), and that the implementation translates whatever it keeps in a form of its own. The language of a statement
	// names no environment: the allow list of the query is the one thing that selects one. A statement it refuses is
	// [ErrInvalid], and when the implementation can say what is wrong with the text, the error is the one [RefuseStatement]
	// returns, with the code and the place of the fault: see [Diagnostic].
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
	// when BeforeHistoryStart is. A read depends on the populations that its allow list holds and on no other: where the history of a population that
	// the list leaves out starts is told by no read, however late that population began recording, and does not move HistoryStart or set BeforeHistoryStart.
	HistoryStart Instant `json:"historyStart"`
	// BeforeHistoryStart is true when the instant or the window of the read reaches before HistoryStart, so that the
	// answer covers only the part from HistoryStart on. It is never true of a result that is complete. A find that asks for
	// the resources that were removed ([FindQuery.IncludeRemoved]) reaches back without a bound, so it is true of it whenever
	// the retention has deleted history, whether or not a removed resource was left out.
	BeforeHistoryStart bool `json:"beforeHistoryStart"`
	// Dangling counts, in order of rule name, the references on nodes of a neighbourhood that match no other holder at its instant.
	// Count only reference rules selected by Links, Weak and Relationships. A holder outside Allow counts as a match only with Beyond.
	// No value or resource is named. Other reads and neighbourhoods with no such reference omit it.
	Dangling []DanglingCount `json:"dangling,omitempty"`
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
	// CauseFanOut means a resource had more links in a direction than the implementation follows, or a key join reached more holders than [MaxLinksPerReference]
	// ([LinkCut] says how many were left out).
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

// ValidateAttributeNames checks a projection. Names are literal top-level keys, not paths: a lower-case ASCII letter
// followed by up to 63 ASCII letters, digits or dots. A name repeated in the list still selects just one fact.
func ValidateAttributeNames(names []string) error {
	if len(names) > MaxAttributeNames {
		return fmt.Errorf("%w: a projection names at most %d facts", ErrInvalid, MaxAttributeNames)
	}
	for _, name := range names {
		if !validAttributeName(name) {
			return fmt.Errorf("%w: a fact name must match [a-z][a-zA-Z0-9.]{0,63}", ErrInvalid)
		}
	}
	return nil
}

func validAttributeName(name string) bool {
	if len(name) == 0 || len(name) > MaxAttributeNameBytes || name[0] < 'a' || name[0] > 'z' {
		return false
	}
	for i := 1; i < len(name); i++ {
		c := name[i]
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '.' {
			continue
		}
		return false
	}
	return true
}

// HistoryQuery asks for the versions of one resource.
type HistoryQuery struct {
	Node Ref `json:"node"`
	// From is the earliest instant of the window, inclusive. Empty puts no lower bound: the history reaches back to its
	// start.
	From Instant `json:"from"`
	// To is the end of the window, exclusive. Empty means now.
	To Instant `json:"to"`
	// Attributes limits each version to these recorded facts (see [ValidateAttributeNames]). Empty keeps the full projection.
	Attributes []string `json:"attributes,omitempty"`
	// CountOnly counts versions current at any time in [From, To) instead of returning a page. Limit and Attributes
	// do not narrow the count, and a cursor is invalid. A version ending at From or beginning at To does not count.
	CountOnly bool `json:"countOnly,omitempty"`
	// Limit is the number of versions of a page: DefaultHistoryVersions when zero, at most MaxHistoryVersions.
	Limit int `json:"limit"`
	// Cursor continues a result: the Next of the page before it. It is opaque to the host.
	Cursor string `json:"cursor"`
	// Allow is what the caller may read.
	Allow []Population `json:"allow"`
}

// Validate checks the reference, window, projection, page bounds and allow list. Only the implementation can interpret a cursor.
func (q HistoryQuery) Validate() error {
	if err := q.Node.Validate(); err != nil {
		return err
	}
	if err := ValidateAttributeNames(q.Attributes); err != nil {
		return err
	}
	if q.CountOnly && q.Cursor != "" {
		return fmt.Errorf("%w: a count of versions has no cursor", ErrInvalid)
	}
	return validFeed(q.From, q.To, q.Limit, MaxHistoryVersions, q.Cursor, q.Allow)
}

// HistoryResult is a page of the versions of one resource, or their count.
type HistoryResult struct {
	// Versions are newest first.
	Versions []Version `json:"versions"`
	// Count is present only for CountOnly, including when zero. Versions and Next are then empty.
	Count *Count `json:"count,omitempty"`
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
	// Attributes is the recorded projection of the version, a JSON object, or empty for none. When [HistoryQuery.Attributes]
	// names facts, it holds only those present in this version, as [Node.Attributes] does. A fact its plugin declares as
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
	// pointing at its target, and reads from the holder to the target when its sense is [SenseForward] and from the
	// target to the holder when it is [SenseInverse]. So Down crosses a forward edge from its holder to its target, and an
	// inverse one from its target to its holder, and Up crosses each the other way. An edge whose sense is [SenseSymmetric]
	// reads both ways and has no end to read from: Down and Up each cross it from either of its ends, so that a resource
	// reaches the one at the other end of it by Down and by Up alike, and is at the nearer distance (down, when both are one).
	Up   int `json:"up"`
	Down int `json:"down"`
	// Relationships limits the edges followed to these stored relationships. Empty follows every relationship.
	Relationships []string `json:"relationships"`
	// Links says whether the walk crosses the links that keys make, as it crosses the edges that resources declare: a link is followed in the
	// sense its rule gives it, is limited by Relationships like an edge, is returned among the Links of the result with its [LinkVia], and its
	// far end is a node of the walk. False crosses the declared edges alone. A walk that crosses links, and the path, changes and diff that cross them as it does, depend
	// on the start of the history of every environment that Allow holds, and not on their root's alone, so that they say [Coverage.BeforeHistoryStart] for an instant before
	// the latest of them. See [KeyLinkRule].
	Links bool `json:"links"`
	// Weak opts into weak as well as strong links when Links is set. Only the host sets it. Without it weak rules are not followed, counted against
	// any bound or reported in links, cuts, Beyond or Dangling.
	Weak bool `json:"weak"`
	// Beyond asks, with Links, for key matches outside Allow. Only the host sets it, after reach. Each visible [Node] lists each distinct
	// combination once: kind, rule, strength, environment and type of the far end; no value, name or count. The walk never crosses these
	// links or reports declared edges this way. Without Beyond the answer is the same whether an excluded resource exists or not.
	Beyond bool `json:"beyond"`
	// Attributes names the recorded facts to return on each node (see [ValidateAttributeNames]). Empty asks for none.
	Attributes []string `json:"attributes,omitempty"`
	// MaxNodes is the most nodes the result holds, the root included. Zero takes MaxNeighbourhoodNodes, and a larger
	// value is lowered to it. What does not fit is cut as [ShareFarEnds] and [ShareNodes] say.
	MaxNodes int `json:"maxNodes"`
	// Allow is what the caller may read. A resource outside it does not exist for the read: it is not a node of the result and
	// is not walked through, and a link is returned only when both of its ends are in the list, so that no link names a node
	// that is not returned. A population outside it is not named in the coverage of the result.
	Allow []Population `json:"allow"`
}

// Validate checks the root, instant, walk, projection, node limit and allow list.
func (q NeighbourhoodQuery) Validate() error {
	if err := q.Root.Validate(); err != nil {
		return err
	}
	if _, err := q.At.Micros(); err != nil {
		return err
	}
	if err := ValidateWalk(q.Up, q.Down, q.Relationships); err != nil {
		return err
	}
	if err := ValidateAttributeNames(q.Attributes); err != nil {
		return err
	}
	if q.MaxNodes < 0 {
		return fmt.Errorf("%w: the node limit cannot be negative", ErrInvalid)
	}
	return ValidateAllow(q.Allow)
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
	// Attributes is the JSON object of the requested facts of the state returned. A missing fact is absent, never
	// supplied as null. A requested projection of an unresolved node or a type recorded without details is {}.
	// Omitted when not requested.
	Attributes json.RawMessage `json:"attributes,omitempty"`
	// Beyond lists the [BeyondLink]s of this node when the neighbourhood asked for them, in byte order of kind, rule, strength, environment
	// and type. Keep at most [MaxBeyondLinks] across the result in node order and report [CauseEdges] when more were left out.
	Beyond []BeyondLink `json:"beyond,omitempty"`
}

// Link is an edge as the history returns it, in the orientation it was stored: from the resource that holds it to its
// target. Sense says which way its relationship reads. A link that keys made is held by the resource that refers, or by the lesser
// reference for a holders or pair rule, and Via says what joined the two.
type Link struct {
	Source Ref `json:"source"`
	Target Ref `json:"target"`
	// Relationship is the name the edge was stored under, unchanged from [Edge.Relationship].
	Relationship string `json:"relationship"`
	// Sense is [Edge.Sense] as it was stored: [SenseInverse] when Relationship reads from Target to Source, against the direction of the link, and
	// [SenseSymmetric] when it reads both ways. Up and Down follow the link in the sense it reads in (a symmetric one from either end), and a view that
	// presents it in that sense swaps the two ends of a link that is inverse, and keeps the stored ends of one that is symmetric, which has no end to read
	// from. It is the sense the edge was stored with: every read that returns the edge returns it.
	Sense Sense `json:"sense"`
	// Label is the label of the edge as it was sent, and empty for a link that keys made.
	Label string `json:"label"`
	// Attributes are the facts of the edge as it was sent with [Edge.Attributes], returned as they were sent, in the one edge that was current over the interval of this link: an edge whose attributes
	// changed is two links. A neighbourhood, a linked read and a path return them. They are empty for a link that keys made and for an edge that was sent none, and in every link that changes, diffs and feeds
	// tell, which are slim: the two links of a change of attributes look alike there, and the neighbourhood of the instant says which held which.
	// Parallel edges of the same relationship, label and sense are ordered by From, then by the exact bytes of Attributes, then by To (empty first).
	// [LinkedRoot] and a path return the first of them. This remains deterministic when [Maintenance.Redact] removes the distinguishing facts.
	Attributes json.RawMessage `json:"attributes,omitempty"`
	// From is the inclusive start and To the exclusive end, empty while current. For a link that keys made these bound one piece of
	// the overlap, split on changes of agreement keys or pair evidence as [KeyLinkRule] describes.
	From Instant `json:"from"`
	To   Instant `json:"to"`
	// Via is set on a link that keys made, and says what joined the two resources. It is nil on an edge that a resource declared.
	Via *LinkVia `json:"via"`
	// Conflict is true on a link that a rule of holders made between two resources that disagree on another exclusive key: see [KeyLinkRule]. It is false, and absent from
	// the encoding, on every other link.
	Conflict bool `json:"conflict,omitempty"`
}

// NeighbourhoodResult is the resources around a root and the links between them.
type NeighbourhoodResult struct {
	// Nodes holds the root first, then the others in the order of their distance. Every link has both of its ends
	// among the nodes.
	Nodes      []Node     `json:"nodes"`
	Links      []Link     `json:"links"`
	Coverage   Coverage   `json:"coverage"`
	Truncation Truncation `json:"truncation"`
	// LinkCuts reports distinct holders left out of any key join by [MaxLinksPerReference], in order of rule name. It is omitted when
	// none was left out; otherwise the truncation names [CauseFanOut].
	LinkCuts []LinkCut `json:"linkCuts,omitempty"`
	// Settled is the instant up to which this answer is complete for the populations of Allow: see "What an answer is complete up
	// to" in the package documentation. Empty when the implementation cannot say.
	Settled Instant `json:"settled,omitempty"`
}

// FindQuery asks which resources match every filter it names: they hold a key, carry labels, have a name, or have a name that begins with a
// prefix.
//
// The scope of the read is the resources of one type of one environment, or, when the query names a key, labels or a name, every resource that
// Allow admits. Environment and Type narrow the second to one environment and one type, and they may be left empty only then: a read of a prefix
// alone, or of no filter, has no scope that no implementation can answer for exactly (no whole environment is one), and is [ErrInvalid]. Scope narrows
// the read to one scope key, and when it is empty the read covers every scope of the type that Allow admits, as an empty scope does in a [Population].
// A name matches Prefix when it begins with it, byte for byte: there is no wildcard and no folding of case, every character stands for itself, and an
// empty Prefix matches every name, which lists the type. A type, an environment or a scope that the query names and that Allow leaves out is
// [ErrNotFound], as a root it leaves out is: the host never asks that. A read that leaves them out finds what Allow admits, and never says that
// something it left out exists.
//
// The read is as of At, or now when At is empty, and a match is a resource that exists then: one that was removed before At,
// or began after it, is not found, unless IncludeRemoved asks for the resources that were removed as well. A match says how it
// stands now (see [Match.State]), so that a read as of an instant before a resource was removed finds it, and says that it is
// gone. The key and the labels of a resource are those of the state that was returned of it, as it was at the instant, or as its last state had them.
//
// Matches come in ascending order of environment, type, scope key and then name, byte for byte, a page at a time. A cursor holds no state of the
// history: it names where the order was left, so that following Next until it is empty returns every match once. A read of the
// state now is not a snapshot: a resource that is added or removed between two pages is found or missed according to where it
// sorts, and none is returned twice. A read that crosses environments and types may be cut by the bound on its work, as one that asks for the
// removed may (see [FindQuery.IncludeRemoved]), and says so with [CauseScan].
type FindQuery struct {
	// Environment narrows the read to one environment. It may be empty when the query names a key, labels or a name.
	Environment Environment `json:"environment"`
	// Type is the resource type token of the plugin's catalog. It is required, with Environment, unless the query names a key, labels or a name.
	Type string `json:"type"`
	// Scope is a scope key. The empty scope means every scope of the type that Allow admits.
	Scope string `json:"scope"`
	// Prefix is what a name begins with, at most MaxNameBytes bytes of valid text: see [ValidText].
	Prefix string `json:"prefix"`
	// Name matches the resources that have this name and no other: the identifier of the resource inside its type and scope, which the host
	// takes from its address. At most MaxNameBytes bytes of valid text. Empty names none.
	Name string `json:"name"`
	// Labels matches the resources that carry every one of these labels with the value given, among the labels whose values the history holds: a
	// label that the host withholds is not found by its value. At most MaxFindLabels labels, each a key and a value the history can hold (see
	// [Upsert.Labels]). Empty names none.
	Labels map[string]string `json:"labels"`
	// Key matches the resources that carry this key: those that hold it, when its Relationship is empty, and those that refer to it under that
	// relationship when it is not. A key with no kind names none, and is the zero value; otherwise it must be valid (see [Key.Validate]).
	Key Key `json:"key"`
	// At is the instant to read, and now when empty.
	At Instant `json:"at"`
	// Attributes names the recorded facts to return on each match (see [ValidateAttributeNames]). Empty asks for none.
	Attributes []string `json:"attributes,omitempty"`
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

// Validate checks the scope, filters, instant, projection, page bounds and allow list. The cursor is opaque text.
func (q FindQuery) Validate() error {
	if _, err := q.At.Micros(); err != nil {
		return err
	}
	if !ValidText(string(q.Environment)) || !ValidText(q.Type) || !ValidText(q.Scope) || !ValidText(q.Prefix) || !ValidText(q.Name) {
		return fmt.Errorf("%w: a find reads names of at most %d bytes of valid text", ErrInvalid, MaxNameBytes)
	}
	if q.Limit < 0 || q.Limit > MaxFindResults || len(q.Cursor) > MaxCursorBytes || !utf8.ValidString(q.Cursor) {
		return fmt.Errorf("%w: a find needs a valid cursor and a page of at most %d matches", ErrInvalid, MaxFindResults)
	}
	if err := q.validateFilters(); err != nil {
		return err
	}
	if err := ValidateAttributeNames(q.Attributes); err != nil {
		return err
	}
	return ValidateAllow(q.Allow)
}

func (q FindQuery) validateFilters() error {
	if len(q.Labels) > MaxFindLabels {
		return fmt.Errorf("%w: a find names at most %d labels", ErrInvalid, MaxFindLabels)
	}
	for key, value := range q.Labels {
		if key == "" || !ValidText(key) || !ValidLabelValue(value) {
			return fmt.Errorf("%w: a find needs valid label keys and values", ErrInvalid)
		}
	}
	if q.Key.Kind != "" || q.Key.Value != "" || q.Key.Relationship != "" {
		if err := q.Key.Validate(); err != nil {
			return err
		}
	} else if q.Name == "" && len(q.Labels) == 0 && (q.Environment == "" || q.Type == "") {
		return fmt.Errorf("%w: a find without a key, labels or a name needs a type and an environment", ErrInvalid)
	}
	if q.Scope != "" && q.Type == "" {
		return fmt.Errorf("%w: a scope is the scope of a type", ErrInvalid)
	}
	return nil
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
	// Attributes holds only the requested facts of the matching state, the last state for a removed match. See [Node.Attributes].
	Attributes json.RawMessage `json:"attributes,omitempty"`
	// Incarnation is the plugin's identifier of the object in the state returned, the last state for a removed match, and empty when
	// none was given ([Upsert.Incarnation]). It is valid text ([ValidText]). The host puts no incarnation in a reference that holds a
	// character that is not drawn (a control, format or line separator character): it names such a match as one with none.
	Incarnation string `json:"incarnation"`
}

// FindResult is a page of the resources a find matched, in ascending order of environment, type, scope key and then name, byte for byte, as [FindQuery] says. Its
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

// Count is exact through its result bound unless the work bound ends the scan first. A further match past the
// result bound, or work left undone at MaxCountScan, sets AtLeast and [CauseScan]. N is then a lower bound,
// possibly zero. Exactly reaching a bound with nothing more to examine does not cut the answer.
type Count struct {
	N       int  `json:"n"`
	AtLeast bool `json:"atLeast"`
}

// CountQuery counts resources live at At (now when empty) in each distinct population of Allow. An empty scope counts
// every scope of that type in that environment. An overlapping narrower entry asks for a separate count.
type CountQuery struct {
	Allow []Population `json:"allow"`
	At    Instant      `json:"at"`
}

// Validate checks the instant and the allow list.
func (q CountQuery) Validate() error {
	if _, err := q.At.Micros(); err != nil {
		return err
	}
	return ValidateAllow(q.Allow)
}

// PopulationCount is the number of live resources of one population, bounded by MaxCount.
type PopulationCount struct {
	Population Population `json:"population"`
	Count      Count      `json:"count"`
}

// CountResult lists each distinct population once, in request order, omitting exact zero counts. A population
// interrupted by MaxCountScan keeps its lower bound, even zero. Every population the scan could not start has
// N zero and AtLeast true. Count has no resource root. Coverage judges every requested population, even one
// with no row: Unobserved includes those never recorded, subject to MaxUnobserved. Only the host knows why.
type CountResult struct {
	Populations []PopulationCount `json:"populations"`
	Coverage    Coverage          `json:"coverage"`
	Truncation  Truncation        `json:"truncation"`
	Settled     Instant           `json:"settled,omitempty"`
}

// TallyQuery counts distinct resources reached by the declared edges of a walk, not the root. It follows Up and Down
// separately as [NeighbourhoodQuery] does, without the neighbourhood's node, link or fan-out limits. Kinds, when set,
// limits each step to these far types (at most MaxKindFilters). An unresolved name counts as one neighbour
// without the requested fact. Nothing outside Allow counts. The root itself must have state at At (default now):
// a hidden root, one removed before or created after At, or one only named by an edge is [ErrNotFound].
type TallyQuery struct {
	Root          Ref      `json:"root"`
	At            Instant  `json:"at"`
	Up            int      `json:"up"`
	Down          int      `json:"down"`
	Relationships []string `json:"relationships"`
	Kinds         []string `json:"kinds"`
	// Attribute also groups the reached resources by this recorded fact. Empty asks for no such breakdown.
	Attribute string       `json:"attribute"`
	Allow     []Population `json:"allow"`
}

// Validate checks the root, walk, filters, instant and allow list.
func (q TallyQuery) Validate() error {
	if err := q.Root.Validate(); err != nil {
		return err
	}
	if err := ValidateWalk(q.Up, q.Down, q.Relationships); err != nil {
		return err
	}
	if err := validateKinds(q.Kinds); err != nil {
		return err
	}
	if q.Attribute != "" {
		if err := ValidateAttributeNames([]string{q.Attribute}); err != nil {
			return err
		}
	}
	return (CountQuery{Allow: q.Allow, At: q.At}).Validate()
}

func validateKinds(kinds []string) error {
	if len(kinds) > MaxKindFilters || slices.ContainsFunc(kinds, func(kind string) bool { return kind == "" || !ValidText(kind) }) {
		return fmt.Errorf("%w: at most %d far types, each nonempty valid text", ErrInvalid, MaxKindFilters)
	}
	return nil
}

// TallyDirection is the direction a walk took to reach a counted resource, not the direction the edge is stored in.
type TallyDirection string

const (
	TallyDown TallyDirection = "down"
	TallyUp   TallyDirection = "up"
)

// RelationshipCount groups resources by the last step of the shortest walk to each. Down wins ties with Up.
// Finish each breadth-first level before expanding the next. Within a direction the first step to reach a
// resource wins. Visit each resource's admitted neighbours in ascending byte order of environment, type,
// scope and name, never storage order, breaking ties by relationship, label, start, sense and holder.
// Read the sense of each edge: a symmetric one reads both ways at either end. A cycle, another label or
// a second path never adds another resource, even across pages of work.
type RelationshipCount struct {
	Relationship string         `json:"relationship"`
	Sense        Sense          `json:"sense"`
	Direction    TallyDirection `json:"direction"`
	Kind         string         `json:"kind"`
	Count        Count          `json:"count"`
}

// AttributeCount groups resources by the recorded JSON bytes of the fact, without rewriting or decoding the
// value: 1 and 1.0 are different groups, as are [1, 2] and [1,2]. A recorded null has Value "null"; an
// absent Value means no such fact.
type AttributeCount struct {
	Value json.RawMessage `json:"value,omitempty"`
	Count Count           `json:"count"`
}

// TallyResult partitions Total by relationship and, when asked, by attribute. Groups are in order of first encounter.
// Total is bounded by MaxCount for one hop without attributes, MaxTally otherwise. When the result or scan
// bound cuts Total, only the first N contribute: all their groups are lower bounds and other groups may exist.
// A deep walk cut at MaxTally reports AtLeast and CauseScan. Each breakdown partitions the counted prefix,
// and no cut can introduce a group that would be empty in the complete walk.
// Coverage judges only the populations of the root and the counted neighbours.
type TallyResult struct {
	Total          Count               `json:"total"`
	ByRelationship []RelationshipCount `json:"byRelationship"`
	ByAttribute    []AttributeCount    `json:"byAttribute"`
	Coverage       Coverage            `json:"coverage"`
	Truncation     Truncation          `json:"truncation"`
	Settled        Instant             `json:"settled,omitempty"`
}

// LinkedQuery asks for the first hop in both directions from each of Roots at one instant (now when At is empty).
// It follows declared relationships, and with Links the links that keys make too. Kinds is required. Apply reach and both filters
// before counting or listing.
//
// With Links, the first hop of a root holds the links that keys make between it and recorded resources, joined as
// [NeighbourhoodQuery.Links] says: in the sense of their rule, limited by Relationships and Kinds as an edge is, with reach applied
// before the cap on a reference. The link of [LinkedRoot.Links] says what joined the two ([Link.Via]). A link is one more step of
// the walk, in the order the walk has: far resource, relationship, label, start, sense, holder. A declared edge comes before a link
// that ties with it, and of two links that tie the one whose rule has the lesser name, then the one whose value is the lesser, byte
// for byte, comes first. A far resource is counted and listed once, however many edges and links reach it.
//
// A link that holds at the instant costs one step of [MaxCountScan] in each direction it reads in, and a read with no step left for
// it sets [Count.AtLeast] and [CauseScan]. The step is charged, as that of a declared edge is, before the relationship of the link
// and the type of its far end are looked at: a link that Relationships or Kinds leaves out costs its step too. A link that does not
// hold at the instant costs none, nor does one that the read does not follow for its strength.
//
// The cap on a reference, [MaxLinksPerReference], is applied after reach and strength and before Kinds: the holders that are joined
// are the first that Allow admits, of whatever type, so that the holders of a type that was not asked for can take every place, and
// a root can count no neighbour of an asked type with AtLeast unset. A reference of a relationship that the read follows, joined to
// more holders than the cap, names [CauseFanOut] in the truncation, which says so, and does not set AtLeast.
//
// A read with Links depends on the start of the history of every environment of Allow, and says so as a neighbourhood that crosses
// links does.
type LinkedQuery struct {
	Roots         []Ref    `json:"roots"`
	At            Instant  `json:"at"`
	Kinds         []string `json:"kinds"`
	Relationships []string `json:"relationships"`
	// Attributes selects the facts of the far ends as in [NeighbourhoodQuery.Attributes].
	Attributes []string `json:"attributes,omitempty"`
	// PerRoot limits the list, never the count. Zero takes DefaultLinkedPerRoot.
	PerRoot int `json:"perRoot"`
	// Links says whether the first hop crosses the links that keys make: see above. Only the host sets it.
	Links bool `json:"links"`
	// Weak opts into weak as well as strong links when Links is set, as [NeighbourhoodQuery.Weak] does. Only the host sets it.
	Weak  bool         `json:"weak"`
	Allow []Population `json:"allow"`
}

// Validate checks the roots, filters, projection, per-root limit, instant and allow list. A root outside Allow is
// valid: it is answered as one never recorded.
func (q LinkedQuery) Validate() error {
	if len(q.Roots) == 0 || len(q.Roots) > MaxLinkedRoots {
		return fmt.Errorf("%w: a linked read names from one to %d roots", ErrInvalid, MaxLinkedRoots)
	}
	for _, root := range q.Roots {
		if err := root.Validate(); err != nil {
			return err
		}
	}
	if len(q.Kinds) == 0 || q.PerRoot < 0 || q.PerRoot > MaxLinkedPerRoot {
		return fmt.Errorf("%w: a linked read needs far types and lists at most %d neighbours per root", ErrInvalid, MaxLinkedPerRoot)
	}
	if err := validateKinds(q.Kinds); err != nil {
		return err
	}
	if err := ValidateWalk(0, 0, q.Relationships); err != nil {
		return err
	}
	if err := ValidateAttributeNames(q.Attributes); err != nil {
		return err
	}
	return (CountQuery{Allow: q.Allow, At: q.At}).Validate()
}

// LinkedRoot lists distinct neighbours of one root, down then up, as [RelationshipCount] chooses them. Links[i]
// is the first edge in that order that reached Nodes[i], never a second link to the same neighbour. A name with no
// state counts and is listed as Unresolved. Count includes neighbours past PerRoot, up to MaxCount.
// A root outside Allow or without state at At (never recorded, removed before it, created after it or only
// named by an edge) has Found false, no entries and a zero count, even if the scan ran out of steps.
type LinkedRoot struct {
	Found bool   `json:"found"`
	Nodes []Node `json:"nodes"`
	Links []Link `json:"links"`
	Count Count  `json:"count"`
}

// LinkedResult has one answer for each root, in request order, without echoing the roots. [CauseNodes] says
// that PerRoot withheld a neighbour of at least one root. [CauseScan] says that a result or work bound cut
// a count; found roots after MaxCountScan have N zero and AtLeast true. Coverage judges only the populations
// of found roots and counted neighbours, including those past PerRoot.
type LinkedResult struct {
	Roots      []LinkedRoot `json:"roots"`
	Coverage   Coverage     `json:"coverage"`
	Truncation Truncation   `json:"truncation"`
	Settled    Instant      `json:"settled,omitempty"`
}

// ChangesQuery asks what changed among one resource and its neighbours in a window.
//
// The scope of the read is one resource, Root, and the resources around it, followed as [NeighbourhoodQuery] follows
// them: Up and Down give how far, Relationships which edges, and Allow what may be read. Zero and zero is the resource
// alone. No whole type and no whole environment is a scope: no implementation can answer for one exactly.
//
// In time, the scope is the union of two neighbourhoods of Root: the one as it was at the start of the window (at
// From, or at the start of the history when From is empty), and the one as it was at its end (at To, or, when To is
// empty, at the end that the first page fixed: see [PopulationChangesQuery]). Each holds at most MaxNeighbourhoodNodes resources. The result holds the changes inside the window of every
// resource of the union, and of every link selected by Relationships between two of them, whether or not the resource was a neighbour of Root
// while the change happened, and the keys that began or ended in the window of every resource of the union. A resource that was linked to Root
// only inside the window, and is no longer linked at its
// end, is in neither neighbourhood, so its changes may be missing: a result is not every change that touched a
// neighbour of Root in the window, and a view that shows it says so.
//
// With Links, the neighbourhoods cross the links that keys make, as [NeighbourhoodQuery.Links] says, and the result holds the links of that
// kind that opened and closed in the window between two resources of the union. Each piece of a [KeyLinkRule] is added when it begins
// and removed when it ends. A change of which holders the cap admits does not itself open or close a link. Thus
// a change of a resource that is linked to Root appears among the changes of Root's scope. Without it the result holds no such link; the key changes
// are there all the same.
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
	// Links says whether the scope crosses the links that keys make, and whether the result holds the changes of those links: see above.
	Links bool `json:"links"`
	// Weak opts into weak links for both the scope and its changes, as [NeighbourhoodQuery.Weak] does.
	Weak bool `json:"weak"`
	// From is the start of the window, exclusive, and To its end, inclusive. An empty To is fixed by the first page at its Settled, and the cursor carries
	// it to the pages that follow: see [PopulationChangesQuery].
	From Instant `json:"from"`
	To   Instant `json:"to"`
	// Limit is the page size, nodes, links and keys together: DefaultChangeEntries when zero, at most MaxChangeEntries.
	Limit int `json:"limit"`
	// Cursor continues a result: the Next of the page before it. It carries the end of the window that the first page fixed.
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
	// Depth is how far the resource is from the root of the read that returned the change, as [Node.Depth] says it of a node: the number of relationships between
	// them, followed in the sense of their relationships, negative for a resource that Up reaches and positive for one that Down reaches, and zero for the root.
	// A read of [ChangesQuery] and of [DiffQuery] scopes the resources of the union of two neighbourhoods, and a resource that both hold is at the nearer of its two
	// distances, down when they are as near. It is zero in the changes of a feed ([PopulationChangesQuery], [KeyChangesQuery]), which has no root.
	Depth int `json:"depth"`
}

// LinkChange is a change of one link. The link it holds is slim: it carries no [Link.Attributes], whatever the edge was sent with.
type LinkChange struct {
	Kind ChangeKind `json:"kind"`
	At   Instant    `json:"at"`
	// AtGap is as [NodeChange.AtGap] is, for the population of the resource that holds the link: its Source.
	AtGap Instant `json:"atGap"`
	Link  Link    `json:"link"`
	// Depth is the distance of the nearer of the two ends of the link, as [NodeChange.Depth] says it of a resource, with the sign of that end (down when the
	// two ends are as near): the distance at which the read first meets the link. It is zero in a feed.
	Depth int `json:"depth"`
}

// ChangesResult is a page of changes in order of time. The three lists are one sequence cut in three: a page holds the entries between two
// places of the order of the window, whatever their kind, so that following Next to the end holds every change of the window once.
type ChangesResult struct {
	Nodes []NodeChange `json:"nodes"`
	Links []LinkChange `json:"links"`
	// Keys are the keys that began or ended: of the resources of the scope for a read of [ChangesQuery], of the resources of the populations for
	// a read of [PopulationChangesQuery].
	Keys []KeyChange `json:"keys"`
	// Next is the cursor of the next page, empty when this is the last.
	Next       string     `json:"next"`
	Coverage   Coverage   `json:"coverage"`
	Truncation Truncation `json:"truncation"`
	// LinkCuts counts distinct holders left out at either end of the window, by rule, as [LinkCut] describes. It is omitted for a feed
	// and when no holder was left out.
	LinkCuts []LinkCut `json:"linkCuts,omitempty"`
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
	// the host. Empty means none. The language has no environment, so no parameter is the handle of one: a value that
	// is a handle is a text like any other.
	Params json.RawMessage `json:"params"`
	// At is the instant the statement reads as of, and now when empty. It is a parameter of the request, so that the text
	// stays as the person wrote it: the host never edits a statement. A statement whose text says AS OF reads as of that
	// instant, which overrides At, and a statement that reads a window (a procedure that takes its instants as arguments)
	// has no instant to apply. The envelope's meta says which instant the answer is as of. An instant before the history
	// starts has no history to read: the statement is [ErrNotFound].
	At Instant `json:"at"`
	// Links says whether the relationships that the pattern of the statement follows may be the links that keys make, as [NeighbourhoodQuery.Links] says of a
	// walk: such a link is a relationship of the graph of the envelope, oriented as [Link] says, with its sense and with
	// "via", which says what joined the two (see "What a statement answers" in the package documentation). False follows the relationships that resources
	// declared alone, and a statement that does not say so never finds a link that keys made.
	Links bool `json:"links"`
	// Weak opts into weak links for the pattern and its answer, as [NeighbourhoodQuery.Weak] does.
	Weak bool `json:"weak"`
	// Explain asks for the plan of the statement instead of its rows. The implementation compiles the text, reads nothing of the history, and answers
	// with the plan and its cost ([StatementResult.Cost]): it is how a caller learns what a statement may cost before it pays, and refuses one that costs
	// more than it will.
	Explain bool `json:"explain"`
	// NoProcedures refuses a statement that calls a procedure (CALL) before it is planned or anything of the history is read, whether it
	// is to run or to be explained: [ErrInvalid], with a [Diagnostic] of code UNSUPPORTED_CLAUSE whose place is the word CALL. The
	// refusal comes before the history looks for what Allow names, so that it is the same when Allow holds no environment that can be
	// read, as while one is being cleared. A plan that was made of the same text for a query that does not set it is not reused. Only
	// the host sets it, from the kind of the caller of this call.
	NoProcedures bool `json:"noProcedures"`
	// MaxRows bounds the rows: 1000 when zero, at most MaxStatementRows.
	MaxRows int `json:"maxRows"`
	// Allow is what the caller may read, and what selects the environments the statement reads: the host narrows it to the
	// connection a call names, and a statement names no environment of its own. The statement reads nothing outside it: no
	// resource, relationship or population, whatever its text asks. The host checks the resources and populations of the envelope against the list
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
	// Cost is what the plan of the statement may cost, known from its text and the bounds of the request before anything is read: the same
	// for an answer that explains the statement and for one that runs it, and the same however much the history holds. A run never exceeds it.
	Cost StatementCost `json:"cost"`
	// Settled is the instant up to which this answer is complete for the populations of Allow: see "What an answer is complete up
	// to" in the package documentation. Empty when the implementation cannot say.
	Settled Instant `json:"settled,omitempty"`
}

// StatementCost is what the compiled plan of a statement may cost at the most, as the plan itself bounds it: the work a run does is within it,
// whatever the history holds. It says nothing of how long the work takes, which the history decides, and it is never the cost of what a run did.
type StatementCost struct {
	// Rounds is the most rounds of reads the plan makes, one after another: each reads what the round before it found.
	Rounds int `json:"rounds"`
	// Operations is the most reads of the history that the plan asks for, over all its rounds.
	Operations int `json:"operations"`
	// Anchors is the most resources the search for the start of the pattern may return, from which the rest of the pattern is read. A statement
	// that names the resource it starts from, by its type, its scope and its name, has one: a node that names a resource is one resource, or the
	// statement is refused as ambiguous when the allow list holds it in more than one environment ("What a statement answers" in the package
	// documentation).
	Anchors int `json:"anchors"`
	// Rows is the most rows an answer holds: the bound of the request, lowered to the limit of the statement when it says one.
	Rows int `json:"rows"`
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
