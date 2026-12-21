package graphquery

import (
	"cmp"
	"context"
	"fmt"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/plugin-sdk/pkg/link"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// KeyPolicy gives a find the same kind table and storage policy the host writes with.
type KeyPolicy interface {
	// DeclaredKind looks up a non-core kind in the catalogs this call may read.
	DeclaredKind(allowed []access.Key, name string) (link.Kind, bool)
	// Sensitive includes kinds the host lists in addition to the SDK's sensitive kinds.
	Sensitive(kind string) bool
	// Hash returns the stored form of a normalized sensitive value, or false when the host cannot hash now.
	Hash(ctx context.Context, kind, value string) (string, bool)
}

// filtered says whether a find names labels, a key, an identifier or a name: the filters that need no type, and that the history reads across every environment the reach holds in one read.
func (r *FindRequest) filtered() bool {
	return len(r.Labels) > 0 || r.Key != nil || r.Identifier != "" || r.Name != ""
}

// findKey resolves the kind only after admission. A sensitive value never enters the query, even when the key store is locked.
func (c *call) findKey(ctx context.Context, key *FindKey) (graphhistory.Key, error) {
	var none graphhistory.Key
	if key == nil {
		return none, nil
	}
	kind, known := link.Core().Lookup(key.Kind)
	if !known && c.hub.keys != nil {
		kind, known = c.hub.keys.DeclaredKind(c.readableCatalogs(), key.Kind)
	}
	if !known {
		return none, Invalid("The key kind is not known.")
	}
	value, ok := kind.Normalize(key.Value)
	if !ok {
		return none, Invalid("The value is not valid for this key kind.")
	}
	return c.storedKey(ctx, kind, value, key.Relationship)
}

// storedKey is a normalized value as the history holds it: a value of a kind that the host stores as a hash is hashed, and a host that cannot hash now never sends the plain value instead.
func (c *call) storedKey(ctx context.Context, kind link.Kind, value, relationship string) (graphhistory.Key, error) {
	policy := c.hub.keys
	if kind.Sensitive || (policy != nil && policy.Sensitive(kind.Name)) {
		var hashed bool
		if policy != nil {
			value, hashed = policy.Hash(ctx, kind.Name, value)
		}
		if !hashed {
			return graphhistory.Key{Kind: "", Value: "", Relationship: ""}, resourcev2.NewError("UNAVAILABLE", "The host cannot search for a sensitive key right now.")
		}
	}
	return graphhistory.Key{Kind: kind.Name, Value: value, Relationship: relationship}, nil
}

// validateFindBy checks the filters of a find before admission. The kind and its value are resolved against the caller's catalogs by findKey.
func validateFindBy(request *FindRequest) error {
	if request.Identifier != "" && (request.Name != "" || len(request.Labels) != 0) {
		return Invalid("An identifier cannot be combined with a name or labels.")
	}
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
		if err := graphhistory.Key(*request.Key).Validate(); err != nil {
			return Invalid("A key is a kind and a value, and the relationship of a reference when it refers to the value.")
		}
	}
	if request.Identifier != "" && (request.Key != nil || request.Cursor != "" || !ValidText(request.Identifier)) {
		return Invalid(fmt.Sprintf("An identifier is valid text of at most %d bytes, is not combined with a key, and is found in one page that has no cursor.", MaxText))
	}
	if request.Type == "" && len(request.Scope) > 0 {
		return Invalid("A scope is the scope of a type: name the type.")
	}
	return nil
}

// bindBy adds what the cursors of a find that names filters are bound to: the filters as well as the type, the scope, the prefix and the instant, so that a cursor is the cursor of one
// request and no other. The labels are written in the order of their keys, whichever order they were named in.
func (r *FindRequest) bindBy(f *fields) *fields {
	r.bindFind(f.text("find by")).text(r.Name, r.Identifier).flag(r.Key != nil)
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
func (c *call) findBy(ctx context.Context, request FindRequest, unit graphhistory.Unit, cursor string) (Matches, error) {
	if request.Identifier != "" {
		return c.findIdentifier(ctx, request, unit)
	}
	if request.Type != "" && len(c.environmentsOf(unit)) == 0 {
		return Matches{}, c.words(ctx, graphhistory.ErrNotFound)
	}
	key, err := c.findKey(ctx, request.Key)
	if err != nil {
		return Matches{}, err
	}
	asked := graphhistory.FindQuery{
		Environment: "", Type: unit.Type, Scope: unit.Scope, Prefix: request.Prefix, Name: request.Name, Labels: request.Labels, Key: key, At: graphhistory.Instant(request.At),
		Attributes: request.Attributes, Limit: cmp.Or(request.Limit, graphhistory.DefaultFindResults), Cursor: cursor, Allow: c.reach.Allow(), IncludeRemoved: request.IncludeRemoved,
	}
	out, err := c.findPage(ctx, &asked)
	if err != nil {
		return Matches{}, err
	}
	next, err := c.sealed(out.Next)
	if err != nil {
		return Matches{}, err
	}
	return c.matchesOf(ctx, out.Matches, next, &trust{coverage: out.Coverage, truncation: out.Truncation, settled: out.Settled, reads: 1})
}

func (c *call) findPage(ctx context.Context, asked *graphhistory.FindQuery) (graphhistory.FindResult, error) {
	out, err := c.hub.reader.Find(ctx, *asked)
	if err != nil {
		return out, c.words(ctx, err)
	}
	if err = checkBounds(len(out.Matches), asked.Limit, out.Coverage, asked.Allow); err != nil {
		return out, err
	}
	if out.Next != "" && out.Next == asked.Cursor {
		return out, answeredWrongly("Graph history returned the cursor it was asked from.")
	}
	return out, checkFound(out.Matches, asked)
}
