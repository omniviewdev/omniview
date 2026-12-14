package graphhistorytest

import (
	"context"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

// coverageRequest is what a read of coverage asks, held to the bounds of the seam.
type coverageRequest struct {
	environment graphhistory.Environment
	units       []graphhistory.Unit
	typ         string
	from, to    int64
	allow       []graphhistory.Population
}

func checkCoverage(q *graphhistory.CoverageQuery) (coverageRequest, error) {
	var request coverageRequest
	if q.Environment == "" || !graphhistory.ValidText(string(q.Environment)) || !graphhistory.ValidText(q.Type) {
		return request, invalid("a coverage read names an environment and a type that is valid text")
	}
	if err := graphhistory.ValidateUnits(q.Units); err != nil {
		return request, err
	}
	if len(q.Units) > 0 && q.Type != "" {
		return request, invalid("a coverage read names units or a type, and not both")
	}
	if err := graphhistory.ValidateAllow(q.Allow); err != nil {
		return request, err
	}
	from, to, err := window(q.From, q.To)
	return coverageRequest{environment: q.Environment, units: q.Units, typ: q.Type, from: from, to: to, allow: q.Allow}, err
}

func emptyCoverageResult(settled graphhistory.Instant, coverage graphhistory.Coverage) graphhistory.CoverageResult {
	return graphhistory.CoverageResult{
		Populations: []graphhistory.PopulationCoverage{}, Coverage: coverage, Truncation: graphhistory.Cut(), Settled: settled,
	}
}

func (r *Reference) Coverage(ctx context.Context, query graphhistory.CoverageQuery) (graphhistory.CoverageResult, error) {
	request, err := checkCoverage(&query)
	if err != nil {
		return emptyCoverageResult("", emptyCoverage(0, false)), err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	settled, allow, err := r.readLocked(ctx, query.Allow)
	if err != nil {
		return emptyCoverageResult("", emptyCoverage(0, false)), err
	}
	request.allow = allow
	environment := r.graph.environments[query.Environment]
	if environment == nil || (!r.is(mutLeakCoverage) && !readsCoverage(&request)) {
		return emptyCoverageResult("", emptyCoverage(0, false)), graphhistory.ErrNotFound
	}
	start := environment.start
	if request.to != 0 && request.to <= start {
		return emptyCoverageResult(settled, emptyCoverage(start, true)), nil
	}
	end := request.to
	if end == 0 {
		end = r.now + 1
	}
	return r.windowCoverageLocked(&request, settled, start, max(request.from, start), end), nil
}

// windowCoverageLocked is the coverage of the populations that a read names, or discovers, in the window from lower up to end.
func (r *Reference) windowCoverageLocked(request *coverageRequest, settled graphhistory.Instant, start, lower, end int64) graphhistory.CoverageResult {
	var ids []graphhistory.Population
	if len(request.units) > 0 {
		ids = named(request.environment, request.units)
	} else {
		ids = r.discoverLocked(request)
	}
	result := emptyCoverageResult(settled, emptyCoverage(0, false))
	var unobserved []graphhistory.Population
	var causes causeSet
	var leading int64
	for _, id := range ids {
		runs := r.runsLocked(id)
		if len(runs) == 0 && len(request.units) > 0 {
			continue
		}
		entry, cut := r.populationCoverageLocked(id, runs, lower, end)
		if len(entry.Gaps) > 0 {
			unobserved = append(unobserved, id)
		}
		if len(runs) > 0 && runs[0].from > lower && request.from != 0 {
			leading = max(leading, runs[0].from)
		}
		if cut {
			causes |= causeRows
		}
		result.Populations = append(result.Populations, entry)
	}
	result.Truncation = causes.truncation()
	result.Coverage = r.reportedCoverage(request, unobserved, start, leading, request.from != 0 && request.from < start)
	return result
}

// reportedCoverage is the coverage of the answer: the populations that were not observed in the window, and where the history of the read
// starts.
func (r *Reference) reportedCoverage(request *coverageRequest, unobserved []graphhistory.Population, start, leading int64, reached bool) graphhistory.Coverage {
	coverage := emptyCoverage(start, reached)
	slices.SortFunc(unobserved, comparePopulations)
	if r.is(mutCoverageNeverPartial) {
		unobserved = nil
	}
	if !r.is(mutLeakCoverage) {
		unobserved = slices.DeleteFunc(unobserved, func(id graphhistory.Population) bool { return !covered(request.allow, id) })
	}
	coverage.Partial, coverage.UnobservedTotal = len(unobserved) > 0, len(unobserved)
	coverage.Unobserved = append(coverage.Unobserved, unobserved[:min(len(unobserved), graphhistory.MaxUnobserved)]...)
	if leading != 0 {
		coverage.BeforeHistoryStart, coverage.HistoryStart = true, instant(max(start, leading))
	}
	return coverage
}

// readsCoverage reports whether the allow list admits what a coverage read names: its units, or the type it discovers, or the environment.
func readsCoverage(request *coverageRequest) bool {
	if len(request.units) > 0 {
		return !slices.ContainsFunc(request.units, func(unit graphhistory.Unit) bool { return !unit.Within(request.environment, request.allow) })
	}
	return slices.ContainsFunc(request.allow, func(admitted graphhistory.Population) bool {
		return admitted.Environment == request.environment && (request.typ == "" || admitted.Type == request.typ)
	})
}

// named returns the populations that units name in an environment, each once, in the order of their first naming.
func named(environment graphhistory.Environment, units []graphhistory.Unit) []graphhistory.Population {
	ids := make([]graphhistory.Population, 0, len(units))
	for _, unit := range units {
		id := graphhistory.Population{Environment: environment, Type: unit.Type, Scope: unit.Scope}
		if !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	return ids
}

// discoverLocked returns the populations of an environment that are observed now or hold a resource that is live now, all of them or those
// of one type, that the caller may read.
func (r *Reference) discoverLocked(request *coverageRequest) []graphhistory.Population {
	holding := make(map[graphhistory.Population]struct{})
	for key, index := range r.graph.types {
		if key.environment != request.environment || (request.typ != "" && key.typ != request.typ) {
			continue
		}
		for _, res := range index.resources {
			if res.live() != nil {
				holding[res.population] = struct{}{}
			}
		}
	}
	for id, known := range r.graph.populations {
		if id.Environment == request.environment && (request.typ == "" || id.Type == request.typ) && known.observed() {
			holding[id] = struct{}{}
		}
	}
	var ids []graphhistory.Population
	for id := range holding {
		if covered(request.allow, id) || r.is(mutLeakCoverage) {
			ids = append(ids, id)
		}
	}
	slices.SortFunc(ids, comparePopulations)
	return ids
}

// populationCoverageLocked says how well one population was observed in a window: since when, and the gaps. The time before the first
// observation is the time before its history, and no gap. It also says whether the gaps were cut at the bound of the seam.
func (r *Reference) populationCoverageLocked(id graphhistory.Population, runs []interval, lower, end int64) (graphhistory.PopulationCoverage, bool) {
	entry := graphhistory.PopulationCoverage{
		Population: id, FirstObserved: "", ObservedSince: "", Gaps: []graphhistory.Gap{},
	}
	low := lower
	if len(runs) > 0 {
		entry.FirstObserved = instant(runs[0].from)
		if !r.is(mutCoverageGapBeforeFirst) {
			low = max(lower, runs[0].from)
		}
		if last := runs[len(runs)-1]; last.to == 0 {
			entry.ObservedSince = instant(last.from)
		}
	}
	gaps := gapsOf(runs, low, end)
	if r.is(mutCoverageNoGaps) {
		gaps = nil
	}
	cut := len(gaps) > graphhistory.MaxCoverageGaps
	for _, gap := range gaps[:min(len(gaps), graphhistory.MaxCoverageGaps)] {
		entry.Gaps = append(entry.Gaps, graphhistory.Gap{From: instant(gap.from), To: instant(gap.to)})
	}
	return entry, cut
}

// gapsOf returns the periods of [from, to) that no run covers, oldest first. A run that has no end covers everything after its start.
func gapsOf(runs []interval, from, to int64) []interval {
	var gaps []interval
	cursor := from
	for _, run := range runs {
		if cursor >= to {
			return gaps
		}
		if run.from > cursor {
			gaps = append(gaps, interval{from: cursor, to: min(run.from, to)})
		}
		if run.to == 0 {
			return gaps
		}
		cursor = max(cursor, run.to)
	}
	if cursor < to {
		gaps = append(gaps, interval{from: cursor, to: to})
	}
	return gaps
}
