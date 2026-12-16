package graphquery

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

// benchLateRuns is how many runs of actions are recorded after the day of changes, in the last minutes of the window of the benchmark below: the runs of the dataset were recorded before the
// week of churn, and are no part of a window of its last day.
const benchLateRuns = 200

// benchChangesWindow reads the window of changes that carries runs: the day of changes of the busiest node, and the runs of actions that were recorded after it, which touched the node,
// and the populations of the connection read as populations are. The runs come after every change of the window, which is the worst place for them: every page of the window reads the
// neighbourhoods that scope them and the runs again until it reaches them. The leaf seam makes the reads of the history that the hub makes for the same page and nothing else, so that
// the leaf hub, less the leaf seam, is what the hub adds: the reach, the order of the two feeds, the names of what it returns and its admission.
func (e *estate) benchChangesWindow(b *testing.B) {
	e.recordRuns(b, benchRuns, benchLateRuns)
	end := e.ref.Clock()
	from := graphhistory.InstantFromMicros(micros64(b, end) - 24*time.Hour.Microseconds())
	populations := e.populationsAround(b, from, end)
	around := func(cursor string) ChangesRequest {
		return ChangesRequest{Target: e.resource(e.node, ""), Up: 2, From: Instant(from), To: Instant(end), Cursor: cursor, Runs: true}
	}
	of := func(cursor string) ChangesRequest {
		return ChangesRequest{Connections: []WatchConnection{{PluginID: "kubernetes", Connection: "c1", Types: nil}}, From: Instant(from), To: Instant(end), Cursor: cursor, Runs: true}
	}
	b.Run("around-one-resource", func(b *testing.B) {
		seam := func(cursor string) string {
			changes, err := e.ref.Changes(context.Background(), graphhistory.ChangesQuery{Root: e.node, Up: 2, From: from, To: end, Cursor: cursor, Allow: e.allow})
			require.NoError(b, err)
			for _, at := range []graphhistory.Instant{end, from} {
				_, err = e.ref.Neighbourhood(context.Background(), graphhistory.NeighbourhoodQuery{Root: e.node, At: at, Up: 2, Allow: e.allow})
				require.NoError(b, err)
			}
			_, err = e.ref.PopulationActionRuns(context.Background(), graphhistory.PopulationActionRunsQuery{Populations: populations, From: from, To: end, Limit: MaxActionRuns, Allow: e.allow})
			require.NoError(b, err)
			return changes.Next
		}
		hub := func(cursor string) string {
			page, err := e.hub.Changes(e.ctx, e.principal, around(cursor))
			require.NoError(b, err)
			return page.Next
		}
		e.requireRuns(b, around)
		seamNext, hubNext := seam(""), hub("")
		require.NotEmpty(b, seamNext)
		require.NotEmpty(b, hubNext)
		for range 4 {
			seamNext, hubNext = seam(seamNext), hub(hubNext)
		}
		b.Run("first-page", func(b *testing.B) { both(b, func() { seam("") }, func() { hub("") }) })
		b.Run("next-page", func(b *testing.B) { both(b, func() { seam(seamNext) }, func() { hub(hubNext) }) })
	})
	b.Run("populations", func(b *testing.B) {
		seam := func(cursor string) string {
			changes, err := e.ref.PopulationChanges(context.Background(), graphhistory.PopulationChangesQuery{Populations: e.allow, From: from, To: end, Cursor: cursor, Allow: e.allow})
			require.NoError(b, err)
			_, err = e.ref.PopulationActionRuns(context.Background(), graphhistory.PopulationActionRunsQuery{Populations: e.allow, From: from, To: end, Limit: MaxActionRuns, Allow: e.allow})
			require.NoError(b, err)
			return changes.Next
		}
		hub := func(cursor string) string {
			page, err := e.hub.Changes(e.ctx, e.principal, of(cursor))
			require.NoError(b, err)
			return page.Next
		}
		e.requireRuns(b, of)
		seamNext, hubNext := seam(""), hub("")
		require.NotEmpty(b, seamNext)
		require.NotEmpty(b, hubNext)
		for range 4 {
			seamNext, hubNext = seam(seamNext), hub(hubNext)
		}
		b.Run("first-page", func(b *testing.B) { both(b, func() { seam("") }, func() { hub("") }) })
		b.Run("next-page", func(b *testing.B) { both(b, func() { seam(seamNext) }, func() { hub(hubNext) }) })
	})
}

// requireRuns reads a window to its last page and holds that it carries runs: a window of the benchmark that did not would time a read that no run of the dataset reaches.
func (e *estate) requireRuns(b *testing.B, window func(cursor string) ChangesRequest) {
	b.Helper()
	runs := 0
	for cursor := ""; ; {
		page, err := e.hub.Changes(e.ctx, e.principal, window(cursor))
		require.NoError(b, err)
		runs += len(page.Runs)
		if cursor = page.Next; cursor == "" {
			break
		}
	}
	require.NotZero(b, runs, "the window holds runs")
}

// benchRunsOfPopulations reads the runs that touched the nodes of the connection, a page of the default 50.
func (e *estate) benchRunsOfPopulations(b *testing.B) {
	nodes := []graphhistory.Population{e.population("nodes")}
	b.Run("page=50", func(b *testing.B) {
		both(b, func() {
			page, err := e.ref.PopulationActionRuns(context.Background(), graphhistory.PopulationActionRunsQuery{Populations: nodes, Allow: e.allow})
			if err != nil || len(page.Runs) != graphhistory.DefaultActionRuns {
				b.Fatalf("a page of the runs of populations holds %d: %v", len(page.Runs), err)
			}
		}, func() {
			page, err := e.hub.ActionRuns(e.ctx, e.principal, ActionRunsRequest{Target: e.connection(), Units: []Unit{{Type: "nodes", Scope: nil}}}, DetailTrimmed)
			if err != nil || len(page.Runs) != graphhistory.DefaultActionRuns {
				b.Fatalf("a page of the runs of populations holds %d: %v", len(page.Runs), err)
			}
		})
	})
}

// populationsAround lists the populations of the resources of the neighbourhood of the busiest node, as it was at the start of the window and at its end: where the runs of the window
// are read.
func (e *estate) populationsAround(b *testing.B, from, end graphhistory.Instant) []graphhistory.Population {
	b.Helper()
	var populations []graphhistory.Population
	for _, at := range []graphhistory.Instant{end, from} {
		hood, err := e.ref.Neighbourhood(context.Background(), graphhistory.NeighbourhoodQuery{Root: e.node, At: at, Up: 2, Allow: e.allow})
		require.NoError(b, err)
		for i := range hood.Nodes {
			population := graphhistory.Population{Environment: hood.Nodes[i].Ref.Environment, Type: hood.Nodes[i].Ref.Type, Scope: hood.Nodes[i].Ref.Scope}
			if !slices.Contains(populations, population) {
				populations = append(populations, population)
			}
		}
	}
	return populations
}
