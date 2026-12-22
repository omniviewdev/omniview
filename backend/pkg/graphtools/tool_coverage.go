package graphtools

import (
	"encoding/json"

	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
)

func coverageSpec() spec {
	return spec{
		verb:  "coverage",
		label: "Read how far the history can be trusted",
		description: "Say how far the recorded history of some connections can be trusted: since when each population was observed, and when it was not. " +
			"An answer that lacks what you expect may be empty because nobody was looking.",
		keywords:  []string{"coverage", "gaps", wordHistory, "observed", "trust"},
		operation: graphquery.OperationCoverage,
		params: closed(map[string]sdkaction.SchemaProperty{
			argConnections: connectionsSchema("The connections to read, at least one. The first is the one the call is about: a session that may not read it is refused. " +
				"A later one that the session may not read is left out, and the answer says so."),
			"types": list("Ask about these resource types, in every scope. Omit to find what is observed.", name("A resource type.")),
			argFrom: instantSchema("The start of the window to look for gaps in. Omit for the start of the history."),
			"to":    instantSchema("The end of the window. Omit for now."),
		}, "connections"),
		follows: false,
		prepare: prepareCoverage,
	}
}

// coverageArgs are the arguments of the tool.
type coverageArgs struct {
	Connections connections `json:"connections"`
	Types       []string    `json:"types"`
	From        string      `json:"from"`
	To          string      `json:"to"`
}

func prepareCoverage(arguments json.RawMessage) (prepared, error) {
	var args coverageArgs
	if err := decode(arguments, &args); err != nil {
		return prepared{}, err
	}
	if err := args.Connections.check(true); err != nil {
		return prepared{}, err
	}
	from, to, err := instantsOf(args.From, args.To)
	if err != nil {
		return prepared{}, err
	}
	units := make([]graphquery.Unit, len(args.Types))
	for i, typ := range args.Types {
		units[i] = graphquery.Unit{Type: typ, Scope: nil}
	}
	target, options := args.Connections.hub()
	request := graphquery.CoverageRequest{Target: target, Units: units, Type: "", From: from, To: to}
	return prepared{
		targets:   args.Connections.admissions(),
		following: false,
		read: func(r *reading) (result, error) {
			out, readErr := r.hub.Coverage(r.ctx, r.principal, request, options...)
			if readErr != nil {
				return nil, readErr
			}
			return &coverageResult{Populations: populationsOf(r.m, out.Populations), Omitted: nil, page: r.m.page(out.Page)}, nil
		},
	}, nil
}

// gap is an interval in which a population was not observed, after it was first observed.
type gap struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// observed is how well one population was observed.
type observed struct {
	ConnectionID string `json:"connection_id"`
	Type         string `json:"type"`
	Scope        string `json:"scope,omitempty"`
	// FirstObserved is when the population was first observed, which is the start of its history, and is not there for one that never was.
	FirstObserved string `json:"first_observed,omitempty"`
	// ObservedSince is when the observation that goes on began, and is not there while the population is not observed.
	ObservedSince string `json:"observed_since,omitempty"`
	// Gaps are the intervals of the window in which the population was not observed, oldest first.
	Gaps []gap `json:"gaps"`
}

func populationsOf(m *mapper, covered []graphquery.PopulationCoverage) []observed {
	shown := make([]observed, 0, len(covered))
	for i := range covered {
		c := &covered[i]
		if !m.readsScope(c.Population.Scope) {
			continue
		}
		gaps := make([]gap, len(c.Gaps))
		for j, g := range c.Gaps {
			gaps[j] = gap{From: rfc3339(g.From), To: rfc3339(g.To)}
		}
		shown = append(shown, observed{
			ConnectionID: m.text(c.Population.Connection), Type: m.text(c.Population.Type), Scope: c.Population.Scope,
			FirstObserved: rfc3339(c.FirstObserved), ObservedSince: rfc3339(c.ObservedSince), Gaps: gaps,
		})
	}
	return shown
}

// coverageResult is the answer of the tool: how well each population was observed.
type coverageResult struct {
	Populations []observed `json:"populations"`
	Omitted     omitted    `json:"omitted,omitempty"`
	page
}

// cut keeps the first populations that fit.
func (r *coverageResult) cut(budget int) {
	all := r.Populations
	r.Populations, r.Omitted = []observed{}, omission("", map[string]int{listPopulations: len(all)})
	r.Populations = all[:prefix(sizesOf(all), room(budget, r))]
	r.Omitted = omission("", map[string]int{listPopulations: len(all) - len(r.Populations)})
}
