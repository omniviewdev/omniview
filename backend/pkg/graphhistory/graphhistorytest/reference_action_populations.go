package graphhistorytest

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

func emptyPopulationRuns() graphhistory.PopulationActionRunsResult {
	return graphhistory.PopulationActionRunsResult{Runs: []graphhistory.ActionRun{}, Next: "", Settled: ""}
}

// populationRunCursorKey is what a cursor of a read of the runs of populations holds, besides the run it follows: a digest of the populations and the
// window, so that a cursor is good for the read that gave it.
func populationRunCursorKey(q *graphhistory.PopulationActionRunsQuery) [sha256.Size]byte {
	populations := slices.Clone(q.Populations)
	slices.SortFunc(populations, comparePopulations)
	subject, _ := json.Marshal(struct {
		Populations []graphhistory.Population `json:"populations"`
		From        graphhistory.Instant      `json:"from"`
		To          graphhistory.Instant      `json:"to"`
	}{Populations: slices.Compact(populations), From: q.From, To: q.To})
	return sha256.Sum256(subject)
}

// windowStamp is the instant that a read of the runs of populations puts a run at, which is when it was recorded, and for a reference that is broken to go by the
// host's clock when it finished.
func (r *Reference) windowStamp(record *recordedRun) int64 {
	if r.is(mutActionPopulationsWindowOnFinished) {
		return record.finished
	}
	return record.recorded
}

// encodePopulationRunCursor is the cursor that goes on after a run: the instant it is at in the window, and its identifier.
func (r *Reference) encodePopulationRunCursor(q *graphhistory.PopulationActionRunsQuery, record *recordedRun) string {
	key := populationRunCursorKey(q)
	token := append(key[:], fmt.Sprintf("%0*d", finishedDigits, r.windowStamp(record))...)
	token = append(token, record.run.RunID...)
	return base64.RawURLEncoding.EncodeToString(token)
}

func decodePopulationRunCursor(q *graphhistory.PopulationActionRunsQuery) (int64, string, error) {
	token, err := base64.RawURLEncoding.Strict().DecodeString(q.Cursor)
	if err != nil || len(token) <= actionCursorPrefix {
		return 0, "", graphhistory.ErrInvalid
	}
	key := populationRunCursorKey(q)
	at, parseErr := strconv.ParseInt(string(token[sha256.Size:actionCursorPrefix]), 10, 64)
	id := string(token[actionCursorPrefix:])
	if parseErr != nil || !bytes.Equal(token[:sha256.Size], key[:]) || at <= 0 || !graphhistory.ValidLabelValue(id) {
		return 0, "", graphhistory.ErrInvalid
	}
	return at, id, nil
}

func (r *Reference) PopulationActionRuns(ctx context.Context, query graphhistory.PopulationActionRunsQuery) (graphhistory.PopulationActionRunsResult, error) {
	if err := ctx.Err(); err != nil {
		return emptyPopulationRuns(), err
	}
	if err := query.Validate(); err != nil {
		return emptyPopulationRuns(), err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	settled, allow, err := r.readLocked(ctx, query.Allow)
	if err != nil {
		return emptyPopulationRuns(), err
	}
	populations := slices.Clone(query.Populations)
	if r.is(mutActionPopulationsIgnoresPopulations) {
		populations = slices.Clone(allow)
	}
	for _, population := range populations {
		if r.graph.environments[population.Environment] == nil || (!r.is(mutLeakActionPopulations) && !covered(allow, population)) {
			return emptyPopulationRuns(), graphhistory.ErrNotFound
		}
	}
	if r.is(mutLeakActionPopulations) {
		allow = r.everythingLocked()
	}
	matching, err := r.populationRunsLocked(&query, populations, allow)
	if err != nil {
		return emptyPopulationRuns(), err
	}
	page := r.pagePopulationRuns(&query, matching, func(link graphhistory.ActionLink) bool {
		return slices.ContainsFunc(populations, func(population graphhistory.Population) bool { return population.Covers(link.Node) }) && admits(allow, link.Node)
	})
	page.Settled = settled
	return page, nil
}

// populationRunsLocked returns the runs of the window that link a resource of the populations that the caller may read, oldest first, from the place a
// cursor names.
func (r *Reference) populationRunsLocked(
	query *graphhistory.PopulationActionRunsQuery, populations, allow []graphhistory.Population,
) ([]*recordedRun, error) {
	from, _ := query.From.Micros()
	to, _ := query.To.Micros()
	lower, upper := from, r.now
	if r.is(mutActionPopulationsFromInclusive) {
		lower = from - 1
	}
	if to != 0 {
		upper = to
	}
	var cursorTime int64
	var cursorID string
	if query.Cursor != "" {
		var err error
		if cursorTime, cursorID, err = decodePopulationRunCursor(query); err != nil {
			return nil, err
		}
	}
	linksPopulation := func(link graphhistory.ActionLink) bool {
		return slices.ContainsFunc(populations, func(population graphhistory.Population) bool { return population.Covers(link.Node) }) && admits(allow, link.Node)
	}
	var matching []*recordedRun
	for _, record := range r.actions.runs {
		at := r.windowStamp(record)
		if record.finished <= r.actions.expired || at <= lower || at > upper || r.hiddenLocked(record.run.Environment) {
			continue
		}
		if cursorTime != 0 && (at < cursorTime || (at == cursorTime && record.run.RunID <= cursorID)) {
			continue
		}
		if slices.ContainsFunc(record.run.Links, linksPopulation) {
			matching = append(matching, record)
		}
	}
	slices.SortFunc(matching, func(a, b *recordedRun) int {
		order := cmp.Or(cmp.Compare(r.windowStamp(a), r.windowStamp(b)), cmp.Compare(a.run.RunID, b.run.RunID))
		if r.is(mutActionPopulationsNewestFirst) {
			return -order
		}
		return order
	})
	return matching, nil
}

// pagePopulationRuns cuts the page that a read of the runs of populations returns: each run with the links of the populations and no other, at most as many
// as the limit and as the bytes of a page allow.
func (r *Reference) pagePopulationRuns(
	query *graphhistory.PopulationActionRunsQuery, matching []*recordedRun, links func(graphhistory.ActionLink) bool,
) graphhistory.PopulationActionRunsResult {
	limit := query.Limit
	if limit == 0 {
		limit = graphhistory.DefaultActionRuns
	}
	page := emptyPopulationRuns()
	var sizes []int
	var runBytes int
	for _, record := range matching[:min(len(matching), limit)] {
		projected := record.run
		projected.Recorded = instant(record.recorded)
		if !r.is(mutActionPopulationsLeakyLinks) {
			projected.Links = slices.DeleteFunc(slices.Clone(record.run.Links), func(link graphhistory.ActionLink) bool { return !links(link) })
		}
		size := projected.EncodedBytes()
		if count := len(page.Runs); count != 0 && graphhistory.ActionRunsPageBytes(count+1, runBytes+size, "") > graphhistory.MaxActionRunsPageBytes {
			break
		}
		runBytes += size
		sizes = append(sizes, size)
		page.Runs = append(page.Runs, projected)
	}
	if len(matching) > len(page.Runs) {
		// The cursor is part of the page, so a page that its cursor takes over the bound gives up its last run until it fits.
		for {
			last := len(page.Runs) - 1
			page.Next = r.encodePopulationRunCursor(query, matching[last])
			if last == 0 || graphhistory.ActionRunsPageBytes(last+1, runBytes, page.Next) <= graphhistory.MaxActionRunsPageBytes {
				break
			}
			runBytes -= sizes[last]
			page.Runs, sizes = page.Runs[:last], sizes[:last]
		}
	}
	return page
}
