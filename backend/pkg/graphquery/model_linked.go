package graphquery

import (
	"encoding/json"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// Count is a number the history counted. N is exact unless AtLeast is set: then a bound stopped the count and there are N or more. There is no other word for a number the history did not
// reach, and never "about": a window draws an exact number plain and a bounded one as at least. An answer that holds a count that a bound stopped names the bound in its truncation, with the
// cause [CauseScan], and a resource that the caller may not read is never counted, so what it holds never decides which of the two a count is.
type Count struct {
	N       int  `json:"n"`
	AtLeast bool `json:"atLeast"`
}

// CountDirection says which way a walk went to reach the resources of a count, as the sign of [Node.Depth] says it of a node: down follows a relationship in the sense it reads in, and up
// follows it against that sense.
type CountDirection string

// The directions of a count. They are declared together, in one block of one file.
const (
	// CountDown means the walk followed the relationship from the resource it reads from to the one it reads to.
	CountDown CountDirection = "down"
	// CountUp means the walk followed the relationship from the resource it reads to, to the one it reads from.
	CountUp CountDirection = "up"
)

// RelationshipCount is the resources of one type that a walk reached by one relationship, in one direction. A resource is counted once, by the last step of the shortest walk to it, and
// down wins a tie with up.
type RelationshipCount struct {
	Relationship string `json:"relationship"`
	// Sense is the sense the history stored the relationship with.
	Sense     Sense          `json:"sense"`
	Direction CountDirection `json:"direction"`
	// Type is the resource type of the far end.
	Type  string `json:"type"`
	Count Count  `json:"count"`
}

// AttributeCount is the resources that a count reached which hold one value of a recorded fact. Value is the JSON of the fact as it was recorded, and is not rewritten: 1 and 1.0 are two
// values, and so are [1, 2] and [1,2]. It is left out of the entry that counts the resources that hold no such fact.
type AttributeCount struct {
	Value json.RawMessage `json:"value,omitempty"`
	Count Count           `json:"count"`
}

// Counts is the first hop around a resource, counted and never listed: the resources one relationship away, whatever depth the walk of the answer reached and however many nodes it held.
// It counts the relationships that resources declare, and no link that keys make.
type Counts struct {
	// Total is how many distinct resources the first hop reaches, the resource itself not counted.
	Total *Count `json:"total,omitempty"`
	// ByRelationship partitions Total by relationship, direction and far type, in the order the history first met them.
	ByRelationship []RelationshipCount `json:"byRelationship"`
	// ByAttribute partitions Total by the value of the fact the request named, and holds an entry without a value for the resources that hold none. It is left out when the request named no fact.
	ByAttribute []AttributeCount `json:"byAttribute,omitempty"`
	Reason      CountReason      `json:"reason,omitempty"`
}

// FindCount asks a find to count the resources of some types instead of listing them: one row for each connection and type (see [CountRow]), in the scope the request names.
type FindCount struct {
	// Types are the resource types to count, from one to MaxCountTypes of them. A type that is named twice is counted once.
	Types []string `json:"types"`
}

// CountReason says why a type of a connection has no count: the word a window chooses its mark from.
type CountReason string

// The reasons a type has no count. They are declared together, in one block of one file.
const (
	// CountPending means the connection does not read the type yet, or not just now: ask again.
	CountPending CountReason = "pending"
	// CountRefused means the plugin refused to list the type for the connection: asking again does not help.
	CountRefused CountReason = "refused"
	// CountNeverRecorded means nothing was recorded of the type in the scope that was asked, for the connection.
	CountNeverRecorded CountReason = "neverRecorded"
	// CountNotCounted means admission does not cover every member of the populations the history would count.
	CountNotCounted CountReason = "notCounted"
)

// CountRow is how many resources of one type one connection reads, in the scope a find asked for, as of the instant it asked for. A type that the connection cannot list is not counted as
// zero: its row names the reason and holds no count. Two connections to one cluster share what they read, and it is counted once, in the row of the first of them in the order the call named them.
type CountRow struct {
	Plugin     string `json:"plugin"`
	Connection string `json:"connection"`
	Type       string `json:"type"`
	// Count is left out when Reason says why there is none. When the type is read and nothing of it is live in the scope, it is an exact zero.
	Count  *Count      `json:"count,omitempty"`
	Reason CountReason `json:"reason,omitempty"`
}

// LinkedRequest asks for the resources linked to each of up to MaxLinkedRoots resources of one connection, one hop away in either direction, in one read of the history: the list of a
// column or of the rows of an extension, which a read of each resource would make many reads of and lay out the reach of again every time. A call about one resource names it as its target and names no
// roots: the answer holds one entry, and the call is the one that the UI of a plugin makes for the resource its page is about.
type LinkedRequest struct {
	// Target names the connection that every root is read through, with no resource, or the one resource that is the root, with no Roots.
	Target Target `json:"target"`
	// Roots names the resources of a connection. A reference naming another incarnation at the requested instant has an absent slot.
	Roots []resourcev2.ResourceReference `json:"roots"`
	// omitted holds the positions the host refused at the boundary, before the call took a slot.
	omitted uint64
	// exact, set by the hub alone, holds the read to the relationships whose declarations name their other end (see [exactRead]).
	exact *exactRead
	// declarations, set by the hub alone, is what the walks of one call share where the read is live (see [LiveRequest.Declarations]).
	declarations LiveDeclarations
	// At is the instant to read, and now when empty.
	At Instant `json:"at"`
	// Types are the resource types of the far ends to list and to count, from one to MaxCountTypes of them.
	Types []string `json:"types"`
	// Relationships limits the relationships followed. Empty follows every relationship.
	Relationships []string `json:"relationships"`
	// Attributes names the recorded facts to return on each linked resource, at most MaxAttributeNames of them. Empty asks for none.
	Attributes []string `json:"attributes,omitempty"`
	// PerRoot is how many linked resources of each root are listed: DefaultLinkedPerRoot when zero, at most MaxLinkedPerRoot. It limits the list and never the count.
	PerRoot int `json:"perRoot"`
	// Links says which of the links that keys make the read crosses as well, as [NeighbourhoodRequest.Links] does: left out, the strong ones. Only the host and the person's own window
	// follow links, whatever a request names (see [Hub.Linked]).
	Links LinkMode `json:"links,omitempty"`
}

// LinkedRoot is the answer for one root of a [LinkedRequest].
type LinkedRoot struct {
	// Found is true when the root has a state at the instant read. An absent or refused root has an exact zero. An unobserved root has a lower bound and partial coverage.
	Found bool `json:"found"`
	// Nodes are the resources linked to the root that the request's types and relationships select, the first PerRoot of them, down and then up, as the history chose them: a resource is
	// listed once, however many relationships join it to the root. Depth is 1 for a resource that the root reads to and -1 for one that reads to the root. It is empty, never null, when the
	// root was not found or links to nothing.
	Nodes []Node `json:"nodes"`
	// Edges holds the relationship that links each of Nodes to the root: Edges[i] is the one of Nodes[i]. As in a neighbourhood it reads from its Source to its Target in the sense its
	// relationship has, and its ends are positions: 0 is the root, and i+1 is Nodes[i].
	Edges []Edge `json:"edges"`
	// Count includes neighbours past PerRoot. With member-level admission it is a lower bound from the visible neighbours in the first hundred.
	Count Count `json:"count"`
}

// Linked is the answer to a [LinkedRequest]: one entry for each root, in the order of the request.
type Linked struct {
	Page
	Roots []LinkedRoot `json:"roots"`
}

// DependentsRequest asks how many resources depend on one resource: the ones that would be affected if it went away. It counts, and never lists.
type DependentsRequest struct {
	// Target names the connection and the resource. The resource is required.
	Target Target `json:"target"`
	// At is the instant to read, and now when empty.
	At Instant `json:"at"`
	// Depth is how far the walk reaches, from one to MaxDependentsDepth: DefaultDependentsDepth when zero.
	Depth int `json:"depth"`
	// Relationships are the relationships a dependent reaches the resource through. A resource that reads to the resource through one is a dependent, except for the relationships that make
	// the resource a dependent of the one that holds it, which are followed the other way (see dependents.go). Empty takes the relationships of the table of the hub.
	Relationships []string `json:"relationships"`
}

// TypeCount is how many resources of one type a count reached.
type TypeCount struct {
	Type  string `json:"type"`
	Count Count  `json:"count"`
}

// Dependents is how many resources depend on one resource, in all and by type. A resource that depends on it in both ways of the table is counted once for each.
type Dependents struct {
	Page
	Total  *Count      `json:"total,omitempty"`
	ByType []TypeCount `json:"byType"`
	Reason CountReason `json:"reason,omitempty"`
}
