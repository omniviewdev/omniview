package graphhistorytest

import (
	"context"
	"maps"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

func (r *Reference) Catalog(ctx context.Context, query graphhistory.CatalogQuery) (graphhistory.CatalogResult, error) {
	if err := graphhistory.ValidateAllow(query.Allow); err != nil {
		return emptyCatalog("", emptyCoverage(0, false)), err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	settled, allow, err := r.readLocked(ctx, query.Allow)
	if err != nil {
		return emptyCatalog("", emptyCoverage(0, false)), err
	}
	if r.is(mutLeakCatalog) {
		allow = r.everythingLocked()
	}
	if r.is(mutSettledLagsInCatalog) {
		settled = behind(settled)
	}
	types, keys, holding := r.countResourcesLocked(allow)
	relationships := r.countRelationshipsLocked(allow)
	typeEntries, typesCut := catalogEntries(types)
	relationshipEntries, relationshipsCut := catalogEntries(relationships)
	keyEntries, keysCut := catalogEntries(keys)
	if r.is(mutCatalogRepeatsEntries) {
		typeEntries, relationshipEntries, keyEntries = slices.Concat(typeEntries, typeEntries), slices.Concat(relationshipEntries, relationshipEntries), slices.Concat(keyEntries, keyEntries)
	}
	var causes causeSet
	if typesCut || relationshipsCut || keysCut {
		causes = causeRows
	}
	depends, start := r.catalogPopulationsLocked(allow, holding)
	return graphhistory.CatalogResult{
		Types: typeEntries, Relationships: relationshipEntries, LabelKeys: keyEntries,
		Coverage:   r.coverageLocked(allow, depends, judged{first: 0, after: 0, named: false, now: true}, start, false),
		Truncation: causes.truncation(), Settled: settled,
	}, nil
}

func emptyCatalog(settled graphhistory.Instant, coverage graphhistory.Coverage) graphhistory.CatalogResult {
	return graphhistory.CatalogResult{
		Types: []graphhistory.CatalogEntry{}, Relationships: []graphhistory.CatalogEntry{}, LabelKeys: []graphhistory.CatalogEntry{},
		Coverage: coverage, Truncation: graphhistory.Cut(), Settled: settled,
	}
}

// everythingLocked is an allow list that holds every population the reference knows, which a reference that is broken to ignore the list
// reads with.
func (r *Reference) everythingLocked() []graphhistory.Population {
	return slices.Collect(maps.Keys(r.graph.populations))
}

// countResourcesLocked counts the resources that the allowed populations hold now, by type and by label key, and lists the populations
// that hold one. A reference that is broken to count the resources that were removed counts them too.
func (r *Reference) countResourcesLocked(allow []graphhistory.Population) (map[string]int, map[string]int, map[graphhistory.Population]struct{}) {
	types, keys := make(map[string]int), make(map[string]int)
	holding := make(map[graphhistory.Population]struct{})
	for ref, res := range r.graph.resources {
		v := res.live()
		if v == nil && r.is(mutCatalogCountsRemoved) && len(res.versions) > 0 {
			v = res.versions[len(res.versions)-1]
		}
		if v == nil || !admits(allow, ref) {
			continue
		}
		types[ref.Type]++
		holding[r.dependsLocked(allow, ref)] = struct{}{}
		for key := range v.labels {
			keys[key]++
		}
		for _, key := range v.withheld {
			keys[key]++
		}
	}
	return types, keys, holding
}

// countRelationshipsLocked counts the relationships that are current, by name, when both of their ends are among the allowed populations.
func (r *Reference) countRelationshipsLocked(allow []graphhistory.Population) map[string]int {
	counts := make(map[string]int)
	for holder, set := range r.graph.out {
		if !admits(allow, holder) {
			continue
		}
		for _, e := range set.live {
			if admits(allow, e.target) {
				counts[e.relationship]++
			}
		}
	}
	return counts
}

// catalogEntries returns the counts as entries in order of name, at most as many as the seam allows, and says when it left some out.
func catalogEntries(counts map[string]int) ([]graphhistory.CatalogEntry, bool) {
	names := slices.Sorted(maps.Keys(counts))
	cut := len(names) > graphhistory.MaxCatalogEntries
	names = names[:min(len(names), graphhistory.MaxCatalogEntries)]
	entries := make([]graphhistory.CatalogEntry, len(names))
	for i, name := range names {
		entries[i] = graphhistory.CatalogEntry{Name: name, Count: counts[name]}
	}
	return entries, cut
}

// catalogPopulationsLocked lists the allowed populations that a catalog depends on, those that hold a resource now or are observed now,
// and the start of the history of the environments they belong to.
func (r *Reference) catalogPopulationsLocked(allow []graphhistory.Population, holding map[graphhistory.Population]struct{}) ([]graphhistory.Population, int64) {
	depends := slices.Collect(maps.Keys(holding))
	for id, known := range r.graph.populations {
		if _, listed := holding[id]; !listed && known.observed() && covered(allow, id) {
			depends = append(depends, id)
		}
	}
	var start int64
	for _, id := range depends {
		start = max(start, r.graph.environments[id.Environment].start)
	}
	return depends, start
}
