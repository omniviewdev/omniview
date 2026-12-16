package graphquery

import (
	"cmp"
	"context"
	"hash"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// populationRuns returns the completed attempts that touched resources of the populations of a connection that the caller may read, narrowed to the units the request names, in order of the
// time the history recorded them, oldest first, a page at a time over a window: the feed that a watch reads, and that a read of changes merges with the changes, as one resource's runs are
// not. A run tells the resources of those populations that it touched and no others. The runs are shown as they are for one resource: trimmed unless an authenticated host window asks
// and the request does not. A unit that the caller may not read, and one that has no run, answer alike, with no run. A clearing of the history, started or finished while the read ran,
// ends the read without an answer.
func (h *Hub) populationRuns(ctx context.Context, principal invocation.Principal, request *ActionRunsRequest, detail Detail, opts []Option) (ActionRunsResult, error) {
	units, err := validatePopulationRuns(request)
	if err != nil {
		return ActionRunsResult{}, err
	}
	c, cursor, err := h.openPage(ctx, OperationActionRuns, principal, request.Target, request.Cursor, func(f *fields) *fields {
		f.flag(true).target(&request.Target).count(len(request.Units))
		for i := range request.Units {
			f.text(request.Units[i].Type).scope(request.Units[i].Scope)
		}
		return f.text(string(request.From), string(request.To)).count(request.Limit).flag(request.TrimRuns)
	}, opts)
	if err != nil {
		return ActionRunsResult{}, err
	}
	guard, err := c.beginRunRead()
	if err != nil {
		return ActionRunsResult{}, err
	}
	if request.TrimRuns {
		detail = DetailTrimmed
	}
	allow := c.reach.Allow()
	populations := populationsOf(allow, units)
	scope := c.changeScope(nil)
	scope.members = make(map[graphhistory.Ref]bool)
	var feed runFeed
	if len(populations) == 0 {
		feed.out.Settled, err = c.runWatermark(ctx, allow)
	} else {
		feed, err = scope.runPage(ctx, graphhistory.PopulationActionRunsQuery{
			Populations: populations, From: graphhistory.Instant(request.From), To: graphhistory.Instant(request.To), Limit: request.Limit, Cursor: cursor, Allow: allow,
		}, 0)
	}
	if err != nil {
		return ActionRunsResult{}, err
	}
	result, err := scope.projectPopulationRuns(ctx, &feed, populations, h.actionDetail(ctx, principal, detail))
	if err != nil {
		return ActionRunsResult{}, err
	}
	if err = guard.finish(ctx); err != nil {
		return ActionRunsResult{}, err
	}
	return result, nil
}

// validatePopulationRuns checks a request for the runs of populations: a connection and no resource, units that name a type in a canonical scope, a window and a page.
func validatePopulationRuns(request *ActionRunsRequest) ([]graphhistory.Unit, error) {
	if err := ValidateTarget(request.Target, TargetConnection); err != nil {
		return nil, err
	}
	units, err := unitsOf(request.Units)
	if err != nil {
		return nil, err
	}
	if err = validateWindow(request.From, request.To); err != nil {
		return nil, err
	}
	return units, validatePage(request.Limit, MaxActionRuns, request.Cursor)
}

// populationsOf narrows the allow list to the units a request names: each unit is the populations of its type that the list holds, in the scope the unit names where the list holds the type
// in every scope. A request that names no unit reads every population of the list. What the list does not hold is not named, so that a unit that is out of reach and one that was never
// recorded are the same absence.
func populationsOf(allow []graphhistory.Population, units []graphhistory.Unit) []graphhistory.Population {
	if len(units) == 0 {
		return allow
	}
	var populations []graphhistory.Population
	for _, unit := range units {
		for _, population := range allow {
			if population.Type != unit.Type {
				continue
			}
			switch {
			case population.Scope == "":
				population.Scope = unit.Scope
			case unit.Scope != "" && unit.Scope != population.Scope:
				continue
			}
			if !slices.Contains(populations, population) {
				populations = append(populations, population)
			}
		}
	}
	slices.SortFunc(populations, func(a, b graphhistory.Population) int {
		return cmp.Or(cmp.Compare(a.Environment, b.Environment), cmp.Compare(a.Type, b.Type), cmp.Compare(a.Scope, b.Scope))
	})
	return populations
}

// projectPopulationRuns names the admitted runs and their admitted resources in the caller's terms.
func (s *changeScope) projectPopulationRuns(
	ctx context.Context, feed *runFeed, populations []graphhistory.Population, detail Detail,
) (ActionRunsResult, error) {
	c, out := s.c, &feed.out
	origins, err := s.rollbackTargets(ctx, out.Runs, nil, populations)
	if err != nil {
		return ActionRunsResult{}, err
	}
	truncation := feed.truncation(false)
	told, err := c.runChangesOf(ctx, out, detail, &truncation)
	if err != nil {
		return ActionRunsResult{}, err
	}
	var names hash.Hash
	if detail != DetailFull {
		names = c.hub.rows.mac()
	}
	runs := make([]ActionRun, len(told))
	for i := range told {
		run := &out.Runs[i]
		if run.PluginID != c.target.PluginID {
			return ActionRunsResult{}, invalidRunPage()
		}
		runs[i] = ActionRun{
			RunID: told[i].RunID, ActionID: told[i].ActionID, ActorKind: told[i].ActorKind, SessionLabel: told[i].SessionLabel, ParamsHash: told[i].ParamsHash,
			Origin: origins.project(run, names), Started: told[i].Started, Finished: told[i].Finished, Outcome: told[i].Outcome, Role: "", Disposition: "",
			Incomplete: told[i].Incomplete, Links: told[i].Links,
		}
	}
	next, err := c.sealed(out.Next)
	if err != nil {
		return ActionRunsResult{}, err
	}
	result := ActionRunsResult{Runs: runs, Next: next, Trimmed: names != nil, Settled: settledOf(out.Settled), Truncation: nil, Skipped: c.skipped()}
	if truncation.Truncated {
		result.Truncation = &truncation
	}
	return result, nil
}
