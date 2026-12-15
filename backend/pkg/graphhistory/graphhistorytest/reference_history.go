package graphhistorytest

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

// historyCursor begins the cursor of a page of versions. The rest is the instant at which the page before it ended: the next page holds the
// versions that began before it.
const historyCursor = "h1."

// oldHistoryCap is the most versions that a page of a history held before the seam held a thousand, which a reference that is broken to keep it
// gives.
const oldHistoryCap = 500

// invalid is the error of a request that breaks a bound of the seam.
func invalid(reason string) error { return fmt.Errorf("%w: %s", graphhistory.ErrInvalid, reason) }

// pageLimit returns the size of a page of a call that leaves it at zero for the default, and refuses one over the ceiling.
func pageLimit(limit, fallback, ceiling int) (int, error) {
	if limit < 0 || limit > ceiling {
		return 0, invalid("the page size is over the limit of the call")
	}
	if limit == 0 {
		return fallback, nil
	}
	return limit, nil
}

// window returns the two ends of a window in microseconds, and refuses one that does not start before it ends.
func window(from, to graphhistory.Instant) (int64, int64, error) {
	start, err := from.Micros()
	if err != nil {
		return 0, 0, err
	}
	end, err := to.Micros()
	if err != nil {
		return 0, 0, err
	}
	if start != 0 && end != 0 && start >= end {
		return 0, 0, invalid("a window must start before it ends")
	}
	return start, end, nil
}

// checkCursor refuses a cursor that is longer than the bound of the seam or not text.
func checkCursor(cursor string) error {
	if len(cursor) > graphhistory.MaxCursorBytes || !utf8.ValidString(cursor) {
		return invalid("the cursor is not one this call gave")
	}
	return nil
}

// historyRequest is what a history read asks, held to the bounds of the seam.
type historyRequest struct {
	limit            int
	from, to, cursor int64
}

func checkHistory(q *graphhistory.HistoryQuery) (historyRequest, error) {
	var request historyRequest
	if err := q.Validate(); err != nil {
		return request, err
	}
	limit := q.Limit
	if limit == 0 {
		limit = graphhistory.DefaultHistoryVersions
	}
	from, _ := q.From.Micros()
	to, _ := q.To.Micros()
	cursor, err := cursorInstant(q.Cursor, historyCursor)
	return historyRequest{limit: limit, from: from, to: to, cursor: cursor}, err
}

// cursorInstant reads a cursor of the form prefix followed by an instant in microseconds. An empty cursor is zero.
func cursorInstant(cursor, prefix string) (int64, error) {
	if cursor == "" {
		return 0, nil
	}
	digits, ok := strings.CutPrefix(cursor, prefix)
	if !ok {
		return 0, invalid("the cursor is not one this call gave")
	}
	value, err := strconv.ParseInt(digits, 10, 64)
	if err != nil || value <= 0 {
		return 0, invalid("the cursor is not one this call gave")
	}
	return value, nil
}

func emptyHistory(settled graphhistory.Instant, coverage graphhistory.Coverage) graphhistory.HistoryResult {
	return graphhistory.HistoryResult{
		Versions: []graphhistory.Version{}, Count: nil, Next: "", Coverage: coverage, Truncation: graphhistory.Cut(), Settled: settled,
	}
}

func (r *Reference) History(ctx context.Context, query graphhistory.HistoryQuery) (graphhistory.HistoryResult, error) {
	if query.CountOnly && r.is(mutHistoryCountCursor) {
		query.Cursor = ""
	}
	request, err := checkHistory(&query)
	if err != nil {
		return emptyHistory("", emptyCoverage(0, false)), err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	settled, allow, err := r.readLocked(ctx, query.Allow)
	if err != nil {
		return emptyHistory("", emptyCoverage(0, false)), err
	}
	if r.is(mutHistoryOldCap) {
		request.limit = min(request.limit, oldHistoryCap)
	}
	if !r.is(mutLeakHistory) && !admits(allow, query.Node) {
		return emptyHistory("", emptyCoverage(0, false)), graphhistory.ErrNotFound
	}
	res := r.graph.resources[query.Node]
	if res == nil || len(res.versions) == 0 || (r.is(mutHistoryNotFoundAfterChange) && len(res.versions) > 1) {
		return emptyHistory("", emptyCoverage(0, false)), graphhistory.ErrNotFound
	}
	if r.is(mutHistoryOverstatesSettled) {
		// The history says it is complete up to now, though the sink holds frames that it has not committed.
		settled = instant(r.now)
	}
	start := r.graph.environments[query.Node.Environment].start
	reached := request.from != 0 && request.from < start
	if request.to != 0 && request.to <= start {
		result := emptyHistory(settled, emptyCoverage(start, true))
		if query.CountOnly {
			result.Count = &graphhistory.Count{N: 0, AtLeast: false}
		}
		return result, nil
	}
	after := request.to
	if after == 0 {
		after = r.now + 1
	}
	coverage := r.coverageLocked(
		allow, []graphhistory.Population{r.dependsLocked(allow, res.ref)}, judged{first: r.judgedFrom(request.from, start), after: after, named: request.from != 0, now: false},
		start, reached,
	)
	result := emptyHistory(settled, coverage)
	picked := versionsIn(res.versions, &request)
	if query.CountOnly {
		r.countVersions(&result, picked, query.Attributes, len(res.versions), request.limit)
		return result, nil
	}
	more := len(picked) > request.limit
	if more {
		picked = picked[len(picked)-request.limit:]
	}
	result.Versions = make([]graphhistory.Version, len(picked))
	for i, v := range picked {
		result.Versions[len(picked)-1-i] = r.seamVersionLocked(res, v, query.Attributes)
	}
	if r.is(mutHistoryOldestFirst) {
		slices.Reverse(result.Versions)
	}
	if more {
		result.Next, result.Truncation = historyCursor+strconv.FormatInt(r.nextHistoryInstant(picked), 10), graphhistory.Cut(graphhistory.CauseRows)
	}
	if r.is(mutHistoryNeverEnds) && !more {
		result.Next = r.endlessHistoryCursor(picked, query.Cursor)
	}
	return result, nil
}

func (r *Reference) countVersions(result *graphhistory.HistoryResult, picked []*version, names []string, whole, page int) {
	n := len(picked)
	if r.is(mutHistoryCountFiltered) && len(names) != 0 {
		for _, v := range picked {
			if len(facts(v)[names[0]]) == 0 {
				n--
			}
		}
	}
	if r.is(mutHistoryCountWhole) {
		n = whole
	}
	if r.is(mutHistoryCountPage) {
		n = min(n, page)
	}
	count := boundedCount(n, graphhistory.MaxCount)
	if r.is(mutHistoryCountExact) {
		count.AtLeast = false
	}
	if r.is(mutHistoryCountEarly) {
		count.AtLeast = n >= graphhistory.MaxCount
	}
	result.Count = &count
	if count.AtLeast {
		result.Truncation = graphhistory.Cut(graphhistory.CauseScan)
	}
}

// endlessHistoryCursor is the cursor that a reference broken to page without end gives after the last page: the one that follows its last version, and the
// cursor that a page that holds none was asked for.
func (r *Reference) endlessHistoryCursor(picked []*version, asked string) string {
	if len(picked) == 0 {
		return asked
	}
	return historyCursor + strconv.FormatInt(r.nextHistoryInstant(picked), 10)
}

// nextHistoryInstant is the instant a cursor holds: the page that follows holds the versions that began before it. A reference that is
// broken to repeat a page leaves it after the last version of the page, so that the version is on both pages.
func (r *Reference) nextHistoryInstant(picked []*version) int64 {
	last := picked[0]
	if r.is(mutHistoryPageRepeats) {
		return last.from + 1
	}
	return last.from
}

// versionsIn borrows the contiguous range of versions that overlap [From, To), oldest first. A count needs
// only the two positions; it never reads the details of a version or builds a page.
func versionsIn(versions []*version, request *historyRequest) []*version {
	if request.from != 0 {
		first, _ := slices.BinarySearchFunc(versions, request.from, func(v *version, from int64) int {
			if v.to != 0 && v.to <= from {
				return -1
			}
			return 1
		})
		versions = versions[first:]
	}
	end := request.to
	if request.cursor != 0 && (end == 0 || request.cursor < end) {
		end = request.cursor
	}
	if end != 0 {
		after, _ := slices.BinarySearchFunc(versions, end, func(v *version, to int64) int {
			if v.from < to {
				return -1
			}
			return 1
		})
		versions = versions[:after]
	}
	return versions
}

// seamVersionLocked returns a version as the seam names it, with the gaps in which the history noticed its beginning and its end.
func (r *Reference) seamVersionLocked(res *resource, v *version, names []string) graphhistory.Version {
	shown := graphhistory.Version{
		From: instant(v.from), FromGap: instant(r.markLocked(res.population, v.from)), To: instant(v.to), ToGap: "",
		Incarnation: v.incarnation, Labels: maps.Clone(v.labels), WithheldLabels: slices.Clone(v.withheld),
		Attributes: nil, EndReason: v.reason, SourceRevision: v.revision, EventTime: v.eventTime,
		EndEventTime: v.endEventTime,
	}
	if len(names) == 0 {
		shown.Attributes = slices.Clone(v.attributes)
	} else {
		if r.is(mutHistoryLatestFacts) {
			v = res.versions[len(res.versions)-1]
		}
		shown.Attributes = r.project(v, names)
	}
	if v.to != 0 {
		shown.ToGap = instant(r.markLocked(res.population, v.to))
	}
	if shown.Labels == nil {
		shown.Labels = map[string]string{}
	}
	if shown.WithheldLabels == nil {
		shown.WithheldLabels = []string{}
	}
	return shown
}
