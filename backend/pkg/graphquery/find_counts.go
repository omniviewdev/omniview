package graphquery

import (
	"context"
	"fmt"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// A find that counts. The sidebar of a plugin shows how many resources of each of its types a connection holds, and asks the cluster once a minute for every number: the history keeps the
// count of each population (the resources of a type in a scope of a connection) and answers them all in one read, as of any instant. The hub builds the populations to count from the reach
// of the call, each of a connection and a type it was asked for, in the scope that was asked for, and gives every count back to the connection that reads it and the reason it has none from the
// same reach: the history knows neither.

// validateFindCount checks a find that counts before the host is asked about it, and returns the types to count, each once, and the key of the scope.
func validateFindCount(request *FindRequest) ([]string, string, error) {
	if err := ValidateTarget(request.Target, TargetConnection); err != nil {
		return nil, "", err
	}
	if request.Type != "" || request.Prefix != "" || request.Name != "" || request.Identifier != "" || len(request.Labels) > 0 || request.Key != nil || request.Cursor != "" || request.Limit != 0 ||
		request.IncludeRemoved || len(request.Attributes) > 0 {
		return nil, "", Invalid("A find that counts names the types to count, a scope and an instant, and nothing else.")
	}
	if n := len(request.Count.Types); n == 0 || n > MaxCountTypes {
		return nil, "", Invalid(fmt.Sprintf("A find counts from one to %d types.", MaxCountTypes))
	}
	types := make([]string, 0, len(request.Count.Types))
	for _, typ := range request.Count.Types {
		if typ == "" || !ValidText(typ) {
			return nil, "", Invalid(fmt.Sprintf("A type is valid text of at most %d bytes.", MaxText))
		}
		if !slices.Contains(types, typ) {
			types = append(types, typ)
		}
	}
	units, err := unitsOf([]Unit{{Type: types[0], Scope: request.Scope}})
	if err != nil {
		return nil, "", err
	}
	if err = validateInstant(request.At); err != nil {
		return nil, "", err
	}
	return types, units[0].Scope, nil
}

// countedPopulation is a population of the reach that a find counts, with the connection that reads it: the first of the connections of the call, in the order it named them, that
// observes it, so that two connections to one cluster are counted once.
type countedPopulation struct {
	population graphhistory.Population
	owner      countOwner
}

// countOwner is what the row of a count is of: a connection of a plugin, and one of its types.
type countOwner struct{ plugin, connection, kind string }

// countedPopulations lists the populations the reach holds of the types a find counts, in the scope it asked for: every scope the caller reads of the type when the scope is empty, and
// the one scope when it is named, of the populations that cover it.
func (c *call) countedPopulations(ctx context.Context, types []string, scope string) ([]countedPopulation, map[countOwner]*Count) {
	counted := make([]countedPopulation, 0, len(types))
	totals := make(map[countOwner]*Count, len(types))
	seen := make(map[graphhistory.Population]bool, len(types))
	for _, pop := range c.reach.Allow() {
		if !slices.Contains(types, pop.Type) || (scope != "" && pop.Scope != "" && pop.Scope != scope) {
			continue
		}
		if scope != "" {
			pop.Scope = scope
		}
		if seen[pop] || seen[allScopes(pop)] {
			continue // A preceding wildcard owns every narrower scope.
		}
		seen[pop] = true
		location, found := c.reach.Locate(graphhistory.Ref{Environment: pop.Environment, Type: pop.Type, Scope: pop.Scope, Name: ""})
		if !found {
			continue
		}
		owner := countOwner{plugin: location.PluginID, connection: location.Route.Connection, kind: pop.Type}
		if c.hub.wholePopulation == nil || !c.hub.wholePopulation(ctx, c.operation, location) {
			totals[owner] = nil // No partial sum when even one scope of a row is restricted.
		} else if _, known := totals[owner]; !known {
			totals[owner] = &Count{N: 0, AtLeast: false}
		}
		counted = append(counted, countedPopulation{population: pop, owner: owner})
	}
	return counted, totals
}

func allScopes(pop graphhistory.Population) graphhistory.Population {
	pop.Scope = ""
	return pop
}

// A wildcard after a restricted scope would count its members again. Never send either to the
// shared scan; even a discarded result can change the exactness of a later population.
func countable(counted []countedPopulation, totals map[countOwner]*Count) []graphhistory.Population {
	allow := make([]graphhistory.Population, 0, len(counted))
	var blocked map[graphhistory.Population]bool
	for _, part := range counted {
		if totals[part.owner] == nil {
			if blocked == nil {
				blocked = make(map[graphhistory.Population]bool)
			}
			blocked[allScopes(part.population)] = true
		} else if blocked[part.population] {
			totals[part.owner] = nil
		}
	}
	for _, part := range counted {
		if totals[part.owner] != nil {
			allow = append(allow, part.population)
		}
	}
	return allow
}

// checkPopulationCounts refuses the answer of the history to a count of populations that holds what was not asked for: a population that was not asked about, one that is counted twice, a count
// over the bound, and a count that was stopped without a word of the bound that did it. The history is not trusted to count nothing outside the list.
func checkPopulationCounts(asked *graphhistory.CountQuery, out *graphhistory.CountResult) error {
	if err := checkBounds(len(out.Populations), len(asked.Allow), out.Coverage, asked.Allow); err != nil {
		return err
	}
	listed := make(map[graphhistory.Population]struct{}, len(asked.Allow))
	for _, population := range asked.Allow {
		listed[population] = struct{}{}
	}
	seen := make(map[graphhistory.Population]struct{}, len(out.Populations))
	stopped := false
	for i := range out.Populations {
		row := &out.Populations[i]
		if _, wasAsked := listed[row.Population]; !wasAsked {
			return answeredWrongly("Graph history counted a population that was not asked about.")
		}
		if _, again := seen[row.Population]; again {
			return answeredWrongly("Graph history counted a population twice.")
		}
		seen[row.Population] = struct{}{}
		if err := checkCount(row.Count, MaxCount); err != nil {
			return err
		}
		stopped = stopped || row.Count.AtLeast
	}
	return checkStopped(stopped, out.Truncation)
}

// findCounts answers a find that counts: one row for each connection of the call that reads, and each type that was asked for, in the order of the connections and then of the types. A
// connection that reads nothing has no rows, and is named in the coverage of the answer as skipped. The history is asked once, for the populations the reach holds, and never for
// a population that the caller may not read.
func (h *Hub) findCounts(ctx context.Context, principal invocation.Principal, request FindRequest, opts []Option) (Matches, error) {
	types, scope, err := validateFindCount(&request)
	if err != nil {
		return Matches{}, err
	}
	c, err := h.openFor(ctx, OperationFind, principal, request.Target, opts)
	live, err := c.useLive(request.At, err)
	if err != nil {
		return Matches{}, err
	}
	if live {
		return c.liveCount(ctx, request, types)
	}
	counted, totals := c.countedPopulations(ctx, types, scope)
	if len(counted) == 0 && principal.Kind() == invocation.KindPlugin {
		return Matches{}, c.noRecording()
	}
	asked := graphhistory.CountQuery{Allow: countable(counted, totals), At: graphhistory.Instant(request.At)}
	var out graphhistory.CountResult
	if len(asked.Allow) > 0 {
		if out, err = h.reader.Count(ctx, asked); err != nil {
			return Matches{}, c.words(ctx, err)
		}
		if err = checkPopulationCounts(&asked, &out); err != nil {
			return Matches{}, err
		}
		if err = sumPopulations(counted, totals, &out); err != nil {
			return Matches{}, err
		}
	}
	page, err := c.pageOf("", out.Coverage, out.Truncation, out.Settled)
	if err != nil {
		return Matches{}, err
	}
	return Matches{Page: page, Matches: []Match{}, Counts: c.countRows(types, request.Scope, scope, totals), Live: false}, nil
}

// The seam counts an overlapping wildcard separately. Its owner receives just the remainder after
// earlier narrow scopes. Subtracting a lower bound would not yield a lower bound.
func sumPopulations(counted []countedPopulation, totals map[countOwner]*Count, out *graphhistory.CountResult) error {
	got := make(map[graphhistory.Population]graphhistory.Count, len(out.Populations))
	for i := range out.Populations {
		got[out.Populations[i].Population] = out.Populations[i].Count
	}
	var prior map[graphhistory.Population]graphhistory.Count
	for _, part := range counted {
		total := totals[part.owner]
		if total == nil {
			continue
		}
		pop := part.population
		n := got[pop] // The history omits exact zeroes.
		if pop.Scope != "" {
			if prior == nil {
				prior = make(map[graphhistory.Population]graphhistory.Count)
			}
			all := allScopes(pop)
			prefix := prior[all]
			prior[all] = graphhistory.Count{N: prefix.N + n.N, AtLeast: prefix.AtLeast || n.AtLeast}
		} else if prefix, overlaps := prior[pop]; overlaps {
			if !n.AtLeast && n.N < prefix.N {
				return answeredWrongly("Graph history counted fewer resources in all scopes than in their parts.")
			}
			n.N = max(0, n.N-prefix.N)
			if prefix.AtLeast {
				n.N, n.AtLeast = 0, true
			}
		}
		total.N, total.AtLeast = total.N+n.N, total.AtLeast || n.AtLeast
	}
	return nil
}

// countRows is the rows of the counts of the types of a find, from the reach of the call and what the history counted.
func (c *call) countRows(types []string, scopeEntries []resourcev2.ScopeEntry, scope string, totals map[countOwner]*Count) []CountRow {
	connections := c.reach.Connections()
	rows := make([]CountRow, 0, len(connections)*len(types))
	named := make(map[access.Key]struct{}, len(connections))
	for i := range connections {
		connection := &connections[i]
		if _, again := named[connection.Key]; again || connection.Reason != access.Reads {
			continue
		}
		named[connection.Key] = struct{}{}
		for _, typ := range types {
			if row, ok := c.countRow(connection, typ, scopeEntries, scope, totals); ok {
				rows = append(rows, row)
			}
		}
	}
	return rows
}

// countRow is the row of one type of one connection that reads, and false when the row is another connection's: the connection reads the type and shares every population of it with a
// connection that the call named before it, which counts it.
func (c *call) countRow(connection *access.Connection, typ string, scopeEntries []resourcev2.ScopeEntry, scope string, totals map[countOwner]*Count) (CountRow, bool) {
	row := CountRow{Plugin: connection.Plugin, Connection: connection.Connection, Type: typ, Count: nil, Reason: ""}
	if total, own := totals[countOwner{plugin: connection.Plugin, connection: connection.Connection, kind: typ}]; own {
		row.Count = total
		if total == nil {
			row.Reason = CountNotCounted
		}
		return row, true
	}
	if i := slices.IndexFunc(connection.Unobserved, func(unobserved access.Unobserved) bool { return unobserved.Type == typ }); i >= 0 {
		row.Reason = CountPending
		if connection.Unobserved[i].Reason == access.Refused {
			row.Reason = CountRefused
		}
		return row, true
	}
	reference := resourcev2.ResourceReference{Address: resourcev2.ResourceAddress{Provider: "", Authority: "", Type: typ, Scope: scopeEntries, ID: ""}, Incarnation: nil}
	_, why := c.reach.Ref(connection.Plugin, resourcev2.AccessRoute{Connection: connection.Connection}, reference)
	if why == access.Reads || (why == access.Unlisted && scope == "") {
		return CountRow{Plugin: "", Connection: "", Type: "", Count: nil, Reason: ""}, false
	}
	row.Reason = CountNeverRecorded
	return row, true
}
