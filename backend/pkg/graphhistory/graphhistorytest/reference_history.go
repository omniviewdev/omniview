package graphhistorytest

import (
	"cmp"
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
	limit, err := pageLimit(q.Limit, graphhistory.DefaultHistoryVersions, graphhistory.MaxHistoryVersions)
	if err != nil {
		return request, err
	}
	from, to, err := window(q.From, q.To)
	if err != nil {
		return request, err
	}
	if err = q.Node.Validate(); err != nil {
		return request, err
	}
	if err = graphhistory.ValidateAllow(q.Allow); err != nil {
		return request, err
	}
	if err = checkCursor(q.Cursor); err != nil {
		return request, err
	}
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
		Versions: []graphhistory.Version{}, Next: "", Coverage: coverage, Truncation: graphhistory.Cut(), Settled: settled,
	}
}

func (r *Reference) History(ctx context.Context, query graphhistory.HistoryQuery) (graphhistory.HistoryResult, error) {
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
	res := r.graph.resources[query.Node]
	if !r.is(mutLeakHistory) && !admits(allow, query.Node) {
		res = nil
	}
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
		return emptyHistory(settled, emptyCoverage(start, true)), nil
	}
	picked, more := pickVersions(res, &request)
	if r.is(mutHistoryOldestFirst) {
		slices.Reverse(picked)
	}
	versions := make([]graphhistory.Version, len(picked))
	for i, v := range picked {
		versions[i] = r.seamVersionLocked(res, v)
	}
	after := request.to
	if after == 0 {
		after = r.now + 1
	}
	coverage := r.coverageLocked(
		allow, []graphhistory.Population{r.dependsLocked(allow, res.ref)}, judged{first: r.judgedFrom(request.from, start), after: after, named: request.from != 0, now: false},
		start, reached,
	)
	result := graphhistory.HistoryResult{Versions: versions, Next: "", Coverage: coverage, Truncation: graphhistory.Cut(), Settled: settled}
	if more {
		result.Next, result.Truncation = historyCursor+strconv.FormatInt(r.nextHistoryInstant(picked), 10), graphhistory.Cut(graphhistory.CauseRows)
	}
	if r.is(mutHistoryNeverEnds) && !more {
		result.Next = r.endlessHistoryCursor(picked, query.Cursor)
	}
	return result, nil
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
	last := slices.MinFunc(picked, func(a, b *version) int { return cmp.Compare(a.from, b.from) })
	if r.is(mutHistoryPageRepeats) {
		return last.from + 1
	}
	return last.from
}

// pickVersions returns the versions of a resource that a request asks for, newest first, one page of them, and whether more follow.
func pickVersions(res *resource, request *historyRequest) ([]*version, bool) {
	picked := make([]*version, 0, min(request.limit, len(res.versions)))
	for i := len(res.versions) - 1; i >= 0; i-- {
		v := res.versions[i]
		if (request.to != 0 && v.from >= request.to) || (request.from != 0 && v.to != 0 && v.to <= request.from) {
			continue
		}
		if request.cursor != 0 && v.from >= request.cursor {
			continue
		}
		if len(picked) == request.limit {
			return picked, true
		}
		picked = append(picked, v)
	}
	return picked, false
}

// seamVersionLocked returns a version as the seam names it, with the gaps in which the history noticed its beginning and its end.
func (r *Reference) seamVersionLocked(res *resource, v *version) graphhistory.Version {
	shown := graphhistory.Version{
		From: instant(v.from), FromGap: instant(r.markLocked(res.population, v.from)), To: instant(v.to), ToGap: "",
		Incarnation: v.incarnation, Labels: maps.Clone(v.labels), WithheldLabels: slices.Clone(v.withheld),
		Attributes: slices.Clone(v.attributes), EndReason: v.reason, SourceRevision: v.revision, EventTime: v.eventTime,
		EndEventTime: v.endEventTime,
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
