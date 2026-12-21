package graphquery

import (
	"cmp"
	"context"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The history can restrict a feed to populations, but not to individual members. Bound both
// refill and look-ahead. A split batch needs one extra cursor read for runs, or at most
// eight for typed changes (see [changeScope.changePrefix]).
const maxFeedReads = 8

func emptyWindow(from, to graphhistory.Instant) bool {
	start, _ := from.Micros()
	end, _ := to.Micros()
	return end != 0 && end <= start
}

// runPopulations narrows a walk to populations with an admitted member. Ordering is part of
// the history cursor, so it must not depend on the iteration order of the membership map.
func (s *changeScope) runPopulations() []graphhistory.Population {
	if !s.walked {
		return s.c.reach.Allow()
	}
	populations := make([]graphhistory.Population, 0, len(s.members))
	for ref, visible := range s.members {
		if visible {
			populations = append(populations, graphhistory.Population{Environment: ref.Environment, Type: ref.Type, Scope: ref.Scope})
		}
	}
	slices.SortFunc(populations, func(a, b graphhistory.Population) int {
		return cmp.Or(cmp.Compare(a.Environment, b.Environment), cmp.Compare(a.Type, b.Type), cmp.Compare(a.Scope, b.Scope))
	})
	return slices.Compact(populations)
}

// admittedRun filters before counting the run or cutting its links. Keep the history's slice
// intact, allocating a replacement only when a link has to be removed.
func (s *changeScope) admittedRun(ctx context.Context, run *graphhistory.ActionRun) (graphhistory.ActionRun, error) {
	visible := 0
	for i := range run.Links {
		node := run.Links[i].Node
		if err := s.checkMember(ctx, node); err != nil {
			return graphhistory.ActionRun{}, err
		}
		if s.members[node] {
			visible++
		}
	}
	if visible == 0 || (s.c.principal.Kind() == invocation.KindAgent && !targetsAdmitted(run, s.members)) {
		var none graphhistory.ActionRun
		return none, nil
	}
	kept := *run
	if visible != len(run.Links) {
		kept.Links = make([]graphhistory.ActionLink, 0, visible)
		for i := range run.Links {
			if s.members[run.Links[i].Node] {
				kept.Links = append(kept.Links, run.Links[i])
			}
		}
	}
	return kept, nil
}

func (c *call) readRuns(ctx context.Context, query graphhistory.PopulationActionRunsQuery) (graphhistory.PopulationActionRunsResult, error) {
	page, err := c.hub.reader.PopulationActionRuns(ctx, query)
	if err != nil {
		return graphhistory.PopulationActionRunsResult{}, c.changeError(ctx, err)
	}
	if err = page.Validate(query); err != nil {
		return graphhistory.PopulationActionRunsResult{}, invalidRunPage()
	}
	return page, nil
}

func invalidRunPage() error {
	return resourcev2.NewError("INTERNAL", "Graph history returned an invalid action run page.")
}

// Settled is for the entire allow list, independent of which population supplied a row.
func (c *call) runWatermark(ctx context.Context, allow []graphhistory.Population) (graphhistory.Instant, error) {
	page, err := c.readRuns(ctx, graphhistory.PopulationActionRunsQuery{Populations: allow[:1], From: "", To: "", Limit: 1, Cursor: "", Allow: allow})
	return graphhistory.Instant(settledOf(page.Settled)), err
}

// runPage reads through the next admitted run, or until its work budget is spent. A scan
// that exhausts the budget advances past all examined rows, including refused ones. A run at
// or after before waits for the corresponding changes; zero means no such boundary.
func (s *changeScope) runPage(ctx context.Context, query graphhistory.PopulationActionRunsQuery, before int64) (runFeed, error) {
	limit := cmp.Or(query.Limit, graphhistory.DefaultActionRuns)
	var feed runFeed
	feed.read = true
	var previous *graphhistory.ActionRun
	start := query.Cursor
	for read := 0; read < maxFeedReads || s.c.operation == OperationWatch; read++ {
		page, err := s.c.readRuns(ctx, query)
		if err != nil {
			return runFeed{}, err
		}
		if read == 0 {
			feed.out.Settled = page.Settled
		}
		if len(page.Runs) != 0 && previous != nil && !afterRun(&page.Runs[0], previous) {
			return runFeed{}, invalidRunPage()
		}
		stop, err := s.takeRuns(ctx, &feed, &page, query, limit, before)
		if err != nil {
			return runFeed{}, err
		}
		// Only a run deferred to let changes go first may leave us at the initial cursor.
		if feed.out.Next != "" && feed.out.Next == start && (query.Cursor != start || len(feed.out.Runs) != 0) {
			return runFeed{}, invalidRunPage()
		}
		if stop || page.Next == "" {
			return feed, nil
		}
		// Validate requires a page with a continuation to hold at least one run.
		previous = &page.Runs[len(page.Runs)-1]
		query.Cursor, query.Limit = page.Next, MaxActionRuns
		if s.c.operation == OperationWatch && s.c.principal.Kind() == invocation.KindPlugin {
			// A plugin watch can continue at the seam's cursor without
			// looking ahead for the next admitted run on this same read.
			query.Limit = limit - len(feed.out.Runs)
			if query.Limit == 0 {
				return feed, nil
			}
		}
	}
	feed.scanned = true
	return feed, nil
}

func afterRun(run, prior *graphhistory.ActionRun) bool {
	at, _ := run.Recorded.Micros()
	last, _ := prior.Recorded.Micros()
	return at > last || at == last && run.RunID > prior.RunID
}

func (s *changeScope) takeRuns(
	ctx context.Context, feed *runFeed, page *graphhistory.PopulationActionRunsResult, query graphhistory.PopulationActionRunsQuery, limit int, before int64,
) (bool, error) {
	prefix := 0
	for i := range page.Runs {
		run, err := s.admittedRun(ctx, &page.Runs[i])
		if err != nil {
			return false, err
		}
		if len(run.Links) == 0 {
			continue
		}
		at, _ := run.Recorded.Micros()
		if len(feed.out.Runs) == limit || before != 0 && at >= before {
			feed.deferred = before != 0 && at >= before
			feed.out.Next, err = s.c.runCursor(ctx, query, page, prefix)
			return true, err
		}
		if feed.out.Runs == nil {
			feed.out.Runs = make([]graphhistory.ActionRun, 0, min(limit, len(page.Runs)))
		}
		feed.out.Runs = append(feed.out.Runs, run)
		feed.last, prefix = at, i+1
	}
	feed.out.Next = page.Next
	return false, nil
}

func (c *call) runCursor(ctx context.Context, query graphhistory.PopulationActionRunsQuery, page *graphhistory.PopulationActionRunsResult, prefix int) (string, error) {
	if prefix == 0 {
		return query.Cursor, nil
	}
	query.Limit = prefix
	again, err := c.readRuns(ctx, query)
	if err != nil {
		return "", err
	}
	if len(again.Runs) != prefix || again.Next == "" || again.Runs[prefix-1].RunID != page.Runs[prefix-1].RunID ||
		again.Runs[prefix-1].Recorded != page.Runs[prefix-1].Recorded {
		return "", invalidRunPage()
	}
	return again.Next, nil
}

func (f *runFeed) truncation(diff bool) Truncation {
	// Page cursors can resume a bounded scan. Only a diff has no continuation.
	if diff && f.scanned {
		return Truncation{Truncated: true, Causes: []Cause{CauseScan}}
	}
	if diff && f.out.Next != "" {
		return Truncation{Truncated: true, Causes: []Cause{CauseRows}}
	}
	return Truncation{Truncated: false, Causes: nil}
}

func (c *call) addRuns(ctx context.Context, answer *Changes, feed *runFeed, detail Detail) error {
	truncation := feed.truncation(c.operation == OperationDiff)
	told, err := c.runChangesOf(ctx, &feed.out, detail, &truncation)
	if err != nil {
		return err
	}
	if truncation.Truncated {
		answer.RunTruncation = &truncation
	}
	answer.Runs = make([]ChangeRun, len(told))
	for i := range told {
		answer.Runs[i] = ChangeRun{RunChange: told[i], At: Instant(feed.out.Runs[i].Recorded)}
	}
	return nil
}
