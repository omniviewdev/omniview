package graphquery

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// What a dependent is.
//
// A resource depends on another when it would be affected if the other went away. The graph does not say so: it says which resources are related, and by which relationship. This file is the one
// place the hub says which relationships make a dependent, so that every caller that asks (a review of what a delete would leave behind, a check) asks the same question, and a change of the
// answer is a change of this table and of no caller.
//
// A resource that reads to the target through one of the relationships of [dependentRelationships] is a dependent: the pod that uses a config map, the pod that runs on a node, the resource that is
// backed by a volume, the one that authenticates with a secret, the one that a controller manages. The walk goes up from the target. What the target owns goes with it, so the resources of
// [ownedRelationships] are followed the other way, down from the target, to what it owns. A relationship that the caller names and the table does not know reads from a dependent to what it depends
// on, as most of the table does, and is followed up.

// dependentWalkCount is how many walks a count of dependents makes at the most: one up, and one down.
const dependentWalkCount = 2

// dependentRelationships are the relationships through which a resource that reads to the target depends on it.
func dependentRelationships() []string {
	return []string{"uses", "runs_on", "backed_by", "authenticates_with", "manages"}
}

// ownedRelationships are the relationships through which a resource depends on the one that reads to it.
func ownedRelationships() []string { return []string{"owns"} }

// dependencyWalks splits the relationships of a count of dependents by the way each is followed: up, against the sense it reads in, to the resources that read to the target, and down, to the
// resources the target reads to. Empty relationships are the table.
func dependencyWalks(requested []string) ([]string, []string) {
	if len(requested) == 0 {
		return dependentRelationships(), ownedRelationships()
	}
	owned := ownedRelationships()
	var up, down []string
	for _, relationship := range requested {
		if slices.Contains(owned, relationship) {
			down = append(down, relationship)
		} else {
			up = append(up, relationship)
		}
	}
	return up, down
}

// DependentWalks is the relationships of the table of the hub, split by the way each is followed. A count over both walks counts a resource that both reach twice; a caller
// that must not count it twice asks for each walk by naming its relationships.
func DependentWalks() ([]string, []string) { return dependencyWalks(nil) }

// validateDependents checks what a count of dependents asks before the host is asked about it, and returns the depth of the walks.
func validateDependents(request *DependentsRequest) (int, error) {
	if err := ValidateTarget(request.Target, TargetResource); err != nil {
		return 0, err
	}
	if err := validateInstant(request.At); err != nil {
		return 0, err
	}
	if request.Depth < 0 || request.Depth > MaxDependentsDepth {
		return 0, Invalid(fmt.Sprintf("The dependents of a resource are counted to a depth between one and %d.", MaxDependentsDepth))
	}
	return cmp.Or(request.Depth, DefaultDependentsDepth), validateWalk(0, 0, request.Relationships)
}

// Dependents counts the resources that depend on one resource, as of an instant or now, in all and by type, and never lists them. It walks the relationships of the table of the hub (see
// dependents.go), up for the resources that read to the resource and down for what it owns, to the depth that was asked, and each walk is counted by the history to its bound: a total that the
// bound stopped is at least that many. What the caller may not read is not counted, as it is not in any read. A resource that depends on the one asked about in both ways is counted once for each.
// A resource that was never recorded, one the caller may not read, and one whose reference names an incarnation that is not the one recorded at its address (see [staleIncarnation]) are
// answered alike.
func (h *Hub) Dependents(ctx context.Context, principal invocation.Principal, request DependentsRequest, opts ...Option) (Dependents, error) {
	depth, err := validateDependents(&request)
	if err != nil {
		return Dependents{}, err
	}
	c, err := h.openFor(ctx, OperationDependents, principal, request.Target, opts)
	live, err := c.useLive(request.At, err)
	if err != nil {
		return Dependents{}, err
	}
	if live {
		return c.liveDependents(ctx, &request, depth)
	}
	if _, err = c.nameOf(ctx, c.root); err != nil {
		if ctx.Err() != nil {
			return Dependents{}, ctx.Err()
		}
		return Dependents{}, notFound()
	}
	if !c.wholeReach(ctx) {
		return c.uncountedDependents(ctx, &request)
	}
	return c.tallyDependents(ctx, &request, depth)
}

func (c *call) tallyDependents(ctx context.Context, request *DependentsRequest, depth int) (Dependents, error) {
	walks := c.dependentWalks(request, depth)
	var err error
	var coverage graphhistory.Coverage
	var truncation graphhistory.Truncation
	var settled graphhistory.Instant
	var total Count
	byType := []TypeCount{}
	var out graphhistory.TallyResult
	for i := range walks {
		if out, err = c.hub.reader.Tally(ctx, walks[i]); err != nil {
			return Dependents{}, c.words(ctx, err)
		}
		if err = c.checkTally(&walks[i], &out); err != nil {
			return Dependents{}, err
		}
		if i == 0 {
			coverage, truncation, settled = out.Coverage, out.Truncation, out.Settled
		} else {
			coverage, truncation, settled = uniteCoverage(coverage, out.Coverage), joinTruncation(truncation, out.Truncation), earliest(settled, out.Settled)
		}
		total = Count{N: total.N + out.Total.N, AtLeast: total.AtLeast || out.Total.AtLeast}
		byType = addTypeCounts(byType, out.ByRelationship)
	}
	if err = c.hub.checkRoot(ctx, c.root, request.Target.Reference, c.reach.Allow(), graphhistory.Instant(request.At), settled); err != nil {
		return Dependents{}, c.words(ctx, err)
	}
	page, err := c.pageOf("", coverage, truncation, settled)
	if err != nil {
		return Dependents{}, err
	}
	// The types that can hold a dependent and that the connection is not reading are missing from the count, and a count that is missing them is not a whole one.
	if unread := c.unreadWithin(dependentHolders(request), depth); len(unread) > 0 {
		page.Coverage.Unread, page.Coverage.Partial = unread, true
	}
	if total.AtLeast || saysScan(truncation) {
		total.AtLeast = true
		for i := range byType {
			byType[i].Count.AtLeast = true
		}
	}
	slices.SortFunc(byType, func(a, b TypeCount) int { return strings.Compare(a.Type, b.Type) })
	return Dependents{Page: page, Total: &total, ByType: byType, Reason: ""}, nil
}

// A tally lists groups, not their members. Without whole-population admission the only
// question the history can safely answer is whether the named object exists.
func (c *call) uncountedDependents(ctx context.Context, request *DependentsRequest) (Dependents, error) {
	if err := c.requireRoot(ctx, request.Target.Reference, request.At); err != nil {
		return Dependents{}, err
	}
	var empty graphhistory.Coverage
	page, err := c.pageOf("", empty, graphhistory.Cut(), "")
	if err != nil {
		return Dependents{}, err
	}
	return Dependents{Page: page, Total: nil, ByType: []TypeCount{}, Reason: CountNotCounted}, nil
}

// dependentWalks is the counts of the walks of a count of dependents: one up from the resource, through the relationships that read to it, and one down, through the relationships that it
// reads along to what depends on it. A walk with no relationships is not made.
func (c *call) dependentWalks(request *DependentsRequest, depth int) []graphhistory.TallyQuery {
	up, down := dependencyWalks(request.Relationships)
	walks := make([]graphhistory.TallyQuery, 0, dependentWalkCount)
	at := graphhistory.Instant(request.At)
	if len(up) > 0 {
		walks = append(walks, graphhistory.TallyQuery{Root: c.root, At: at, Up: depth, Down: 0, Relationships: up, Kinds: nil, Attribute: "", Allow: c.reach.Allow()})
	}
	if len(down) > 0 {
		walks = append(walks, graphhistory.TallyQuery{Root: c.root, At: at, Up: 0, Down: depth, Relationships: down, Kinds: nil, Attribute: "", Allow: c.reach.Allow()})
	}
	return walks
}

// dependentHolders is the question of which types can hold a dependent of the target: the types that can hold a relationship into it, through the relationships that make a resource a
// dependent, up and down.
func dependentHolders(request *DependentsRequest) NeighbourhoodRequest {
	up, down := dependencyWalks(request.Relationships)
	var holders NeighbourhoodRequest
	holders.Target, holders.Relationships = request.Target, slices.Concat(up, down)
	return holders
}

// addTypeCounts adds the resources that a walk counted to the counts by type, each type once.
func addTypeCounts(counts []TypeCount, groups []graphhistory.RelationshipCount) []TypeCount {
	for i := range groups {
		group := &groups[i]
		at := slices.IndexFunc(counts, func(one TypeCount) bool { return one.Type == group.Kind })
		if at < 0 {
			counts = append(counts, TypeCount{Type: group.Kind, Count: countOf(group.Count)})
			continue
		}
		counts[at].Count = Count{N: counts[at].Count.N + group.Count.N, AtLeast: counts[at].Count.AtLeast || group.Count.AtLeast}
	}
	return counts
}
