package graphhistorytest

import (
	"context"
	"math"
	"slices"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

func boundedCount(n, bound int) graphhistory.Count {
	return graphhistory.Count{N: min(n, bound), AtLeast: n > bound}
}

// A scan belongs to a read, not a population or root. Reaching zero is not itself a cut:
// the last step might have finished the read. A further step, or an unstarted count, is a cut.
type countScan struct {
	left int
	cut  bool
}

func (r *Reference) scan(unbounded mutation) countScan {
	left := graphhistory.MaxCountScan
	if r.is(unbounded) {
		left = math.MaxInt
	}
	return countScan{left: left, cut: false}
}

func (s *countScan) take() bool {
	if s.left == 0 {
		s.cut = true
		return false
	}
	s.left--
	return true
}

func (r *Reference) countedCoverageLocked(allow, depends []graphhistory.Population, at int64) graphhistory.Coverage {
	start := r.startOfLocked(depends)
	when := judged{first: at, after: r.past(at), named: !r.is(mutCountNoLeadingStart), now: at == 0}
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
	rows, causes, err := r.countRowsLocked(ctx, allow, at)
	if err != nil {
		return graphhistory.CountResult{}, err
	}
	depends := allow
	if r.is(mutCountRecordedOnly) {
		depends = slices.DeleteFunc(slices.Clone(allow), func(p graphhistory.Population) bool { return len(r.runsLocked(p)) == 0 })
	}
	return graphhistory.CountResult{
		Populations: rows, Coverage: r.countedCoverageLocked(allow, depends, at), Truncation: causes.truncation(), Settled: settled,
	}, nil
}

func (r *Reference) countRowsLocked(ctx context.Context, allow []graphhistory.Population, at int64) ([]graphhistory.PopulationCount, causeSet, error) {
	rows := make([]graphhistory.PopulationCount, 0, len(allow))
	seen := make(map[graphhistory.Population]bool, len(allow))
	scan := r.scan(mutCountUnboundedScan)
	var causes causeSet
	for _, population := range allow {
		if seen[population] && !r.is(mutCountRepeated) {
			continue
		}
		seen[population] = true
		count, err := r.populationCountLocked(ctx, population, at, &scan)
		if err != nil {
			return nil, 0, err
		}
		if count.AtLeast {
			causes |= causeScan
		}
		if count.N != 0 || count.AtLeast && !r.is(mutCountDropsUnknown) || r.is(mutCountZeros) {
			rows = append(rows, graphhistory.PopulationCount{Population: population, Count: count})
		}
	}
	if r.is(mutCountSorted) {
		slices.SortFunc(rows, func(a, b graphhistory.PopulationCount) int { return comparePopulations(a.Population, b.Population) })
	}
	return rows, causes, nil
}

// Select the requested scope before spending a step. The state at the instant is a test of each
// candidate, not a way of turning a scan of an arbitrarily large dead population into zero work.
func (r *Reference) populationCountLocked(ctx context.Context, p graphhistory.Population, at int64, scan *countScan) (graphhistory.Count, error) {
	if scan.left == 0 {
		return graphhistory.Count{N: 0, AtLeast: !r.is(mutCountUnstartedZero)}, nil
	}
	index := r.graph.types[typeKey{environment: p.Environment, typ: p.Type}]
	if index == nil || at != 0 && at < r.graph.environments[p.Environment].start {
		return graphhistory.Count{N: 0, AtLeast: false}, nil
	}
	if r.is(mutCountIgnoresScope) {
		p.Scope = ""
	}
	n := 0
	for _, res := range r.populationResources(index, p.Scope) {
		if r.is(mutCountFreeDead) && at == 0 && res.live() == nil {
			continue
		}
		if !scan.take() {
			break
		}
		if err := ctx.Err(); err != nil {
			return graphhistory.Count{}, err
		}
		if res.at(at) == nil {
			continue
		}
		n++
		if n > graphhistory.MaxCount {
			break
		}
	}
	count := boundedCount(n, graphhistory.MaxCount)
	count.AtLeast = count.AtLeast || scan.cut || r.is(mutCountEarly) && n >= graphhistory.MaxCount
	if r.is(mutCountAlwaysExact) {
		count.AtLeast = false
	}
	return count, nil
}

func (r *Reference) populationResources(index *typeIndex, scope string) []*resource {
	resources := index.inScope(scope)
	if r.is(mutCountOneScopePage) && scope == "" {
		return resources[:min(len(resources), fanoutPage)]
	}
	return resources
}

// Both ends are index lookups: neither a hidden prefix nor a hidden suffix spends a step.
func (t *typeIndex) inScope(scope string) []*resource {
	resources := t.inOrder()
	if scope == "" {
		return resources
	}
	first, _ := slices.BinarySearchFunc(resources, scope, func(res *resource, key string) int {
		return strings.Compare(res.ref.Scope, key)
	})
	after, _ := slices.BinarySearchFunc(resources[first:], scope, func(res *resource, key string) int {
		if res.ref.Scope <= key {
			return -1
		}
		return 1
	})
	return resources[first : first+after]
}
