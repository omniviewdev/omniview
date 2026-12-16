package graphhistory

import (
	"fmt"
	"slices"
)

// PathDirection says which way a path may cross the relationships it follows.
type PathDirection string

// The directions of a path.
const (
	// PathDown crosses each relationship in the sense it reads in, as the Down of a neighbourhood does: from the resource it reads from to the
	// resource it reads to. A path from an owner reaches what it owns, and a path from what is owned does not reach its owner. A relationship that
	// is [SenseSymmetric] reads both ways, so a path crosses it from either end.
	PathDown PathDirection = "down"
	// PathAny crosses a relationship either way, so that two resources are joined when they are related at all, whichever reads from the other.
	PathAny PathDirection = "any"
)

// Valid reports whether the text is a direction of a path.
func (d PathDirection) Valid() bool { return d == PathDown || d == PathAny }

// PathQuery asks for the shortest chain of relationships between two resources: the fewest relationships that lead from one to the other.
//
// The path is read as of At, or now when At is empty, and crosses the relationships that were current then: each in the sense it reads in, or
// either way, as Direction says. It never crosses a resource that Allow leaves out, nor a relationship whose far end the list leaves out, and a
// From or a To that the list leaves out, or that was never recorded, is [ErrNotFound], as a root of every read is. A From or a To that the history
// holds no state of at the instant is not an error: no path joins it to anything then, and the answer says so.
//
// A path crosses at most MaxHops relationships, and a search examines at most MaxPathNodes resources. When several paths have the fewest relationships
// the one that is returned is for the implementation to choose, and the same read of the same history returns the same one.
type PathQuery struct {
	// From is the resource the path starts at, and To the resource it ends at. A path from a resource to itself holds that resource alone.
	From Ref `json:"from"`
	To   Ref `json:"to"`
	// Direction says whether the path may cross a relationship against its sense. It is required.
	Direction PathDirection `json:"direction"`
	// At is the instant to read, and now when empty.
	At Instant `json:"at"`
	// MaxHops is the most relationships the path may cross: MaxPathHops when zero, and no more than that.
	MaxHops int `json:"maxHops"`
	// Relationships limits the edges crossed to these stored relationships, at most MaxRelationshipFilters. Empty crosses every relationship.
	Relationships []string `json:"relationships"`
	// Links says whether the path may cross the links that keys make, as it crosses edges: see [NeighbourhoodQuery.Links].
	Links bool `json:"links"`
	// Weak opts into weak links for the search and its answer, as [NeighbourhoodQuery.Weak] does.
	Weak bool `json:"weak"`
	// Allow is what the caller may read.
	Allow []Population `json:"allow"`
}

// Validate refuses a query that no implementation can serve: a resource that is not valid, a direction that is none, an instant that is not canonical,
// more hops or more relationships than the bounds allow, a relationship that is not valid text, or an allow list that is not valid. That the
// resources are within the list is for the implementation to say, as it alone knows what it recorded.
func (q PathQuery) Validate() error {
	if err := q.From.Validate(); err != nil {
		return err
	}
	if err := q.To.Validate(); err != nil {
		return err
	}
	if !q.Direction.Valid() {
		return fmt.Errorf("%w: a path crosses relationships down or either way", ErrInvalid)
	}
	if _, err := q.At.Micros(); err != nil {
		return err
	}
	if q.MaxHops < 0 || q.MaxHops > MaxPathHops {
		return fmt.Errorf("%w: a path crosses at most %d relationships", ErrInvalid, MaxPathHops)
	}
	if err := ValidateWalk(0, 0, q.Relationships); err != nil {
		return err
	}
	return ValidateAllow(q.Allow)
}

// ValidateWalk refuses how far a walk goes and along which relationships when they break the bounds of this package: a depth that is negative or more
// than MaxNeighbourhoodDepth in either direction, more than MaxRelationshipFilters relationships, or a relationship that is empty or not valid text.
func ValidateWalk(up, down int, relationships []string) error {
	if up < 0 || up > MaxNeighbourhoodDepth || down < 0 || down > MaxNeighbourhoodDepth {
		return fmt.Errorf("%w: a walk goes at most %d levels in each direction", ErrInvalid, MaxNeighbourhoodDepth)
	}
	if len(relationships) > MaxRelationshipFilters {
		return fmt.Errorf("%w: a walk is limited to at most %d relationships", ErrInvalid, MaxRelationshipFilters)
	}
	if slices.ContainsFunc(relationships, func(relationship string) bool { return relationship == "" || !ValidText(relationship) }) {
		return fmt.Errorf("%w: a relationship is valid text of at most %d bytes", ErrInvalid, MaxNameBytes)
	}
	return nil
}

// PathResult is the shortest path between two resources, or the fact that the search found none.
type PathResult struct {
	// Found is true when a path exists within the bounds. When it is false Nodes and Links are empty, and Truncation says whether a bound ended the
	// search: a path that is not found is not shown not to exist unless the answer is not truncated.
	Found bool `json:"found"`
	// Nodes are the resources of the path, From first and To last. Each node's Depth is the number of relationships crossed to reach it, so that the
	// first is zero.
	Nodes []Node `json:"nodes"`
	// Links are the relationships crossed, as stored: Links[i] joins Nodes[i] and Nodes[i+1], in whichever orientation it was stored, and Sense
	// says which way it reads. A link that keys made is among them when the query asked for it, with its Via. Each carries the [Link.Attributes] of its edge.
	Links []Link `json:"links"`
	// Coverage tells how far to trust the answer: the populations of the resources of the path were observed over the instant, or the search found
	// none and the populations of the resources it examined were.
	Coverage Coverage `json:"coverage"`
	// Truncation names the bounds that kept the search from seeing every path: [CauseDepth] when a resource at the last level of the search has a
	// relationship to a resource it did not reach, so that a longer path may exist; [CauseNodes] when the search examined MaxPathNodes resources;
	// [CauseFanOut] when a resource had more relationships than the search follows, or a key join reached more holders than [MaxLinksPerReference]. A path that was found is a
	// shortest of the paths the search saw, and only fan-out can have hidden a shorter one.
	Truncation Truncation `json:"truncation"`
	// LinkCuts says, by rule, how many distinct holders the cap left out of what the search followed: see [NeighbourhoodResult.LinkCuts]. It is absent from the encoding
	// when none was.
	LinkCuts []LinkCut `json:"linkCuts,omitempty"`
	// Settled is the instant up to which this answer is complete for the populations of Allow: see "What an answer is complete up
	// to" in the package documentation. Empty when the implementation cannot say.
	Settled Instant `json:"settled,omitempty"`
}
