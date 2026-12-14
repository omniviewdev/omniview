package graphhistorytest

import (
	"cmp"
	"math"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

// judged is the time over which a read judges whether the populations its answer depends on were observed: the instants from first up
// to, and not including, after. named says that the read names its first instant: a window with no lower bound begins where the history
// of each population does, and reaches back before nothing. A read of the state now has no period, and asks whether a population is
// observed now.
type judged struct {
	first, after int64
	named, now   bool
}

// runsLocked returns the periods in which a population was observed, oldest first: those of its own frames and those of the frames of its
// type in every scope, merged.
func (r *Reference) runsLocked(id graphhistory.Population) []interval {
	var runs []interval
	if own := r.graph.populations[id]; own != nil {
		runs = append(runs, own.runs...)
	}
	if id.Scope != "" {
		if every := r.graph.populations[graphhistory.Population{Environment: id.Environment, Type: id.Type, Scope: ""}]; every != nil {
			runs = append(runs, every.runs...)
		}
	}
	slices.SortFunc(runs, func(a, b interval) int { return cmp.Compare(a.from, b.from) })
	var merged []interval
	for _, run := range runs {
		last := len(merged) - 1
		if last >= 0 && (merged[last].to == 0 || run.from <= merged[last].to) {
			if merged[last].to != 0 && (run.to == 0 || run.to > merged[last].to) {
				merged[last].to = run.to
			}
			continue
		}
		merged = append(merged, run)
	}
	return merged
}

// coveredThroughout reports whether one period contains every instant of [first, after). A window that holds no instant is covered. An end of zero is
// no end: the window goes on to the largest instant, which only a period of observation that has not ended holds.
func coveredThroughout(runs []interval, first, after int64) bool {
	if after != 0 && first >= after {
		return true
	}
	return slices.ContainsFunc(runs, func(run interval) bool {
		return run.from <= first && (run.to == 0 || (after != 0 && after <= run.to))
	})
}

// past is the end, exclusive, of a window whose last instant is at: the instant after it, and zero for the largest instant there is, which none
// follows. A reference that is broken to add one to it wraps to an end before the start, and takes the window for one that holds no instant.
func (r *Reference) past(at int64) int64 {
	if at == math.MaxInt64 && !r.is(mutCoverageEndWraps) {
		return 0
	}
	return at + 1
}

// following is the first instant after an instant, and the largest instant when none is: a window that begins after the largest instant holds no instant, and
// one whose start is found by adding one to it would wrap to the first instant there is, and judge the whole of the history. A reference that is broken to add
// one without bound does so.
func (r *Reference) following(at int64) int64 {
	if at == math.MaxInt64 && !r.is(mutCoverageStartWraps) {
		return at
	}
	return at + 1
}

// judgedFrom is the first instant of a window that a read judges: the history of an environment starts at its start, and a gap in the observation of a
// population before it went with the history that expired, so it is not judged. A reference that is broken to judge from the instant that the read names
// counts such a gap, and takes a window that reaches back to the start of the history for one that holds it.
func (r *Reference) judgedFrom(first, start int64) int64 {
	if r.is(mutHistoryCountsExpiredGaps) {
		return first
	}
	return max(first, start)
}

// retained reports whether an environment lost history to the horizon of an expiry or the fence of a clear: its history starts at the cut, after its first
// write.
func retained(held *environment) bool { return held.start != 0 && held.cut >= held.start }

// dependsLocked is the population that a read of a resource depends on: the one whose frame wrote it or, when the allow list admits only some scopes of that
// population (a population with an empty scope holds every scope of its type), the scope of the resource, which has the observation of the whole. A
// reference that is broken to depend on the writer alone loses the gap in the observation of a population that the list holds one scope of.
func (r *Reference) dependsLocked(allow []graphhistory.Population, ref graphhistory.Ref) graphhistory.Population {
	written := r.populationOfLocked(ref)
	if covered(allow, written) || r.is(mutScopedAllowLosesWideGap) {
		return written
	}
	return populationOfRef(ref)
}

// listedPopulationsLocked returns the populations that a read depends on in place of one population that was recorded, given the list that it reads with: the population itself when
// the list holds it; the scopes of it that the list admits, when it was recorded for every scope and the list holds some of its scopes only, which have the observation of the whole
// (the scope that the read names, or every scope that the list names for the type); and none when the list holds nothing of it. What a population that the list leaves out holds, how it
// was observed and when its history starts are no concern of a read that may not see it, so it is no dependency: an answer takes its coverage, and the start of its history, from what
// is listed. A reference that is broken to depend on the populations as they were recorded loses the gap of the scopes; one that is broken to depend on those that the list leaves out
// tells where their history starts; and one that is broken to name them as not observed depends on them too, or there would be none to name.
func (r *Reference) listedPopulationsLocked(allow []graphhistory.Population, scope string, id graphhistory.Population) []graphhistory.Population {
	outside := r.is(mutStartOfHiddenPopulations) || r.is(mutLeakUnobserved)
	switch {
	case covered(allow, id) || (outside && id.Scope != ""):
		return []graphhistory.Population{id}
	case id.Scope == "" && !r.is(mutScopedAllowLosesWideGap):
		scopes := admittedScopes(allow, scope, id)
		if !outside {
			scopes = slices.DeleteFunc(scopes, func(admitted graphhistory.Population) bool { return !covered(allow, admitted) })
		}
		return scopes
	}
	return nil
}

// markLocked returns the start of the gap in which an instant noticed in a population lies: the last instant at which the population was
// observed before the period in which the history noticed it. It is zero when the instant is in no gap: it lies before the first period of
// observation, which ends no gap, or inside a period, and a period begins at the end of the listing that ended the gap before it.
func (r *Reference) markLocked(id graphhistory.Population, at int64) int64 {
	if r.is(mutCoverageNoGaps) {
		return 0
	}
	runs := r.runsLocked(id)
	next, _ := slices.BinarySearchFunc(runs, at, func(run interval, instant int64) int {
		if run.from <= instant {
			return -1
		}
		return 1
	})
	if next == 0 {
		return 0
	}
	run := runs[next-1]
	if run.to == 0 || at <= run.to {
		if at == run.from && next >= 2 {
			return runs[next-2].to
		}
		return 0
	}
	return run.to
}

// coverageLocked returns the coverage of an answer that depends on populations: which of them were not observed over the period the read
// judges, and where the history of the read starts. A population that the allow list does not hold is not named. reached says that the
// read reaches before the start of its history.
func (r *Reference) coverageLocked(allow, depends []graphhistory.Population, j judged, start int64, reached bool) graphhistory.Coverage {
	var unobserved []graphhistory.Population
	var leading int64
	before := reached
	for _, id := range depends {
		if !covered(allow, id) && !r.is(mutLeakUnobserved) {
			continue
		}
		missing, begun := r.unobservedLocked(id, j)
		if missing {
			unobserved = append(unobserved, id)
		}
		if begun != 0 {
			before, leading = true, max(leading, begun)
		}
	}
	slices.SortFunc(unobserved, comparePopulations)
	unobserved = slices.Compact(unobserved)
	total := len(unobserved)
	if r.is(mutCoverageNeverPartial) {
		unobserved, total = nil, 0
	}
	listed := make([]graphhistory.Population, 0, min(len(unobserved), graphhistory.MaxUnobserved))
	listed = append(listed, unobserved[:min(len(unobserved), graphhistory.MaxUnobserved)]...)
	if leading != 0 {
		start = max(start, leading)
	}
	return graphhistory.Coverage{
		Partial: total > 0, Unobserved: listed, UnobservedTotal: total, HistoryStart: instant(start), BeforeHistoryStart: before,
	}
}

// unobservedLocked says whether a population was not observed over the period of a read, and when the read reaches back before the first
// observation of the population, which is where its history begins: the time before it is no gap.
func (r *Reference) unobservedLocked(id graphhistory.Population, j judged) (bool, int64) {
	runs := r.runsLocked(id)
	if j.now {
		return len(runs) == 0 || runs[len(runs)-1].to != 0, 0
	}
	if len(runs) == 0 {
		return true, 0
	}
	begun := runs[0].from
	var reachedBack int64
	if begun > j.first && j.named {
		reachedBack = begun
	}
	return !coveredThroughout(runs, max(j.first, begun), j.after), reachedBack
}

// emptyCoverage is the coverage of an answer that holds nothing because the instant it was asked for lies before the history started.
func emptyCoverage(start int64, before bool) graphhistory.Coverage {
	return graphhistory.Coverage{
		Partial: false, Unobserved: []graphhistory.Population{}, UnobservedTotal: 0, HistoryStart: instant(start), BeforeHistoryStart: before,
	}
}
