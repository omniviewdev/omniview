package graphquery

import (
	"cmp"
	"context"
	"hash"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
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
		return f.text(string(request.From), string(request.To))
	}, opts)
	if err != nil {
		return ActionRunsResult{}, err
	}
	allow := c.reach.Allow()
	populations := populationsOf(allow, units)
	if len(populations) == 0 {
		return ActionRunsResult{Runs: []ActionRun{}, Next: "", Trimmed: false, Settled: "", Skipped: c.skipped()}, nil
	}
	query := graphhistory.PopulationActionRunsQuery{
		Populations: populations, From: graphhistory.Instant(request.From), To: graphhistory.Instant(request.To), Limit: request.Limit, Cursor: cursor, Allow: allow,
	}
	if err = query.Validate(); err != nil {
		return ActionRunsResult{}, c.words(ctx, err)
	}
	environments := environmentsWhere(allow, everyPopulation)
	cleared := h.gate.ClearedIn(environments)
	if slices.ContainsFunc(environments, h.gate.ClearingIn) {
		return ActionRunsResult{}, resourcev2.NewError("UNAVAILABLE", "This graph history is being cleared.")
	}
	out, err := h.reader.PopulationActionRuns(ctx, query)
	if err != nil {
		return ActionRunsResult{}, c.words(ctx, err)
	}
	if request.TrimRuns {
		detail = DetailTrimmed
	}
	result, err := c.projectPopulationRuns(ctx, &out, &query, h.actionDetail(ctx, principal, detail))
	if err != nil {
		return ActionRunsResult{}, err
	}
	if h.gate.ClearedIn(environments) != cleared || slices.ContainsFunc(environments, h.gate.ClearingIn) {
		return ActionRunsResult{}, resourcev2.NewError("UNAVAILABLE", "This graph history changed while it was read.")
	}
	if err = invocation.Recheck(ctx); err != nil {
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

// projectPopulationRuns checks a page of the runs of populations against the query, and names each run and the resources of the populations that it touched in the caller's terms. What a
// caller that is not shown the whole of a run is told of it is decided here, as for the runs of one resource.
func (c *call) projectPopulationRuns(
	ctx context.Context, out *graphhistory.PopulationActionRunsResult, query *graphhistory.PopulationActionRunsQuery, detail Detail,
) (ActionRunsResult, error) {
	if err := out.Validate(*query); err != nil {
		return ActionRunsResult{}, resourcev2.NewError("INTERNAL", "Graph history returned an invalid action run page.")
	}
	var truncation Truncation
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
			return ActionRunsResult{}, resourcev2.NewError("INTERNAL", "Graph history returned an invalid action run page.")
		}
		runs[i] = ActionRun{
			RunID: told[i].RunID, ActionID: told[i].ActionID, ActorKind: told[i].ActorKind, SessionLabel: told[i].SessionLabel, ParamsHash: told[i].ParamsHash,
			Origin: projectOrigin(run.Origin, names), Started: told[i].Started, Finished: told[i].Finished, Outcome: told[i].Outcome, Role: "", Disposition: "",
			Incomplete: told[i].Incomplete, Links: told[i].Links,
		}
	}
	next, err := c.sealed(out.Next)
	if err != nil {
		return ActionRunsResult{}, err
	}
	return ActionRunsResult{Runs: runs, Next: next, Trimmed: names != nil, Settled: settledOf(out.Settled), Skipped: c.skipped()}, nil
}
