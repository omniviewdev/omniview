package graphquery

import (
	"context"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// Coverage says, for the populations a request names, or for those it finds when it names none, since when each has been observed and when it was not within a
// window, so that a view never draws what nobody saw as what did not change. A population that is named must be one the caller may read, and its answer is held
// to what was named. The populations it finds are those the connection observes, and no other the environment holds.
//
// A request that reaches several environments is asked of each, in ascending order of the environment: a unit it names is asked of the environments that hold it, and one that
// discovers is asked of them all. What is found is the populations of every environment together.
func (h *Hub) Coverage(ctx context.Context, principal invocation.Principal, request CoverageRequest, opts ...Option) (CoverageResult, error) {
	units, err := validateCoverage(request)
	if err != nil {
		return CoverageResult{}, err
	}
	c, err := h.open(ctx, OperationCoverage, principal, request.Target, opts)
	if err != nil {
		return CoverageResult{}, err
	}
	allow := c.reach.Allow()
	environments := environmentsWhere(allow, func(population graphhistory.Population) bool {
		return len(units) == 0 || slices.ContainsFunc(units, func(unit graphhistory.Unit) bool { return unit.Within(population.Environment, allow) })
	})
	for _, unit := range units {
		if !slices.ContainsFunc(environments, func(environment graphhistory.Environment) bool { return unit.Within(environment, allow) }) {
			return CoverageResult{}, c.words(ctx, graphhistory.ErrNotFound)
		}
	}
	var covered []graphhistory.PopulationCoverage
	var said trust
	for _, environment := range environments {
		asked := units
		if len(units) > 0 {
			asked = slices.DeleteFunc(slices.Clone(units), func(unit graphhistory.Unit) bool { return !unit.Within(environment, allow) })
		}
		out, readErr := h.reader.Coverage(ctx, graphhistory.CoverageQuery{
			Environment: environment, Units: asked, Type: request.Type, From: graphhistory.Instant(request.From), To: graphhistory.Instant(request.To), Allow: allow,
		})
		if readErr != nil {
			return CoverageResult{}, c.words(ctx, readErr)
		}
		maximum := MaxAllow
		if len(asked) > 0 {
			maximum = len(asked)
		}
		if err = checkBounds(len(out.Populations), maximum, out.Coverage, allow); err != nil {
			return CoverageResult{}, err
		}
		if err = checkPopulations(out.Populations, environment, asked, allow); err != nil {
			return CoverageResult{}, err
		}
		covered = joinedCoverage(covered, out.Populations)
		said.add(out.Coverage, out.Truncation, out.Settled)
	}
	return c.coverageResultOf(covered, &said)
}

// joinedCoverage is the populations of the reads so far with the ones of the read that followed. The first read's own list is kept as it is, and a list of more is made
// new: what a read returned is never changed.
func joinedCoverage(covered, more []graphhistory.PopulationCoverage) []graphhistory.PopulationCoverage {
	if covered == nil {
		return more
	}
	return slices.Concat(covered, more)
}

func validateCoverage(request CoverageRequest) ([]graphhistory.Unit, error) {
	if err := ValidateTarget(request.Target, TargetConnection); err != nil {
		return nil, err
	}
	if !ValidText(request.Type) {
		return nil, Invalid("A type is valid text of at most 512 bytes.")
	}
	units, err := unitsOf(request.Units)
	if err != nil {
		return nil, err
	}
	if len(units) > 0 && request.Type != "" {
		return nil, Invalid("Name units or a type, not both.")
	}
	if err = validateWindow(request.From, request.To); err != nil {
		return nil, err
	}
	return units, nil
}

// checkPopulations refuses an answer that holds a population of another environment than the one the read was asked of, whether the read named units or discovered them, a
// population that was not named, when units were named, one the caller may not read, and one that puts a gap or an observation before the population was first observed: the time before that is before the history of the
// population, which is never a gap. The history is not trusted to have kept to what it was asked or allowed.
func checkPopulations(populations []graphhistory.PopulationCoverage, environment graphhistory.Environment, units []graphhistory.Unit, allow []graphhistory.Population) error {
	broken := resourcev2.NewError("INTERNAL", "Graph history returned a population that breaks what was asked.")
	for i := range populations {
		population := &populations[i]
		unit := graphhistory.Unit{Type: population.Population.Type, Scope: population.Population.Scope}
		named := population.Population.Environment == environment && (len(units) == 0 || slices.Contains(units, unit))
		if !named || !unit.Within(population.Population.Environment, allow) || !observedInOrder(population) {
			return broken
		}
	}
	return nil
}

// observedInOrder reports whether a population says nothing of before it was first observed. A population with no first observation is held to nothing: it was
// never observed.
func observedInOrder(population *graphhistory.PopulationCoverage) bool {
	first, err := population.FirstObserved.Micros()
	if err != nil {
		return false
	}
	if first == 0 {
		return true
	}
	since, err := population.ObservedSince.Micros()
	if err != nil || (since != 0 && since < first) {
		return false
	}
	for _, gap := range population.Gaps {
		from, gapErr := gap.From.Micros()
		if gapErr != nil || from < first {
			return false
		}
	}
	return true
}

func (c *call) coverageResultOf(found []graphhistory.PopulationCoverage, said *trust) (CoverageResult, error) {
	populations := make([]PopulationCoverage, len(found))
	for i := range found {
		covered := &found[i]
		population, err := c.populationOf(covered.Population)
		if err != nil {
			return CoverageResult{}, err
		}
		gaps := make([]Gap, len(covered.Gaps))
		for j, gap := range covered.Gaps {
			gaps[j] = Gap{From: Instant(gap.From), To: Instant(gap.To)}
		}
		populations[i] = PopulationCoverage{Population: population, FirstObserved: Instant(covered.FirstObserved), ObservedSince: Instant(covered.ObservedSince), Gaps: gaps}
	}
	page, err := c.pageOf("", said.coverage, said.truncation, said.settled)
	if err != nil {
		return CoverageResult{}, err
	}
	return CoverageResult{Page: page, Populations: populations}, nil
}
