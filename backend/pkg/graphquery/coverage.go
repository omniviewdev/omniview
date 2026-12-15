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
func (h *Hub) Coverage(ctx context.Context, principal invocation.Principal, request CoverageRequest) (CoverageResult, error) {
	units, err := validateCoverage(request)
	if err != nil {
		return CoverageResult{}, err
	}
	c, err := h.open(ctx, OperationCoverage, principal, request.Target)
	if err != nil {
		return CoverageResult{}, err
	}
	for _, unit := range units {
		if !unit.Within(c.reach.Environment, c.reach.Allow) {
			return CoverageResult{}, c.words(ctx, graphhistory.ErrNotFound)
		}
	}
	out, err := h.reader.Coverage(ctx, graphhistory.CoverageQuery{
		Environment: c.reach.Environment, Units: units, Type: request.Type, From: graphhistory.Instant(request.From), To: graphhistory.Instant(request.To), Allow: c.reach.Allow,
	})
	if err != nil {
		return CoverageResult{}, c.words(ctx, err)
	}
	maximum := MaxAllow
	if len(units) > 0 {
		maximum = len(units)
	}
	if err = checkBounds(len(out.Populations), maximum, out.Coverage, c.reach.Allow); err != nil {
		return CoverageResult{}, err
	}
	if err = checkPopulations(out.Populations, c.reach, units); err != nil {
		return CoverageResult{}, err
	}
	return c.coverageResultOf(out)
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

// checkPopulations refuses an answer that holds a population that was not named, when units were named, one the caller may not read, whether the read named units
// or discovered them, and one that puts a gap or an observation before the population was first observed: the time before that is before the history of the
// population, which is never a gap. The history is not trusted to have kept to what it was asked or allowed.
func checkPopulations(populations []graphhistory.PopulationCoverage, reach Reach, units []graphhistory.Unit) error {
	broken := resourcev2.NewError("INTERNAL", "Graph history returned a population that breaks what was asked.")
	for i := range populations {
		population := &populations[i]
		unit := graphhistory.Unit{Type: population.Population.Type, Scope: population.Population.Scope}
		named := len(units) == 0 || (population.Population.Environment == reach.Environment && slices.Contains(units, unit))
		if !named || !unit.Within(population.Population.Environment, reach.Allow) || !observedInOrder(population) {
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

func (c *call) coverageResultOf(out graphhistory.CoverageResult) (CoverageResult, error) {
	populations := make([]PopulationCoverage, len(out.Populations))
	for i := range out.Populations {
		covered := &out.Populations[i]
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
	page, err := c.pageOf("", out.Coverage, out.Truncation, out.Settled)
	if err != nil {
		return CoverageResult{}, err
	}
	return CoverageResult{Page: page, Populations: populations}, nil
}
