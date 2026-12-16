package graphhistorytest

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

// Redact removes the details of the versions of a population that began before an instant, in bounded steps, as [graphhistory.Maintenance.Redact] says: the labels, the keys of the withheld labels and the
// attributes of each version, and the attributes of each edge that its resources held from before the instant, which are details of their holder. Every version and every edge stays with its interval, and edges that differed in their
// attributes alone are not merged.
func (r *Reference) Redact(ctx context.Context, request graphhistory.RedactRequest) (graphhistory.RedactResult, error) {
	var none graphhistory.RedactResult
	if err := request.Validate(); err != nil {
		return none, err
	}
	if err := ctx.Err(); err != nil {
		return none, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed || r.closing {
		return none, graphhistory.ErrClosed
	}
	if r.graph.environments[request.Population.Environment] == nil {
		return none, graphhistory.ErrNotFound
	}
	var before int64
	if request.Before == "" {
		before = r.tickLocked()
	} else {
		before, _ = request.Before.Micros()
		if before > r.now {
			return none, fmt.Errorf("%w: a removal of details vouches for instants that have passed", graphhistory.ErrInvalid)
		}
	}
	limit := request.MaxVersions
	if limit == 0 {
		limit = graphhistory.DefaultRedactVersions
	}
	return r.graph.redact(request.Population, before, min(limit, graphhistory.MaxRedactVersions)), nil
}

func (g *graph) redact(population graphhistory.Population, before int64, limit int) graphhistory.RedactResult {
	result := graphhistory.RedactResult{Removed: 0, Edges: 0, More: false, Before: instant(before)}
	index := g.types[typeKey{environment: population.Environment, typ: population.Type}]
	if index == nil {
		return result
	}
	start := g.environments[population.Environment].start
	for _, res := range index.inOrder() {
		if population.Scope != "" && res.ref.Scope != population.Scope {
			continue
		}
		for _, v := range res.versions {
			if !v.hasDetailsBefore(start, before) {
				continue
			}
			if limit == 0 {
				result.More = true
				return result
			}
			v.labels, v.withheld, v.attributes = nil, nil, nil
			result.Removed++
			limit--
		}
		if set := g.out[res.ref]; set != nil && !g.is(mutRedactKeepsEdgeAttributes) {
			remaining, more := g.redactEdges(set, before, limit)
			result.Edges += limit - remaining
			limit, result.More = remaining, more
			if result.More {
				break
			}
		}
	}
	return result
}

func (v *version) hasDetailsBefore(start, before int64) bool {
	return v.from < before && (v.to == 0 || v.to > start) && (len(v.labels) != 0 || len(v.withheld) != 0 || len(v.attributes) != 0)
}

// redactEdges charges an edge against the step's work, not its version count.
// Preserve a private index entry for every live twin, including its original
// origin, so a subsequent declaration can retain or end each interval.
func (g *graph) redactEdges(set *edgeSet, before int64, limit int) (int, bool) {
	var changed map[graphhistory.Ref]struct{}
	more := false
	for _, held := range set.all {
		if held.from >= before || len(held.attributes) == 0 {
			continue
		}
		if limit == 0 {
			more = true
			break
		}
		if held.to == 0 {
			key := g.keyOf(&graphhistory.Edge{Relationship: held.relationship, Label: held.label, Target: held.target, Sense: held.sense, Origin: held.origin, Attributes: held.attributes})
			delete(set.live, key)
			key.attributes, key.redacted = "", held.serial
			set.live[key] = held
		}
		// Even a closed interval can tie a still-open bare edge after erasure.
		set.redactedThrough = max(set.redactedThrough, held.from)
		held.attributes = nil
		limit--
		if changed == nil {
			changed = make(map[graphhistory.Ref]struct{})
		}
		changed[held.target] = struct{}{}
	}
	g.orderRedacted(set, changed)
	return limit, more
}

// Redaction changes the attribute tie. If one of the resulting twins closes
// later than another, To changes the tie again, in both directions.
func (g *graph) orderRedacted(set *edgeSet, changed map[graphhistory.Ref]struct{}) {
	if changed == nil {
		return
	}
	slices.SortFunc(set.all, compareOutgoing)
	for target := range changed {
		slices.SortFunc(g.in[target], compareIncoming)
	}
}

// lenientEdgeAttributes reports whether attributes are an object of valid names within the bounds of an edge, whatever its facts are made of: what a reference that is broken to take any value for a fact holds
// the facts of an edge to.
func lenientEdgeAttributes(attributes json.RawMessage) bool {
	if len(attributes) == 0 || len(attributes) > graphhistory.MaxEdgeAttributesBytes {
		return false
	}
	var facts map[string]json.RawMessage
	if json.Unmarshal(attributes, &facts) != nil || len(facts) == 0 || len(facts) > graphhistory.MaxEdgeAttributeFacts {
		return false
	}
	names := make([]string, 0, len(facts))
	for name := range facts {
		names = append(names, name)
	}
	return graphhistory.ValidateAttributeNames(names) == nil
}
