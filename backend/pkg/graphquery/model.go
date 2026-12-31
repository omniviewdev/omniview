package graphquery

import (
	"encoding/json"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// Instant is a point in time as it crosses the Wails binding: the number of microseconds since 1970-01-01T00:00:00Z, written in base ten, in a string, so
// that no 64-bit integer passes through a JavaScript number. The empty Instant means "not set": in a request it takes the default the field names (now,
// or no bound), and in an answer it means the instant is not known or has not happened.
type Instant string

// Reason says why the history cannot be served. It is a closed set of words that a window chooses its sentence from.
type Reason string

// The reasons. They are declared together, in one block of one file, because the binding generator orders the members of an enum by where they are declared.
const (
	// ReasonOff means recording is off for what the call is about: the person has not turned it on.
	ReasonOff Reason = "off"
	// ReasonFile means the history file cannot be used.
	ReasonFile Reason = "file"
	// ReasonNotInBuild means this build of the host does not include a graph history.
	ReasonNotInBuild Reason = "notInBuild"
)

// Usage says how large the history is, in bytes.
type Usage struct {
	FileBytes    int64   `json:"fileBytes"`
	LogBytes     int64   `json:"logBytes"`
	UsedBytes    int64   `json:"usedBytes"`
	FreeBytes    int64   `json:"freeBytes"`
	HistoryStart Instant `json:"historyStart"`
}

// Size says how much the history holds of the environments that a connection reads, and how much it may hold of them: what the history measures of each, added up for
// the connection. The person's size limit is the cap of every environment, so a connection that reads one environment may hold that limit, and one that reads two
// may hold twice it. It is the connection's own: a connection that reads the same environment as another reads the same size, and no environment the connection does not read
// is counted.
type Size struct {
	// UsedBytes is what the history holds of the environments the connection reads, by the history's own measure: their versions and the details of them, their
	// relationships, their keys and the identities of their resources. It is a measure of the recorded graph and not of a file, and it falls when history expires.
	UsedBytes int64 `json:"usedBytes"`
	// CapBytes is the most those environments may hold together, and zero when one of them has no cap.
	CapBytes int64 `json:"capBytes"`
	// OverCap is true when one of the environments holds more than its cap and has nothing left to expire to come under it: what is left is the live state of the
	// connection, which a cap never deletes. It is false while an expiry for a cap is still under way.
	OverCap bool `json:"overCap"`
}

// Setting is one setting the history runs with, for a person to read.
type Setting struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// Target names what a call is about, in the host's terms: a plugin, one of its connections and, for a call about one resource, the resource. Every field is
// a claim of the caller, admitted by the host before it is used.
type Target struct {
	PluginID string                 `json:"pluginID"`
	Route    resourcev2.AccessRoute `json:"route"`
	// Reference names one resource. A call about a connection, or about every connection the caller can reach, leaves it out.
	Reference *resourcev2.ResourceReference `json:"reference,omitempty"`
	// page is host-issued proof of the exact object, hub and holder. It never crosses the wire.
	page *pageProof
}

// InfoRequest asks whether the history can be served. A request that names no plugin and no connection asks about the history as a whole, and one that names
// a connection also asks whether recording is on for it.
type InfoRequest struct {
	PluginID string                 `json:"pluginID"`
	Route    resourcev2.AccessRoute `json:"route"`
}

// Info is what a window learns before it asks for any history. Its Recording, which says what the host records of a connection, is the host's to say and is
// not the hub's.
type Info struct {
	// Available is true when the history can be read for what the request names. When it is false, Reason says why and no other field is set.
	Available bool   `json:"available"`
	Reason    Reason `json:"reason,omitempty"`
	// Version names the implementation and the layout of what it keeps.
	Version string `json:"version,omitempty"`
	// Usage says how large the history is, as a whole.
	Usage Usage `json:"usage"`
	// Size says how much the history holds of the connection the request names, and how much it may hold. It is zero when the request names none, and for a
	// connection that reaches nothing.
	Size Size `json:"size"`
	// HistoryStart is the earliest instant the history answers for the connection the request names, and empty when the request names none or nothing has
	// been recorded for it.
	HistoryStart Instant `json:"historyStart"`
	// Settings lists what the implementation runs with, for a person to read.
	Settings []Setting `json:"settings"`
	// Promptness is how soon the history commits what the host reports, as the history says it runs with it: "live" or "economy", and empty when it does not say.
	Promptness string `json:"promptness"`
	// NeighbourhoodDepth is how many steps around a resource a graph view shows to begin with: the person's setting.
	NeighbourhoodDepth int `json:"neighbourhoodDepth"`
	// Skipped lists every connection the request asked for that was not read, the one it names included, each with why. It is empty when every one was read, and for a request that
	// names none, which reads no connection. It is never null.
	Skipped []Skipped `json:"skipped"`
}

// Resource is a recorded resource named the way the host names every resource: the plugin, and the subject (the route of one of the caller's connections, the
// reference with the incarnation the history recorded of it, and the part when the answer is about one) with the current authority of its connection, so that
// a view can open it live when it still exists. Its subject is embedded, so that the JSON stays flat.
type Resource struct {
	PluginID string `json:"pluginID"`
	resourcev2.Subject
	// AddressKey is the key of the address of the resource, the value a live record of the same resource carries. A window draws the visual the host assigns to
	// this very resource from it and compares resources by it; it never builds one.
	AddressKey string `json:"addressKey"`
	// Handle is the resource sealed for the caller that was told it, which the caller gives back to name the resource again (see [Handle]). A plugin and the UI of a plugin are told one for every resource
	// of an answer and, for a resource of another plugin than their own, nothing else of it: no route, no reference and no address key. A window, an agent and an automation are told none. It is empty, and
	// absent from the encoding, for them.
	Handle Handle `json:"handle,omitempty"`
}

// Population is the resources of one type in one scope of one connection of the caller.
type Population struct {
	// Connection is the connection of the caller that observes the population.
	Connection string `json:"connection"`
	Type       string `json:"type"`
	// Scope is the canonical text of the identity dimensions of the population, empty for every scope of the type.
	Scope string `json:"scope"`
}

// Cause is a bound that cut an answer.
type Cause string

// The bounds that cut an answer. They are declared together, in one block of one file.
const (
	// CauseDepth means a resource at the deepest level has an edge to a resource the answer lacks.
	CauseDepth Cause = "depth"
	// CauseNodes means the cap on nodes withheld a node.
	CauseNodes Cause = "nodes"
	// CauseEdges means the cap on edges withheld an edge.
	CauseEdges Cause = "edges"
	// CauseFanOut means a resource had more edges in a direction than the history follows.
	CauseFanOut Cause = "fanOut"
	// CauseRows means the cap on rows or entries of the page was reached.
	CauseRows Cause = "rows"
	// CauseScan means the bound on the work of the read ended it before the answer was complete.
	CauseScan Cause = "scan"
)

// Truncation says whether a bound cut an answer, and which. An answer that is not truncated is the complete one.
type Truncation struct {
	Truncated bool    `json:"truncated"`
	Causes    []Cause `json:"causes"`
}

// SkipReason says why a read did not read a connection it was asked to: the word a window chooses its sentence from. They are the reasons of the caller's reach.
type SkipReason string

// The reasons a connection is skipped. They are declared together, in one block of one file.
const (
	// SkipNotConnected means the host does not have the connection open.
	SkipNotConnected SkipReason = "notConnected"
	// SkipNotObserved means the connection is open and what was asked of it is not being read just now: ask again.
	SkipNotObserved SkipReason = "notObserved"
	// SkipNeverRecorded means nothing was recorded of what was asked of the connection.
	SkipNeverRecorded SkipReason = "neverRecorded"
	// SkipNotPermitted means the caller may not read the connection.
	SkipNotPermitted SkipReason = "notPermitted"
	// SkipCapped means the read reached the most connections or populations it covers before it came to the connection: it was not read, and nor was any after it.
	SkipCapped SkipReason = "capped"
)

// Skipped is a connection a read did not read, and why. A read that reaches several connections says which it left out, so that an answer is never taken for the whole of
// what the caller may read.
type Skipped struct {
	Plugin     string     `json:"plugin"`
	Connection string     `json:"connection"`
	Reason     SkipReason `json:"reason"`
}

// Coverage tells how far to trust an answer: an answer that lacks what a person expects can be empty because nothing was there, or because nobody was looking.
type Coverage struct {
	// Partial is true when the answer depends on populations that were not observed at the instant of the read, or throughout its window.
	Partial bool `json:"partial"`
	// Unobserved lists those populations, at most MaxUnobserved of them, and only populations the caller may read.
	Unobserved []Population `json:"unobserved"`
	// UnobservedTotal is the number of populations not observed, before the cap on Unobserved.
	UnobservedTotal int `json:"unobservedTotal"`
	// HistoryStart is the earliest instant from which the history answers for what the read depends on.
	HistoryStart Instant `json:"historyStart"`
	// BeforeHistoryStart is true when the instant or the window of the read reaches before HistoryStart, so that the answer covers only the part from it on.
	BeforeHistoryStart bool `json:"beforeHistoryStart"`
	// Skipped lists the connections the read reached for and did not read, each with why: it is empty when every connection was read. It is never null.
	Skipped []Skipped `json:"skipped"`
	// Unread lists the types that can hold the relationships a neighbourhood asked for into its resource and that the connection is not reading, each with why: what such a
	// type holds of the resource is missing from the answer, and nothing else in it says so. It is left out when there is none.
	Unread []Unread `json:"unread,omitempty"`
	// Indexing lists the types of the connections the caller may read whose keys the live index does not know as of now, each with when it was listed: a link that such a type would
	// make is missing from a read that follows links, and nothing else in it says so. It is left out when there is none, and for a read that follows no links.
	Indexing []Indexing `json:"indexing,omitempty"`
	// IndexingTotal is how many there were, before the cap on Indexing, and is left out when they all are listed.
	IndexingTotal int `json:"indexingTotal,omitempty"`
	// KeysLeft lists omissions attributable to resources the caller may read. Unverified connection totals are withheld.
	KeysLeft []KeysLeft `json:"keysLeft,omitempty"`
	// Dangling counts, by rule, the references of the resources of a neighbourhood that match no holder the caller may read. It is left out when there is none.
	Dangling []Dangling `json:"dangling,omitempty"`
	// Listed lists, for each connection that holds a resource of the answer with an unanswered reference (see Node.Unanswered), the types of which the live index holds every resource that bears
	// a key: the ground, with the reference, for saying that the connection has nothing of such a type that answers it. A type that is not listed here is one of which the host does not know that.
	Listed []Listed `json:"listed,omitempty"`
	// Left lists the types the caller may read that the history does not record, whose links a read of another instant than now left out. It is left out when there is none.
	Left []LeftOut `json:"left,omitempty"`
	// HistoryOff says that the person records no resource history, or that this build has none, so that the links that keys make are not followed: an answer to a contributor lacks them, and asking again does not bring them.
	HistoryOff bool `json:"historyOff,omitempty"`
}

// UnreadReason says why a type that can hold a relationship is not read: the word a window chooses its sentence from. They are the reasons of the connection's plan.
type UnreadReason string

// The reasons a type is not read. They are declared together, in one block of one file.
const (
	// UnreadPending means the type is not read yet, or not just now: ask again.
	UnreadPending UnreadReason = "pending"
	// UnreadRefused means the plugin refused to list the type for the connection: asking again does not help.
	UnreadRefused UnreadReason = "refused"
)

// Unread is a type of a connection that can hold a relationship into the resource of a neighbourhood and is not read, and why. It names no scope: a type that is not read
// is not read in any.
type Unread struct {
	Connection string       `json:"connection"`
	Type       string       `json:"type"`
	Reason     UnreadReason `json:"reason"`
}

// Page is what every answer that pages or says how far to trust it carries: the cursor of the next page, how far to trust the answer, which bound cut it and
// the instant it is complete up to. The settled instant belongs to one answer, for what the caller may read: it is never carried to a read of another list.
type Page struct {
	// Next is the cursor of the next page, empty when this is the last.
	Next       string     `json:"next"`
	Coverage   Coverage   `json:"coverage"`
	Truncation Truncation `json:"truncation"`
	// Settled is the instant up to which the answer is complete, and empty when the history cannot say.
	Settled Instant `json:"settled,omitempty"`
}

// HistoryRequest asks for the versions of one resource, newest first.
type HistoryRequest struct {
	// Target names the connection and the resource.
	Target Target `json:"target"`
	// From is the earliest instant, inclusive, and empty for the start of the history. To is the end, exclusive, and empty for now.
	From Instant `json:"from"`
	To   Instant `json:"to"`
	// Attributes limits every version to these recorded facts, at most MaxAttributeNames of them: a version holds those it has and no other, and one that has none holds an empty object. Empty keeps every
	// recorded fact. A count takes none.
	Attributes []string `json:"attributes,omitempty"`
	// Count asks how many versions the resource has in the window instead of the versions: exact up to MaxCount, and at least that many past it. A count has no page and no cursor.
	Count bool `json:"count,omitempty"`
	// Limit is the page size: 50 when zero, at most MaxHistoryVersions.
	Limit int `json:"limit"`
	// Cursor continues an answer: the next of the page before it.
	Cursor string `json:"cursor"`
}

// EndReason says why a version ended. A version that is still current has none.
type EndReason string

// The reasons a version ends. They are declared together, in one block of one file.
const (
	// EndChanged means a newer version replaced it.
	EndChanged EndReason = "changed"
	// EndRemoved means the source reported the resource gone.
	EndRemoved EndReason = "removed"
	// EndRecreated means the same name came back as another object.
	EndRecreated EndReason = "recreated"
	// EndAbsent means an exhaustive listing no longer named it.
	EndAbsent EndReason = "absent"
)

// Version is one state of a resource, over the interval in which it was current.
type Version struct {
	// From is the instant the version began, as the history noticed it. FromGap says of From what AtGap of a change says of At.
	From    Instant `json:"from"`
	FromGap Instant `json:"fromGap"`
	// To is the instant it ended, empty while it is current. ToGap says of To what FromGap says of From.
	To    Instant `json:"to"`
	ToGap Instant `json:"toGap"`
	// Incarnation is the plugin's identifier of the object, empty when none was given.
	Incarnation string `json:"incarnation"`
	// Labels are the labels of the version whose values the history holds.
	Labels map[string]string `json:"labels"`
	// WithheldLabels are the keys of the labels the resource carried in this version and whose values the history does not hold: a view says that the resource
	// has the label and that its value is not recorded. It is empty, never null, when there is none.
	WithheldLabels []string `json:"withheldLabels"`
	// Attributes is the recorded projection of the version, a JSON object, or empty for none.
	Attributes json.RawMessage `json:"attributes"`
	// EndReason says why the version ended, and is empty while it is current.
	EndReason EndReason `json:"endReason"`
	// SourceRevision is the plugin's revision of the version, evidence only.
	SourceRevision string `json:"sourceRevision"`
	// EventTime and EndEventTime are the plugin's own times for the change that began and ended the version, evidence only.
	EventTime    Instant `json:"eventTime"`
	EndEventTime Instant `json:"endEventTime"`
}

// HistoryResult is a page of the versions of one resource, newest first.
type HistoryResult struct {
	Page
	Versions []Version `json:"versions"`
	// Count is the number of versions of a request that counts. It is left out of every other answer, and its Versions are empty.
	Count *Count `json:"count,omitempty"`
}

// ActionOrigin identifies the finding behind a fix or rollback. Only the full view includes
// EvidenceHash. OfRun names the earlier run only when it is independently admitted.
type ActionOrigin struct {
	Kind         string `json:"kind"`
	CheckID      string `json:"checkID"`
	CheckVersion string `json:"checkVersion"`
	FindingID    string `json:"findingID"`
	FixID        string `json:"fixID"`
	EvidenceHash string `json:"evidenceHash,omitempty"`
	OfRun        string `json:"ofRun,omitempty"`
}

// ActionRun describes a run in relation to the requested incarnation or the resources it touched in the requested populations.
type ActionRun struct {
	// RunID names a list row. Only a full answer to an authenticated host window uses the Activity ID.
	// Trimmed answers use a keyed name stable across reads in this process, never a key to look up a record.
	RunID     string `json:"runID"`
	ActionID  string `json:"actionID"`
	ActorKind string `json:"actorKind"`
	// SessionLabel is the short label of the agent session or automation grant, empty for a person or in a trimmed answer.
	SessionLabel string        `json:"sessionLabel"`
	Origin       *ActionOrigin `json:"origin,omitempty"`
	Started      Instant       `json:"started"`
	Finished     Instant       `json:"finished"`
	Outcome      string        `json:"outcome"`
	Role         string        `json:"role"`
	Disposition  string        `json:"disposition"`
	Incomplete   bool          `json:"incomplete"`
	// Links are the resources of the populations asked about that the run touched, at most MaxWatchRunLinks, and are told only of a run that a read of populations returned: a run
	// of one resource says its Role and Disposition for that resource and no more.
	Links []RunLink `json:"links,omitempty"`
}

// ActionRunsResult is a page of action runs. Follow Next even after a short or empty page.
type ActionRunsResult struct {
	Runs []ActionRun `json:"runs"`
	Next string      `json:"next"`
	// Trimmed certifies that RunID and OfRun are keyed names, never Activity identifiers.
	Trimmed bool `json:"trimmed,omitempty"`
	// Settled is the instant up to which the answer to a read of populations is complete, for what the caller may read: a window that follows the runs reads on from it. It is empty
	// for the runs of one resource, and when the history cannot say.
	Settled Instant `json:"settled,omitempty"`
	// Truncation reports a cut of the links of a run or a scan that ended early.
	Truncation *Truncation `json:"truncation,omitempty"`
	// Skipped lists the connections the read reached for and did not read, each with why: empty when every one was read. It is never null.
	Skipped []Skipped `json:"skipped"`
}

// NodeState says how a resource stands now, compared with the state that was returned of it.
type NodeState string

// The states of a node. They are declared together, in one block of one file.
const (
	// NodeLive means the resource exists now, as the object that state is of.
	NodeLive NodeState = "live"
	// NodeHistorical means the name of the resource exists now as another object.
	NodeHistorical NodeState = "historical"
	// NodeRemoved means the resource does not exist now.
	NodeRemoved NodeState = "removed"
)

// Sense says which way a relationship reads between the two ends of an edge, as the history stored it.
type Sense string

// The senses of a relationship. They are declared together, in one block of one file.
const (
	// SenseForward means the relationship reads from the end that held the edge to the other: "uses".
	SenseForward Sense = "forward"
	// SenseInverse means it reads from the other end to the one that held the edge: "owns", which the owned resource holds. An edge of this sense is returned
	// with its ends swapped, so that it reads from Source to Target.
	SenseInverse Sense = "inverse"
	// SenseSymmetric means it reads both ways: "peers". Its ends are in the order the history stored them, and neither is the one it reads from.
	SenseSymmetric Sense = "symmetric"
)

// Origin says where an edge came from.
type Origin string

// The origins of an edge. They are declared together, in one block of one file.
const (
	// OriginStored means a resource declared the edge, and the history recorded it.
	OriginStored Origin = "stored"
	// OriginKeys means keys made the edge: Via says which rule joined which kind of key.
	OriginKeys Origin = "keys"
	// OriginLive means a walk of the connection read the edge as it is now: the history holds nothing of the connection, so the edge is not one it recorded.
	OriginLive Origin = "live"
)

// Via says what joined the two ends of an edge that keys made: the kind of the key, the rule and how sure it is. Value is the value the two ends share, as the host says it of
// the kinds a window may be told: it is empty for a kind of a sensitive value, and for a link that the host joined from the live index of a resource it holds no key text of, which
// holds a digest of a value and no value. With is the second key of a link that a rule of a pair made.
type Via struct {
	Kind     string  `json:"kind"`
	Value    string  `json:"value"`
	Rule     string  `json:"rule"`
	Strength string  `json:"strength"`
	With     *ViaKey `json:"with,omitempty"`
}

// FindingBadge is the number of confirmed open findings on a resource and its parts,
// with the highest effective severity. It carries no finding identities or evidence.
type FindingBadge struct {
	Count    int    `json:"count"`
	Severity string `json:"severity"`
}

// Node is one resource of a neighbourhood.
type Node struct {
	Resource Resource `json:"resource"`
	// Depth is the distance from the resource that was asked about, in edges followed in the sense of their relationships: zero for it, negative for the
	// resources reached by Up, positive for the ones reached by Down.
	Depth int `json:"depth"`
	// State says whether the resource exists now. A view offers a live link only to a resource that is live.
	State NodeState `json:"state"`
	// Unresolved is true when the history holds no state of the resource at the instant that was read, and the resource is in the answer only because a
	// relationship names it.
	Unresolved bool `json:"unresolved"`
	// Stub is set on a node that stands for a resource that a link reaches and the caller may not read: it names the plugin and the type and nothing else, and the resource of the node
	// holds the plugin alone. It is left out of every other node.
	Stub *Stub `json:"stub,omitempty"`
	// Unanswered lists the relationships that begin at the resource by a key that it refers to, of which every value was looked up now and is held by no resource of any connection that is open. It names
	// no kind and no value. It is set only in a read of now that follows links, for a live resource whose links the walk follows, and says nothing of a relationship that it does not list.
	Unanswered []string `json:"unanswered,omitempty"`
	// Findings is added by the host only to an admitted live neighbourhood for the person's own window.
	// Absence says nothing about whether the resource has been checked.
	Findings *FindingBadge `json:"findings,omitempty"`
	// Attributes is the JSON object of the recorded facts that the request named, as they were recorded in the state that was read: a fact that the resource does not hold is absent, never a null, and a
	// resource that holds none of them, or an unresolved one, holds an empty object. It is left out when the request named none. A live walk projects the same names from current facts.
	Attributes json.RawMessage `json:"attributes,omitempty"`
}

// Edge is a relationship between two nodes of a neighbourhood. It reads from Source to Target in the sense Type has, whichever end the history stored it on:
// for "owns", Source is the owner.
type Edge struct {
	// Source and Target are positions in Nodes.
	Source int `json:"source"`
	Target int `json:"target"`
	// Type is the relationship under which the edge was recorded.
	Type  string `json:"type"`
	Label string `json:"label"`
	// Sense is the sense the history stored the edge with. An edge of the inverse sense has its ends swapped; one of the symmetric sense does not.
	Sense  Sense  `json:"sense"`
	Origin Origin `json:"origin"`
	// Via is set only on an edge that keys made.
	Via *Via `json:"via,omitempty"`
	// Conflict is true on an edge that a rule of holders made between two resources that disagree on another exclusive key: neither is hidden. It is left out of every other edge.
	Conflict bool `json:"conflict,omitempty"`
	// Attributes are the facts of the edge, as they were recorded with it: a JSON object of at most [graphhistory.MaxEdgeAttributeFacts] facts in at most [graphhistory.MaxEdgeAttributesBytes] bytes, such as the
	// path a resource is mounted at. Two edges between the same resources that differ in them alone are two edges, and a change of them is an edge that ended and one that began. They are left out of an edge that
	// was recorded with none, of an edge that keys made and of every edge that a read of changes tells: those are slim. A live walk uses the same declaration as the ingest.
	Attributes json.RawMessage `json:"attributes,omitempty"`
	// From is the instant the edge began, and To the instant it ended, empty while it is current.
	From Instant `json:"from"`
	To   Instant `json:"to"`
}

// NeighbourhoodRequest asks for the resources around one resource.
type NeighbourhoodRequest struct {
	// Target names the connection and the resource. The resource is required.
	Target Target `json:"target"`
	// At is the instant to read, and now when empty.
	At Instant `json:"at"`
	// Up and Down are how far to follow the edges around the resource, from zero to MaxNeighbourhoodDepth. Each edge is followed in the sense of its
	// relationship: Down follows it from the resource it reads from to the one it reads to, and Up the other way.
	Up   int `json:"up"`
	Down int `json:"down"`
	// Relationships limits the edges followed. Empty follows every relationship.
	Relationships []string `json:"relationships"`
	// Attributes names the recorded facts to return on each node, at most MaxAttributeNames of them. Empty asks for none.
	Attributes []string `json:"attributes,omitempty"`
	// Counts asks for the first hop around the resource to be counted (see [Counts]): not cut by the nodes the answer holds or by the depth of the walk.
	Counts bool `json:"counts,omitempty"`
	// CountBy also counts the resources of the first hop by the value of this recorded fact. It needs Counts.
	CountBy string `json:"countBy,omitempty"`
	// MaxNodes is the most nodes the answer holds, the resource included: MaxNeighbourhoodNodes when zero.
	MaxNodes int `json:"maxNodes"`
	// Links says which links that keys make the walk crosses, besides the edges that resources declare: strong ones when it is empty, none for [LinksOff], and the weak ones as well for
	// [LinksAll]. A link is followed in the sense its rule gives it, is limited by Relationships like an edge, and reads as an edge of the origin [OriginKeys].
	Links LinkMode `json:"links,omitempty"`
}

// Neighbourhood is the resources around one resource and the edges between them. The first node is the resource that was asked about.
type Neighbourhood struct {
	Page
	Nodes []Node `json:"nodes"`
	Edges []Edge `json:"edges"`
	// LinkCuts counts, by rule, the resources the caller may read that a reference could have been linked to and was not, because one reference joins at most
	// [graphhistory.MaxLinksPerReference] holders. It is left out when none was.
	LinkCuts []LinkCut `json:"linkCuts,omitempty"`
	// Counts is the first hop around the resource, counted, when the request asked for it and the resource has a state at the instant read. A count that a bound stopped is named in Truncation.
	Counts *Counts `json:"counts,omitempty"`
}

// FindRequest asks which resources of one type have a name that begins with a prefix, as of an instant or now. A request that names labels, a key or a name asks for the
// resources that match every filter it names, in every type and every environment that the caller may read, or in the one type it names.
type FindRequest struct {
	// Target names the connection. A connection is required, and a resource is not allowed.
	Target Target `json:"target"`
	// Type is the resource type token of the plugin's catalog. It is required unless the request names labels, a key or a name.
	Type string `json:"type,omitempty"`
	// Scope is the identity dimensions of the resources, as their addresses have them. Empty means every scope of the type that the caller may read.
	Scope []resourcev2.ScopeEntry `json:"scope"`
	// Prefix is what the name of a resource begins with, byte for byte: no wildcard and no folding of case. Empty lists the type.
	Prefix string `json:"prefix"`
	// At is the instant to read, and now when empty.
	At Instant `json:"at"`
	// Limit is the page size: 50 when zero, at most MaxFindResults.
	Limit int `json:"limit"`
	// Cursor continues an answer: the next of the page before it.
	Cursor string `json:"cursor"`
	// IncludeRemoved asks for the resources that were removed before the instant as well, each as its last state. A page may then be short, or empty, and have a
	// cursor: follow the cursor until it is empty, and never take an empty page for the end of the list.
	IncludeRemoved bool `json:"includeRemoved"`
	// Name matches the resources that have exactly this name, the identifier of the resource inside its type and scope, and no other. Empty names none.
	Name string `json:"name,omitempty"`
	// Labels matches the resources that carry every one of these labels with the value given, at most MaxFindLabels of them, among the labels whose values the history holds: a
	// label that the host withholds is not found by its value. Empty names none.
	Labels map[string]string `json:"labels,omitempty"`
	// Key matches the resources that hold this key, or that refer to its value under its relationship. The host normalizes the value and hashes it for sensitive kinds.
	Key *FindKey `json:"key,omitempty"`
	// Identifier finds holders of a value in every non-sensitive kind that recognizes it. It takes a prefix, type or scope but no name, labels, key, count or cursor.
	// A host or authenticated host window can also find holders across admitted connections, including current live holders. The answer is one page.
	Identifier string `json:"identifier,omitempty"`
	// Links is a host-only restriction on cross-connection identifier reads, not a wire option.
	Links LinkMode `json:"-"`
	// Attributes names the recorded facts to return on each match, at most MaxAttributeNames of them. Empty asks for none.
	Attributes []string `json:"attributes,omitempty"`
	// Count asks for the resources of some types to be counted instead of listed (see [FindCount]): the request then names the scope and the instant, and nothing else.
	Count *FindCount `json:"count,omitempty"`
}

// FindKey is a key a find looks for: the kind of the value, the value before normalization or hashing, and the relationship of a reference. Without a relationship it matches the resources
// that hold the value, and with one it matches the resources that refer to it under that relationship.
type FindKey struct {
	Kind         string `json:"kind"`
	Value        string `json:"value"`
	Relationship string `json:"relationship,omitempty"`
}

// Match is one resource of a find.
type Match struct {
	Resource Resource `json:"resource"`
	// State says whether the resource exists now, compared with the state that was returned of it.
	State NodeState `json:"state"`
	// Removed is true when the resource did not exist at the instant that was read. Only a find that asked for the removed resources has such a match.
	Removed bool `json:"removed"`
	// RemovedAt is when the last state of a removed resource ended, as the host noticed it. RemovedGap says of it what AtGap of a change says of At.
	RemovedAt  Instant `json:"removedAt"`
	RemovedGap Instant `json:"removedGap"`
	// Attributes is the JSON object of the recorded facts that the request named, as the matching state held them. It is left out when the request named none.
	Attributes json.RawMessage `json:"attributes,omitempty"`
}

// Matches is a page of the resources a find matched, in ascending order of scope and then name, byte for byte.
type Matches struct {
	Page
	Matches []Match `json:"matches"`
	// Counts is one row for each connection and type that a find that counts was asked for. It is left out of every other answer.
	Counts []CountRow `json:"counts,omitempty"`
	// Live says the hub used the live route for this page rather than history. Neither a match's state nor the absence of a settled instant identifies that route.
	Live bool `json:"-"`
}

// ChangesRequest asks what changed in a window: among one resource and its neighbours, when its Target names a resource, and otherwise in the populations that the caller may read of
// Connections, which are the scope a watch names (see [WatchChanges]). Either form can also request action runs (see [ChangeRun]).
type ChangesRequest struct {
	// Target names the connection and the resource of a read of one resource's neighbourhood. A read of populations leaves it out, with Up, Down and Relationships.
	Target Target `json:"target"`
	// Up and Down are how far to follow the edges around the resource, as a neighbourhood follows them. Zero and zero is the resource alone.
	Up   int `json:"up"`
	Down int `json:"down"`
	// Relationships limits the edges followed. Empty follows every relationship.
	Relationships []string `json:"relationships"`
	// Connections are the connections of a read of populations, each narrowed to some of its types when it names any: as a watch names its connections (see [WatchConnection]). A read
	// of populations that names none reads every connection that the caller may read. It is left out of a read of one resource.
	Connections []WatchConnection `json:"connections,omitempty"`
	// From is the start of the window, exclusive, and To its end, inclusive. Empty To means now.
	From Instant `json:"from"`
	To   Instant `json:"to"`
	// Links says which of the links that keys make the window follows: see [LinkMode]. The default is strong. A link opens and closes in the window as an edge does; a resource that is live
	// only has no history, so its links are left out, and the coverage says which types were (see [Coverage.Left]). Only a read around one resource follows links, and only for a window of the
	// host or the host itself: a read of populations follows none, and names none, and neither does a read of a plugin, an agent, an automation or a guest.
	Links LinkMode `json:"links,omitempty"`
	// Runs includes action runs that touched the resources of the read. Off by default.
	Runs bool `json:"runs,omitempty"`
	// TrimRuns requires keyed names and no private details even in a host window.
	TrimRuns bool `json:"trimRuns,omitempty"`
	// Limit is the page size: 200 when zero, at most MaxChangeEntries.
	Limit int `json:"limit"`
	// Cursor continues an answer: the next of the page before it.
	Cursor string `json:"cursor"`
}

// ChangeKind says what happened to a resource or an edge.
type ChangeKind string

// The kinds of change. They are declared together, in one block of one file.
const (
	// ChangeAdded means it began to exist in the window.
	ChangeAdded ChangeKind = "added"
	// ChangeRemoved means it stopped existing in the window.
	ChangeRemoved ChangeKind = "removed"
	// ChangeModified means a resource changed in the window.
	ChangeModified ChangeKind = "modified"
)

// NodeChange is a change of one resource, without its labels and attributes.
type NodeChange struct {
	Kind ChangeKind `json:"kind"`
	At   Instant    `json:"at"`
	// AtGap is the start of the gap in which the change lies, and empty when it was seen as it happened: the host noticed the change only at the first complete
	// listing after a period in which the population was not observed, and it happened after AtGap and no later than At.
	AtGap    Instant  `json:"atGap"`
	Resource Resource `json:"resource"`
	// Depth is how far the resource is from the root of the read, as Node.Depth says it of a node: zero for the root, negative for a resource that Up reaches and positive for one that
	// Down reaches. A resource that the two walks of a window both reach is at the nearer of its two distances. It is zero in the changes of a feed, which has no root.
	Depth int `json:"depth"`
}

// EdgeChange is a change of one relationship. Like Edge, it reads from Source to Target in the sense Type has.
type EdgeChange struct {
	Kind ChangeKind `json:"kind"`
	At   Instant    `json:"at"`
	// AtGap is as NodeChange.AtGap, for the resource that holds the relationship in the history.
	AtGap  Instant  `json:"atGap"`
	Source Resource `json:"source"`
	Target Resource `json:"target"`
	Type   string   `json:"type"`
	Label  string   `json:"label"`
	Sense  Sense    `json:"sense"`
	Origin Origin   `json:"origin"`
	Via    *Via     `json:"via,omitempty"`
	// Depth is the distance of the nearer of the two ends of the edge, as NodeChange.Depth says it of a resource, with the sign of that end: where the read first meets the edge. It is
	// zero in the changes of a feed.
	Depth int `json:"depth"`
}

// Changes is a page of changes in order of time. A page is a stretch of the order that the window has: the entries of Nodes and Edges and the runs of Runs of one page come before
// every entry of the page after, in order of the instant of each and, for the entries of one instant, the changes of resources, then the changes of relationships (those that resources
// declare and those that keys make together, in the order the history keeps them) and then the runs, by the identifier of the run, so that the pages of a window, read to the last, hold
// each entry once and in order. A page holds at most Limit changes and at most Limit runs, and never more than MaxActionRuns of them; the cursor of a page goes on after what the page holds,
// whichever of the two it ran out of, and so a page of runs alone has no changes to say what they cover: its coverage and the causes of its truncation are those of no changes. A diff answers
// with the same type, and its Next is always empty.
type Changes struct {
	Page
	Nodes []NodeChange `json:"nodes"`
	Edges []EdgeChange `json:"edges"`
	// Runs are the action runs that touched the resources the changes are of, as a second kind of change, each at the instant the history recorded it. A run of a read around one resource
	// is one that touched the resource or a neighbour the caller may read. Population reads likewise include only runs with at least one admitted link, and only those links.
	// Runs are included only on request. A diff carries at most MaxActionRuns.
	Runs []ChangeRun `json:"runs,omitempty"`
	// RunTruncation reports cuts of the runs or their links, separately from the changes.
	// A scan may end early; follow Next even if a page is empty.
	RunTruncation *Truncation `json:"runTruncation,omitempty"`
	// Position binds a follow to the last page's actual reach, never to a later snapshot.
	Position FollowPosition `json:"-"`
}

// Unit names a population of a connection: the resources of one type in one scope.
type Unit struct {
	Type string `json:"type"`
	// Scope is the identity dimensions of the resources, as their addresses have them. Empty means every scope of the type.
	Scope []resourcev2.ScopeEntry `json:"scope"`
}

// CoverageRequest asks since when, and when not, populations of a connection were observed. A request that names units asks about exactly those, and one
// that names none asks to discover what is observed now.
type CoverageRequest struct {
	// Target names the connection. A connection is required, and a resource is not allowed.
	Target Target `json:"target"`
	// Units are the populations to ask about, at most MaxCoverageUnits. Empty asks to discover.
	Units []Unit `json:"units"`
	// Type limits discovery to one resource type. It is refused together with units.
	Type string `json:"type"`
	// From and To are the window to look for gaps in. Empty To means now.
	From Instant `json:"from"`
	To   Instant `json:"to"`
}

// Gap is an interval in which a population was not observed, after it was first observed.
type Gap struct {
	From Instant `json:"from"`
	To   Instant `json:"to"`
}

// PopulationCoverage is how well one population was observed.
type PopulationCoverage struct {
	Population Population `json:"population"`
	// FirstObserved is the instant the population was first observed: the start of its history. Empty for one that never was.
	FirstObserved Instant `json:"firstObserved"`
	// ObservedSince is the instant observation of the population began and has gone on since, empty when it is not observed now.
	ObservedSince Instant `json:"observedSince"`
	// Gaps are the intervals of the window in which the population was not observed, oldest first.
	Gaps []Gap `json:"gaps"`
}

// CoverageResult is the coverage of the populations of a connection.
type CoverageResult struct {
	Page
	Populations []PopulationCoverage `json:"populations"`
}

// StatementRequest asks for one read-only statement to be run over what the caller may read.
type StatementRequest struct {
	// Target is the connection to read, or every connection the caller can reach when it names none. It is the one way a window selects an environment: the language names none,
	// and a statement that names a resource that two connections observe, with different environments, is refused as ambiguous until the call names one of them.
	Target Target `json:"target"`
	// Text is the statement, at most MaxStatementBytes.
	Text string `json:"text"`
	// Params are the parameters of the statement, a JSON object of at most MaxStatementParamsBytes, opaque to the host.
	Params json.RawMessage `json:"params"`
	// At is the instant the statement reads as of, and now when empty. The host never edits the text of a statement to apply it.
	At Instant `json:"at"`
	// Explain asks for the plan of the statement instead of its rows, with what the plan may cost and the budget of the caller to set it against. It reads nothing of the history, and is
	// answered whatever the plan costs: a statement that is run is refused when its plan costs more than the budget allows.
	Explain bool `json:"explain"`
	// MaxRows bounds the rows: 1000 when zero, at most MaxStatementRows. It is part of what the plan costs: a caller whose budget allows fewer rows asks for no more than that.
	MaxRows int `json:"maxRows"`
	// Links opts into strong key links with [LinksStrong] and weak ones as well with [LinksAll]. Empty and [LinksOff] follow declared relationships alone.
	// A named connection still selects its own environments. Omit it to cross connections. Only the host and its authenticated windows may follow links,
	// and only over populations they may read whole. The plan and the run use the same mode and reach.
	Links LinkMode `json:"links,omitempty"`
}

// Diagnostic says what is wrong with a statement that was refused, and where. It describes the statement the caller wrote and holds nothing else.
type Diagnostic struct {
	Message string `json:"message"`
	// Code names the kind of fault in a stable token of at most 32 characters, A to Z and the underscore. It is the language's own word and is never translated. Empty when the
	// history names none.
	Code string `json:"code"`
	// Line and Column count from one, and say where the place of the fault begins. They are zero when not known.
	Line   int `json:"line"`
	Column int `json:"column"`
	// EndLine and EndColumn say where the place ends, in the same terms: just past its last character. They are zero when not known, and then the place is its beginning alone.
	EndLine   int `json:"endLine"`
	EndColumn int `json:"endColumn"`
}

// StatementEnvelopeVersion is the version of the envelope a window reads: version 3, which the hub writes in its own terms and not in the history's (see [Envelope]). The history's
// own version is 1 and is read by the hub alone: what the hub reads of it, it names for the caller (every node of the graph is a resource that the host has admitted, every relationship
// reads in the sense of its type, every population names its connection, every instant is the hub's), and what it does not read it does not pass on.
const StatementEnvelopeVersion = 3

// StatementResult is the answer to a statement: the envelope of its result, or the diagnostic of its refusal, and never both.
type StatementResult struct {
	// EnvelopeVersion is the version of the envelope, StatementEnvelopeVersion. A window rejects a version it does not know. It is zero when the statement was
	// refused.
	EnvelopeVersion int `json:"envelopeVersion"`
	// Envelope is the JSON document of the result, null when the statement was refused: an [Envelope], which [ReadEnvelope] reads.
	Envelope json.RawMessage `json:"envelope"`
	// Diagnostic says what is wrong with a statement that was refused, and where. It is null when the statement ran.
	Diagnostic *Diagnostic `json:"diagnostic"`
	// Cost is what the plan of the statement may cost at the most, as the history says it before the statement runs: the same for an answer that explains the statement and for one that
	// runs it, and a run never exceeds it. It is zero when the statement was refused, which has no plan.
	Cost StatementCost `json:"cost"`
	// Budget is the caller's limit on Cost. Unless Unbounded is set, a plan over any limit is refused before it runs.
	Budget StatementBudget `json:"budget"`
	// Settled is the instant up to which the answer is complete for what the caller may read.
	Settled Instant `json:"settled,omitempty"`
	// Skipped lists the connections the statement reached for and did not read, each with why: the ones that read nothing, and the ones the caps of a read left out. A statement
	// that names no connection reads every one its caller may read, so this is how it says that its answer is not of all of them. It is never null.
	Skipped []Skipped `json:"skipped"`
}

// CatalogRequest asks what the history of a connection holds.
type CatalogRequest struct {
	// Target is the connection to read, or every connection the caller can reach when it names none.
	Target Target `json:"target"`
	// Type asks, besides, which types can link to this type of the connection that Target names (see [LinkedTypes]).
	Type string `json:"type,omitempty"`
}

// CatalogEntry is a name with how many times it occurs.
type CatalogEntry struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

// CatalogResult lists what the populations the caller may read hold now, for completion and filters.
type CatalogResult struct {
	Page
	// Types are the resource types, with the number of resources of each.
	Types []CatalogEntry `json:"types"`
	// Relationships are the stored relationships, with the number of live edges of each.
	Relationships []CatalogEntry `json:"relationships"`
	// LabelKeys are the label keys, with the number of resources that hold each.
	LabelKeys []CatalogEntry `json:"labelKeys"`
	// KeyKinds are the kinds of key that the catalogs of the connections the caller may read declare, for a caller that follows links, sorted by name. A kind that only connections it may
	// not read name is not told, and nothing is counted of any. It is left out when there is none.
	KeyKinds []KeyKind `json:"keyKinds,omitempty"`
	// LinkedTypes answers [CatalogRequest.Type], for a caller that follows links.
	LinkedTypes *LinkedTypes `json:"linkedTypes,omitempty"`
}

// KeyKind is a kind of key, as the catalogs the caller may read declare it: how a resource holds a value of it, how sure a link of it is, and whether its values are stored as a hash and
// never told. It carries no value and no count.
type KeyKind struct {
	Name string `json:"name"`
	// Cardinality is exclusive when one thing holds a value of the kind, and shared when many do.
	Cardinality string `json:"cardinality"`
	// Strength is strong when a link of the kind is sure, and weak when it is evidence a view marks "probably".
	Strength string `json:"strength"`
	// Sensitive says that the host stores the values of the kind as a keyed hash.
	Sensitive bool `json:"sensitive"`
}
