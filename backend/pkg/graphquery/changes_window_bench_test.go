package graphquery

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

// benchChangesWindow reads the window of changes that carries runs: the day of changes of the busiest node, and the runs of actions that were recorded after it, which touched the node,
// and the populations of the connection read as populations are. The leaf seam makes the reads of the history that the hub makes for the same page and nothing else, so that the leaf
// hub, less the leaf seam, is what the hub adds: the reach, the order of the two feeds, the names of what it returns and its admission.
func (e *estate) benchChangesWindow(b *testing.B) {
	end := e.ref.Clock()
	from := graphhistory.InstantFromMicros(micros64(b, end) - 24*time.Hour.Microseconds())
	populations := e.populationsAround(b, from, end)
	around := func(cursor string) ChangesRequest {
		return ChangesRequest{Target: e.resource(e.node, ""), Up: 2, From: Instant(from), To: Instant(end), Cursor: cursor}
	}
	of := func(cursor string) ChangesRequest {
		return ChangesRequest{Connections: []WatchConnection{{PluginID: "kubernetes", Connection: "c1", Types: nil}}, From: Instant(from), To: Instant(end), Cursor: cursor}
	}
	// The hub asks for the instant that its answers are complete up to when the window has no end, with a page of one: a window of the benchmark names its end, so the hub asks none.
	b.Run("around-one-resource", func(b *testing.B) {
		seam := func(cursor string) string {
			changes, err := e.ref.Changes(context.Background(), graphhistory.ChangesQuery{Root: e.node, Up: 2, From: from, To: end, Cursor: cursor, Allow: e.allow})
			require.NoError(b, err)
			if cursor != "" {
				// The runs of the dataset are all in the first page of its window: the pages after it read the changes alone, and the hub's read of them is no more.
				return changes.Next
			}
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
			if cursor != "" {
				return changes.Next
			}
			_, err = e.ref.PopulationActionRuns(context.Background(), graphhistory.PopulationActionRunsQuery{Populations: e.allow, From: from, To: end, Limit: MaxActionRuns, Allow: e.allow})
			require.NoError(b, err)
			return changes.Next
		}
		hub := func(cursor string) string {
			page, err := e.hub.Changes(e.ctx, e.principal, of(cursor))
			require.NoError(b, err)
			return page.Next
		}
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
