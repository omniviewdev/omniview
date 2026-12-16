package graphquery

import (
	"cmp"
	"context"
	"fmt"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// filtered says whether a find names labels, a key or a name: the filters that need no type, and that the history reads across every environment the reach holds in one read.
func (r *FindRequest) filtered() bool {
	return len(r.Labels) > 0 || r.Key != nil || r.Name != ""
}

// seam is the key of a find in the history's terms.
func (k *FindKey) seam() graphhistory.Key {
	if k == nil {
		return graphhistory.Key{Kind: "", Value: "", Relationship: ""}
	}
	return graphhistory.Key{Kind: k.Kind, Value: k.Value, Relationship: k.Relationship}
}

// validateFindBy checks the filters of a find that names some: the labels, the key and the name, and that a scope is the scope of a type. A key is checked for its form alone.
func validateFindBy(request *FindRequest) error {
	if len(request.Labels) > MaxFindLabels {
		return Invalid(fmt.Sprintf("A find names at most %d labels.", MaxFindLabels))
	}
	for key, value := range request.Labels {
		if key == "" || !ValidText(key) || !graphhistory.ValidLabelValue(value) {
			return Invalid(fmt.Sprintf("A label is a key and a value of valid text of at most %d bytes.", MaxText))
		}
	}
	if !ValidText(request.Name) {
		return Invalid(fmt.Sprintf("A name is valid text of at most %d bytes.", MaxText))
	}
	if request.Key != nil {
		if err := request.Key.seam().Validate(); err != nil {
			return Invalid("A key is a kind and a value, and the relationship of a reference when it refers to the value.")
		}
	}
	if request.Type == "" && len(request.Scope) > 0 {
		return Invalid("A scope is the scope of a type: name the type.")
	}
	return nil
}

// bindBy adds what the cursors of a find that names filters are bound to: the filters as well as the type, the scope, the prefix and the instant, so that a cursor is the cursor of one
// request and no other. The labels are written in the order of their keys, whichever order they were named in.
func (r *FindRequest) bindBy(f *fields) *fields {
	f.text("find by").target(&r.Target).scope(r.Scope).text(r.Type, r.Prefix, r.Name, string(r.At)).flag(r.IncludeRemoved).flag(r.Key != nil)
	if r.Key != nil {
		f.text(r.Key.Kind, r.Key.Value, r.Key.Relationship)
	}
	keys := make([]string, 0, len(r.Labels))
	for key := range r.Labels {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	f.count(len(keys))
	for _, key := range keys {
		f.text(key, r.Labels[key])
	}
	return f
}

// environmentsOf lists the environments of the reach that hold the population a unit names, once each, in ascending order: the type, in the scope the unit names or in every scope.
func (c *call) environmentsOf(unit graphhistory.Unit) []graphhistory.Environment {
	return environmentsWhere(c.reach.Allow(), func(population graphhistory.Population) bool {
		return population.Type == unit.Type && (unit.Scope == "" || unit.Within(population.Environment, c.reach.Allow()))
	})
}

// findBy answers a find that names labels, a key or a name. The history reads every environment the reach holds in one read, in order of environment, type, scope and name, so that
// a page goes on where the one before it ended and its cursor is the history's own, sealed for the caller and the request. What the caller may not read is not found, and not said
// to exist: the history is asked for the reach and is held to it, and a type or a scope that the caller may read none of is answered as one that was never recorded. The answer is held to what
// was asked: a resource of another type or scope, or that does not have the name, or whose name does not begin with the prefix, or a removal that does not fit the request, fails the whole call.
func (h *Hub) findBy(ctx context.Context, principal invocation.Principal, request FindRequest, unit graphhistory.Unit, opts []Option) (Matches, error) {
	c, cursor, err := h.openPage(ctx, OperationFind, principal, request.Target, request.Cursor, request.bindBy, opts)
	if err != nil {
		return Matches{}, err
	}
	if request.Type != "" && len(c.environmentsOf(unit)) == 0 {
		return Matches{}, c.words(ctx, graphhistory.ErrNotFound)
	}
	asked := graphhistory.FindQuery{
		Environment: "", Type: unit.Type, Scope: unit.Scope, Prefix: request.Prefix, Name: request.Name, Labels: request.Labels, Key: request.Key.seam(), At: graphhistory.Instant(request.At),
		Attributes: nil, Limit: cmp.Or(request.Limit, graphhistory.DefaultFindResults), Cursor: cursor, Allow: c.reach.Allow(), IncludeRemoved: request.IncludeRemoved,
	}
	out, err := h.reader.Find(ctx, asked)
	if err != nil {
		return Matches{}, c.words(ctx, err)
	}
	if err = checkBounds(len(out.Matches), asked.Limit, out.Coverage, c.reach.Allow()); err != nil {
		return Matches{}, err
	}
	if out.Next != "" && out.Next == cursor {
		return Matches{}, answeredWrongly("Graph history returned the cursor it was asked from.")
	}
	if err = checkFound(out.Matches, &asked); err != nil {
		return Matches{}, err
	}
	next, err := c.sealed(out.Next)
	if err != nil {
		return Matches{}, err
	}
	return c.matchesOf(ctx, out.Matches, next, &trust{coverage: out.Coverage, truncation: out.Truncation, settled: out.Settled, reads: 1})
}
