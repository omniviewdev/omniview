package graphhistorytest

import (
	"context"
	"slices"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

func boundedCount(n, bound int) graphhistory.Count {
	return graphhistory.Count{N: min(n, bound), AtLeast: n > bound}
}

// countedCoverageLocked judges the recorded populations the list admits, including those that supplied no rows.
// In particular, a listing across all scopes can supply coverage for just one admitted scope.
func (r *Reference) countedCoverageLocked(allow []graphhistory.Population, at int64) graphhistory.Coverage {
	var depends []graphhistory.Population
	for id := range r.graph.populations {
		depends = append(depends, r.listedPopulationsLocked(allow, "", id)...)
	}
	start := r.startOfLocked(depends)
	when := judged{first: at, after: r.past(at), named: true, now: at == 0}
	return r.coverageLocked(allow, depends, when, start, at != 0 && at < start)
}

func (r *Reference) Count(ctx context.Context, query graphhistory.CountQuery) (graphhistory.CountResult, error) {
	if r.is(mutCountNow) {
		query.At = ""
	}
	if err := query.Validate(); err != nil {
		return graphhistory.CountResult{}, err
	}
	at, _ := query.At.Micros()
	r.mu.Lock()
	defer r.mu.Unlock()
	settled, allow, err := r.readLocked(ctx, query.Allow)
	if err != nil {
		return graphhistory.CountResult{}, err
	}
	if r.is(mutLeakCount) {
		allow = r.everythingLocked()
	}
	rows := make([]graphhistory.PopulationCount, 0, len(allow))
	seen := make(map[graphhistory.Population]bool, len(allow))
	var causes causeSet
	for _, population := range allow {
		if seen[population] {
			continue
		}
		seen[population] = true
		count, countErr := r.populationCountLocked(ctx, population, at)
		if countErr != nil {
			return graphhistory.CountResult{}, countErr
		}
		if count.AtLeast {
			causes |= causeScan
		}
		if count.N != 0 || r.is(mutCountZeros) {
			rows = append(rows, graphhistory.PopulationCount{Population: population, Count: count})
		}
	}
	return graphhistory.CountResult{
		Populations: rows, Coverage: r.countedCoverageLocked(allow, at), Truncation: causes.truncation(), Settled: settled,
	}, nil
}

// populationCountLocked selects the type and scope before consulting any version. Look one match
// beyond the bound: the count at the bound itself is still exact.
func (r *Reference) populationCountLocked(ctx context.Context, p graphhistory.Population, at int64) (graphhistory.Count, error) {
	index := r.graph.types[typeKey{environment: p.Environment, typ: p.Type}]
	if index == nil || at != 0 && at < r.graph.environments[p.Environment].start {
		return graphhistory.Count{N: 0, AtLeast: false}, nil
	}
	if r.is(mutCountIgnoresScope) {
		p.Scope = ""
	}
	resources := index.resources
	if p.Scope != "" {
		resources = index.inOrder()
		first, _ := slices.BinarySearchFunc(resources, p.Scope, func(res *resource, scope string) int {
			return strings.Compare(res.ref.Scope, scope)
		})
		resources = resources[first:]
	}
	n := 0
	for _, res := range resources {
		if p.Scope != "" && res.ref.Scope != p.Scope {
			break
		}
		if err := ctx.Err(); err != nil {
			return graphhistory.Count{}, err
		}
		if res.at(at) != nil {
			n++
			if n > graphhistory.MaxCount {
				break
			}
		}
	}
	count := boundedCount(n, graphhistory.MaxCount)
	if r.is(mutCountAlwaysExact) {
		count.AtLeast = false
	}
	return count, nil
}

// countedWalk reuses the neighbourhood's edge selection and ordering, not its answer limits.
// A resource contributes once, but must be expanded in each direction that reached it: a walk
// never turns around. Each level visits down first, so the first discovery is the nearer one.
type countedWalk struct {
	spec  walkSpec
	kinds []string
	bound int
}

func countWalk(root graphhistory.Ref, allow []graphhistory.Population, at int64, up, down int, relationships, kinds []string) countedWalk {
	var spec walkSpec
	spec.root, spec.allow, spec.at = root, allow, at
	spec.up, spec.down, spec.relationships = up, down, relationships
	return countedWalk{spec: spec, kinds: kinds, bound: graphhistory.MaxCount}
}

type countFront struct {
	sign, depth int
	refs        []graphhistory.Ref
}

func (r *Reference) walkCountedLocked(ctx context.Context, walk *countedWalk, visit func(step, int)) (graphhistory.Count, error) {
	spec := &walk.spec
	root := []graphhistory.Ref{spec.root}
	down := countFront{sign: 1, depth: spec.down, refs: root}
	up := countFront{sign: -1, depth: spec.up, refs: root}
	seen := make(map[graphhistory.Ref]int)
	for level := 1; level <= max(spec.up, spec.down); level++ {
		for _, front := range [...]*countFront{&down, &up} {
			if level > front.depth {
				continue
			}
			if err := r.countLevelLocked(ctx, walk, front, level, seen, visit); err != nil {
				return graphhistory.Count{}, err
			}
			if len(seen) > walk.bound {
				return boundedCount(len(seen), walk.bound), nil
			}
		}
	}
	return boundedCount(len(seen), walk.bound), nil
}

func (r *Reference) countLevelLocked(ctx context.Context, walk *countedWalk, front *countFront, level int, seen map[graphhistory.Ref]int, visit func(step, int)) error {
	var next []graphhistory.Ref
	for _, here := range front.refs {
		if err := ctx.Err(); err != nil {
			return err
		}
		for _, taken := range r.stepsLocked(&walk.spec, here, front.sign) {
			first, follow := walk.reach(taken.far, front.sign, seen)
			if !follow {
				continue
			}
			if len(seen) > walk.bound {
				return nil
			}
			if first {
				visit(taken, front.sign*level)
			}
			if level < front.depth {
				next = append(next, taken.far)
			}
		}
	}
	front.refs = next
	return nil
}

// reach says whether to count the far end and whether to expand it in this direction.
// Keep the sign of the first visit, or zero once both directions have reached it.
func (w *countedWalk) reach(far graphhistory.Ref, sign int, seen map[graphhistory.Ref]int) (bool, bool) {
	if far == w.spec.root || len(w.kinds) != 0 && !slices.Contains(w.kinds, far.Type) {
		return false, false
	}
	prior, known := seen[far]
	if known && prior != -sign {
		return false, false
	}
	seen[far] = prior + sign
	return !known, true
}
