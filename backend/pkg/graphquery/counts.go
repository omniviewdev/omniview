package graphquery

import (
	"context"
	"errors"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

// Counts. The history counts what a read asks it to count, in reads of their own: a count cannot come from an answer, which a bound on its nodes stops. The hub holds each of them to what
// it asked: a total over its bound, a group of a type that no population the caller may read holds, a direction that the walk did not take and a relationship that was not asked for are
// the history's fault, and fail the whole read. A count that a bound stopped is exact up to the bound and says so (see [Count]), and the truncation of its answer names the cause.

func countOf(in graphhistory.Count) Count { return Count{N: in.N, AtLeast: in.AtLeast} }

// wholeReach is a policy decision, not a test of the members that happened to be returned. A walk can
// charge any population in its allow list before applying relationship or far-type filters.
func (c *call) wholeReach(ctx context.Context) bool {
	if c.hub.wholePopulation == nil {
		return false
	}
	locate := c.reach.Locator()
	for _, pop := range c.reach.Allow() {
		location, ok := locate(graphhistory.Ref{Environment: pop.Environment, Type: pop.Type, Scope: pop.Scope, Name: ""})
		if !ok || !c.hub.wholePopulation(ctx, c.operation, location) {
			return false
		}
	}
	return true
}

// checkCount refuses a count over the bound the history was asked to keep it to.
func checkCount(count graphhistory.Count, bound int) error {
	if count.N < 0 || count.N > bound {
		return answeredWrongly("Graph history returned a count over its bound.")
	}
	return nil
}

// saysScan says whether a truncation names the bound on the work of a read, which is the cause of every count that is stopped.
func saysScan(truncation graphhistory.Truncation) bool {
	return truncation.Truncated && slices.Contains(truncation.Causes, graphhistory.CauseScan)
}

// checkStopped refuses an answer that holds a count that was stopped and does not say that a bound did it: the history is held to saying which of the two a count is.
func checkStopped(stopped bool, truncation graphhistory.Truncation) error {
	if stopped && !saysScan(truncation) {
		return answeredWrongly("Graph history stopped a count and did not say that a bound did.")
	}
	return nil
}

// joinTruncation is the truncation of two reads that make one answer: cut when either was, by the causes of both, each once. It never changes what a read returned.
func joinTruncation(a, b graphhistory.Truncation) graphhistory.Truncation {
	if !b.Truncated {
		return a
	}
	joined := a
	joined.Truncated = true
	for _, cause := range b.Causes {
		if !slices.Contains(joined.Causes, cause) {
			joined.Causes = slices.Concat(joined.Causes, []graphhistory.Cause{cause})
		}
	}
	return joined
}

// uniteCoverage is the coverage of two reads of one list of populations that make one answer: a population is listed once, however many of the reads did not observe it, and the history
// starts at the later of the two starts.
func uniteCoverage(a, b graphhistory.Coverage) graphhistory.Coverage {
	united := a
	united.Partial = a.Partial || b.Partial
	united.BeforeHistoryStart = a.BeforeHistoryStart || b.BeforeHistoryStart
	united.HistoryStart = latest(a.HistoryStart, b.HistoryStart)
	merged := slices.Clone(a.Unobserved)
	for _, population := range b.Unobserved {
		if !slices.Contains(merged, population) {
			merged = append(merged, population)
		}
	}
	united.UnobservedTotal = max(a.UnobservedTotal, b.UnobservedTotal, len(merged))
	if len(merged) > MaxUnobserved {
		merged = merged[:MaxUnobserved]
	}
	united.Unobserved = merged
	return united
}

// tallyBound is the largest total a count may answer: the history bounds one hop without a fact at MaxCount, and every other count, which reads the resources it reaches, at MaxTally.
func tallyBound(query *graphhistory.TallyQuery) int {
	if max(query.Up, query.Down) <= 1 && query.Attribute == "" {
		return MaxCount
	}
	return MaxTally
}

// walkedTo says whether a count of the walk of the query may hold resources that were reached in the direction.
func walkedTo(query *graphhistory.TallyQuery, direction graphhistory.TallyDirection) bool {
	return (direction == graphhistory.TallyDown && query.Down > 0) || (direction == graphhistory.TallyUp && query.Up > 0)
}

// holdsType says whether a population the caller may read holds resources of the type: a count of a type that none does counts what the caller may not read.
func (c *call) holdsType(kind string) bool {
	return slices.ContainsFunc(c.reach.Allow(), func(population graphhistory.Population) bool { return population.Type == kind })
}

// checkTally refuses the answer of the history to a count that holds what was not asked for or counts what the caller may not read: a total or a group over the bound, a group of a type that
// no population of the list holds, of a relationship or a far type that was not asked for, or of a direction that the walk did not take, a breakdown by a fact that was not asked for, and a total
// that was stopped without a word of the bound that did it.
func (c *call) checkTally(asked *graphhistory.TallyQuery, out *graphhistory.TallyResult) error {
	bound := tallyBound(asked)
	if err := checkBounds(max(len(out.ByRelationship), len(out.ByAttribute)), bound+1, out.Coverage, asked.Allow); err != nil {
		return err
	}
	if err := checkCount(out.Total, bound); err != nil {
		return err
	}
	stopped := out.Total.AtLeast
	for i := range out.ByRelationship {
		group := &out.ByRelationship[i]
		if err := checkCount(group.Count, bound); err != nil {
			return err
		}
		if _, valid := edgeSense(group.Sense); !valid || !walkedTo(asked, group.Direction) || !c.holdsType(group.Kind) ||
			(len(asked.Relationships) > 0 && !slices.Contains(asked.Relationships, group.Relationship)) ||
			(len(asked.Kinds) > 0 && !slices.Contains(asked.Kinds, group.Kind)) {
			return answeredWrongly("Graph history counted what was not asked for.")
		}
		stopped = stopped || group.Count.AtLeast
	}
	if asked.Attribute == "" && len(out.ByAttribute) > 0 {
		return answeredWrongly("Graph history counted by a fact that was not asked for.")
	}
	for i := range out.ByAttribute {
		if err := checkCount(out.ByAttribute[i].Count, bound); err != nil {
			return err
		}
		if len(out.ByAttribute[i].Value) > graphhistory.MaxAttributesBytes {
			return answeredWrongly("Graph history returned a value of a fact that is longer than a fact is.")
		}
		stopped = stopped || out.ByAttribute[i].Count.AtLeast
	}
	return checkStopped(stopped, out.Truncation)
}

// tallyCounts names what the history counted in the hub's terms. The answer was held to what was asked by checkTally.
func tallyCounts(out *graphhistory.TallyResult) Counts {
	total := countOf(out.Total)
	counts := Counts{Total: &total, ByRelationship: make([]RelationshipCount, len(out.ByRelationship)), ByAttribute: nil, Reason: ""}
	for i := range out.ByRelationship {
		group := &out.ByRelationship[i]
		sense, _ := edgeSense(group.Sense)
		counts.ByRelationship[i] = RelationshipCount{
			Relationship: group.Relationship, Sense: sense, Direction: CountDirection(group.Direction), Type: group.Kind, Count: countOf(group.Count),
		}
	}
	if len(out.ByAttribute) > 0 {
		counts.ByAttribute = make([]AttributeCount, len(out.ByAttribute))
		for i := range out.ByAttribute {
			counts.ByAttribute[i] = AttributeCount{Value: out.ByAttribute[i].Value, Count: countOf(out.ByAttribute[i].Count)}
		}
	}
	return counts
}

// firstHop counts one hop independently of the walk's limits, but at the walk's
// snapshot. A missing or unresolved root cannot acquire counts from a later object.
func (c *call) firstHop(ctx context.Context, request *NeighbourhoodRequest, out *graphhistory.NeighbourhoodResult, narrow bool) (Counts, bool, error) {
	if narrow {
		return Counts{Total: nil, ByRelationship: []RelationshipCount{}, ByAttribute: nil, Reason: CountNotCounted}, true, nil
	}
	var none Counts
	if len(out.Nodes) == 0 || out.Nodes[0].Unresolved {
		return none, false, nil
	}
	snapshot := graphhistory.Instant(settledOf(out.Settled))
	asked := graphhistory.TallyQuery{
		Root: c.root, At: earlierSnapshot(graphhistory.Instant(request.At), snapshot), Up: 1, Down: 1,
		Relationships: request.Relationships, Kinds: nil, Attribute: request.CountBy, Allow: c.reach.Allow(),
	}
	tallied, err := c.hub.reader.Tally(ctx, asked)
	if err == nil && snapshot == "" {
		// As for an unpinned linked root, check at the second read's snapshot.
		// An address-only request can still have read a named incarnation.
		root := *request.Target.Reference
		if out.Nodes[0].Incarnation != "" {
			root.Incarnation = &out.Nodes[0].Incarnation
		}
		err = c.hub.checkRoot(ctx, c.root, &root, asked.Allow, asked.At, tallied.Settled)
	}
	if errors.Is(err, graphhistory.ErrNotFound) {
		return none, false, nil
	}
	if err != nil {
		return Counts{}, false, c.words(ctx, err)
	}
	if err = c.checkTally(&asked, &tallied); err != nil {
		return Counts{}, false, err
	}
	out.Truncation = joinTruncation(out.Truncation, tallied.Truncation)
	out.Coverage = uniteCoverage(out.Coverage, tallied.Coverage)
	out.Settled = earliest(out.Settled, tallied.Settled)
	return tallyCounts(&tallied), true, nil
}
