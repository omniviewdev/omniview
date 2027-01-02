package signals

import (
	"context"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

// ConnectionCatalog lists, for each signal of a connection, the claims that can be read on any of its subjects: the connection itself and each kind of resource that a descriptor applies to. A person chooses a source for a signal of a whole
// connection, so the claims are not those of one subject. They come from what [Hub.Catalog] reads (descriptors, bindings and preferences) under the same rules: who is refused is neither asked, listed nor counted. Signals that nothing can read are
// not listed. rules and current have the meaning of [QueryRequest.Rules] and [QueryRequest.Current].
func (h *Hub) ConnectionCatalog(
	ctx context.Context, caller invocation.Principal, connection access.Key, rules func(access.Key) bool, current func() error,
) (Catalog, error) {
	ctx, end := startOp(ctx, "signals.catalog")
	subject := signals.QuerySubject{PluginID: connection.Plugin, Subject: resourcev2.Subject{Route: resourcev2.AccessRoute{Connection: connection.Connection}, Reference: nil, Part: nil}}
	r, err := h.authorize(ctx, caller, []signals.QuerySubject{subject}, 0, rules)
	defer end(&err)
	if err != nil {
		return Catalog{}, err
	}
	defer h.release(r)
	r.every = true
	if err = h.discover(r); err != nil {
		return Catalog{}, err
	}
	if err = h.admitted(r, current); err != nil {
		return Catalog{}, err
	}
	out, err := h.connectionCatalogFor(r, subject)
	if err == nil {
		err = h.current(r)
	}
	if err != nil {
		return Catalog{}, err
	}
	return out, nil
}

// connectionCatalogFor is [Hub.catalogFor] over every subject of a connection.
func (h *Hub) connectionCatalogFor(r *reader, alone signals.QuerySubject) (Catalog, error) {
	owner := ownerOf(alone)
	var out Catalog
	out.Failures = r.failuresOf(owner)
	out.Fills = r.recipeKinds(owner)
	subjects := r.subjectsOf(alone)
	for allowed := h.permissions(r); ; {
		if !allowed[owner] {
			return Catalog{}, denied()
		}
		out.Descriptors = r.choicesOfEvery(owner, subjects, allowed)
		revoked := false
		for key, still := range h.permissions(r) {
			if allowed[key] && !still {
				allowed[key], revoked = false, true
			}
		}
		if !revoked {
			out.Failures = slices.Clip(slices.DeleteFunc(out.Failures, func(f CatalogFailure) bool { return !allowed[f.Provider] }))
			return out, nil
		}
	}
}

// subjectsOf are one subject of each kind that the catalogs of the route name, after the connection itself. A type that ends in a wildcard stands for itself: what matches it is what matches the types under it.
func (r *reader) subjectsOf(alone signals.QuerySubject) []signals.QuerySubject {
	owner := ownerOf(alone)
	var targets []signals.Target
	for _, key := range r.routes[owner].sources {
		descriptors := r.catalogs[key].catalog.Descriptors
		for i := range descriptors {
			targets = append(targets, descriptors[i].Applies.Targets...)
		}
	}
	targets = append(targets, r.lentTargets(owner)...)
	out := []signals.QuerySubject{alone}
	seen := make(map[signals.Target]bool)
	for _, target := range targets {
		if seen[target] {
			continue
		}
		seen[target] = true
		of := alone
		of.Subject.Reference = &resourcev2.ResourceReference{
			Address:     resourcev2.ResourceAddress{Provider: target.Provider, Authority: "", Type: target.Type, Scope: nil, ID: ""},
			Incarnation: nil,
		}
		out = append(out, of)
	}
	return out
}

// choicesOfEvery makes one choice for each signal among the readable claims of every subject, each source once.
func (r *reader) choicesOfEvery(owner access.Key, subjects []signals.QuerySubject, allowed map[access.Key]bool) []Choice {
	type from struct {
		provider   access.Key
		datasource string
	}
	// lent are the signals that only another plugin defines, which come after the connection's own.
	var order, lent []string
	options := make(map[string][]candidate)
	seen := make(map[string]map[from]bool)
	for _, subject := range subjects {
		of := r.publishedFor(subject)
		for _, id := range of.order {
			for _, option := range append(slices.Clone(of.claims[id]), r.recipeClaims(owner, subject, id)...) {
				source := from{option.provider.key, option.desc.Source.DatasourceUID}
				if !allowed[source.provider] || !option.readable() || seen[id][source] {
					continue
				}
				if seen[id] == nil {
					seen[id] = make(map[from]bool)
					if option.by == "" {
						order = append(order, id)
					} else {
						lent = append(lent, id)
					}
				}
				seen[id][source] = true
				options[id] = append(options[id], option)
			}
		}
	}
	order = append(order, lent[:min(len(lent), max(0, signals.MaxDescriptors-len(order)))]...)
	out := make([]Choice, 0, len(order))
	for _, id := range order {
		best := choose(r.preferences, owner, id, options[id])
		others, cut := alternatives(options[id], best)
		out = append(out, Choice{Selected: options[id][best].claim(), Alternatives: others, Cut: cut})
	}
	return slices.Clip(out)
}

// recipeKinds are the kinds, each once and in order, that the recipes of the owner's catalog would read from a further source.
func (r *reader) recipeKinds(owner access.Key) []signals.Kind {
	own := r.catalogs[owner]
	if own == nil {
		return nil
	}
	var out []signals.Kind
	for _, descriptors := range own.recipes {
		for _, desc := range descriptors {
			if !slices.Contains(out, desc.Kind) {
				out = append(out, desc.Kind)
			}
		}
	}
	slices.Sort(out)
	return out
}
