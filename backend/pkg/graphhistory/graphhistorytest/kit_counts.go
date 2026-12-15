package graphhistorytest

import (
	"errors"
	"slices"
	"strconv"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

const (
	sentenceCountWindow = "history: a count is of the versions current in the window, not the page or projection, and has no cursor"
	sentenceCountPast   = "history: a count is exact at the bound and a lower bound past it"
	sentenceCountScopes = "count: one row per requested live population, in one scope or every scope, at the instant asked"
	sentenceCountLimit  = "count: populations and first hops are exact at the bound and say at least past it"
	sentenceCountReach  = "reach: a count, a tally and a linked read admit before counting, limiting or walking"
	sentenceReadLimits  = "bounds: counts, tallies and linked reads refuse invalid requests"
)

func (k *kit) wantVersionCount(q graphhistory.HistoryQuery, want graphhistory.Count) {
	k.t.Helper()
	result, err := k.b.History(k.ctx, q)
	k.must("History count", err)
	if result.Count == nil || *result.Count != want || len(result.Versions) != 0 || result.Next != "" ||
		result.Truncation.Truncated != want.AtLeast || slices.Contains(result.Truncation.Causes, graphhistory.CauseScan) != want.AtLeast {
		k.t.Errorf("history count: got %v, %d versions, cursor %q, cuts %v; want only %+v", result.Count, len(result.Versions), result.Next, result.Truncation, want)
	}
}

func sentenceHistoryCountWindow(t T, harness Harness) {
	k := start(t, harness)
	widgets := k.pop(typeWidgets)
	allow := []graphhistory.Population{widgets}
	k.snapshot(widgets, nameW0)
	first := k.mark()
	k.change(widgets, nameW0, "2")
	k.settle()
	k.change(widgets, nameW0, "3")
	k.flush()
	versions := k.history(allow, widgets, nameW0).Versions
	if len(versions) != threeVersions {
		t.Fatalf("expected three versions, got %d", len(versions))
	}
	var q graphhistory.HistoryQuery
	q.Node, q.Allow, q.CountOnly, q.Limit = ref(widgets, nameW0), allow, true, 1
	q.From, q.To = first, versions[0].From
	k.wantVersionCount(q, exactCount(twoVersions))
	q.From = versions[1].From
	k.wantVersionCount(q, exactCount(1))
	q.From, q.To = "", versions[2].From
	k.wantVersionCount(q, exactCount(0))
	q.To = ""
	k.wantVersionCount(q, exactCount(threeVersions))
	q.Attributes = []string{factReady}
	k.wantVersionCount(q, exactCount(threeVersions))
	q.CountOnly = false
	page, err := k.b.History(k.ctx, q)
	k.must("History page", err)
	if page.Next == "" {
		t.Fatalf("a page of one version of three had no continuation")
	}
	q.CountOnly, q.Cursor = true, page.Next
	if _, err = k.b.History(k.ctx, q); !errors.Is(err, graphhistory.ErrInvalid) {
		t.Errorf("a count with a cursor was not refused: %v", err)
	}
}

func sentenceHistoryCountBound(t T, harness Harness) {
	k := start(t, harness)
	widgets := k.pop(typeWidgets)
	// Fence each new version with the sink's logical clock. No handler or timing of delivery is needed.
	k.b.SetEventHandler(nil)
	k.must("SetPromptness", k.b.SetPromptness(graphhistory.PromptnessEconomy))
	for i := range graphhistory.MaxCount {
		k.change(widgets, nameW0, strconv.Itoa(i))
		k.b.Clock()
		if (i+1)%graphhistory.MaxHistoryVersions == 0 {
			k.flush()
		}
	}
	k.flush()
	var q graphhistory.HistoryQuery
	q.Node, q.Allow, q.CountOnly = ref(widgets, nameW0), []graphhistory.Population{widgets}, true
	k.wantVersionCount(q, exactCount(graphhistory.MaxCount))
	k.change(widgets, nameW0, "next")
	k.flush()
	k.wantVersionCount(q, graphhistory.Count{N: graphhistory.MaxCount, AtLeast: true})
}

func exactCount(n int) graphhistory.Count { return graphhistory.Count{N: n, AtLeast: false} }

func populationWith(p graphhistory.Population, n int) graphhistory.PopulationCount {
	return graphhistory.PopulationCount{Population: p, Count: exactCount(n)}
}

func (k *kit) counts(allow []graphhistory.Population, at graphhistory.Instant) graphhistory.CountResult {
	k.t.Helper()
	result, err := k.b.Count(k.ctx, graphhistory.CountQuery{Allow: allow, At: at})
	k.must("Count", err)
	return result
}

func sentenceCountPopulations(t T, harness Harness) {
	k := start(t, harness)
	widgets := k.pop(typeWidgets)
	a, b, abroad := widgets, widgets, widgets
	a.Scope, b.Scope = scopeOf("a"), scopeOf("b")
	abroad.Environment = k.environment("other")
	k.list(widgets, upsert(a.Scope, nameW0, "1"), upsert(a.Scope, nameW1, "1"), upsert(b.Scope, nameW0, "1"))
	k.list(abroad, upsert(a.Scope, nameW0, "1"))
	first := k.mark()
	k.give(widgets, nil, remove(b.Scope, nameW0))
	k.flush()
	allow := []graphhistory.Population{abroad, a, widgets, b, a, k.pop("unseen")}
	const scopeCount, allScopes = 2, 3
	want := []graphhistory.PopulationCount{populationWith(abroad, 1), populationWith(a, scopeCount), populationWith(widgets, allScopes), populationWith(b, 1)}
	if got := k.counts(allow, first); !slices.Equal(got.Populations, want) || got.Truncation.Truncated {
		t.Errorf("count before removal: got %+v, want %+v", got, want)
	}
	want = []graphhistory.PopulationCount{populationWith(abroad, 1), populationWith(a, scopeCount), populationWith(widgets, scopeCount)}
	if got := k.counts(allow, ""); !slices.Equal(got.Populations, want) || got.Truncation.Truncated {
		t.Errorf("count now: got %+v, want %+v", got, want)
	}
}

func sentenceCountBound(t T, harness Harness) {
	k := start(t, harness)
	widgets, gadgets := k.pop(typeWidgets), k.pop(typeGadgets)
	allow := []graphhistory.Population{widgets, gadgets}
	// The same resources test the first-hop bound. The hidden edge sorts before all visible
	// edges; neither it nor its holder may use up a place.
	root := ref(gadgets, nameG0)
	target := linked("", leak, "1", edgeTo(root, relUses, graphhistory.SenseInverse))
	k.snapshot(gadgets, nameG0)
	k.list(k.pop(leak), target)
	resources := make([]graphhistory.Upsert, graphhistory.MaxCount)
	for i := range resources {
		resources[i].Name = numbered("w", i)
		resources[i].Edges, resources[i].EdgeOrigins = target.Edges, target.EdgeOrigins
	}
	k.list(widgets, resources...)
	k.flush()
	want := []graphhistory.PopulationCount{populationWith(widgets, graphhistory.MaxCount), populationWith(gadgets, 1)}
	if got := k.counts(allow, ""); !slices.Equal(got.Populations, want) || got.Truncation.Truncated {
		t.Errorf("the bound itself must be exact: %+v", got)
	}
	k.wantFirstHopCount(allow, root, exactCount(graphhistory.MaxCount))
	k.give(widgets, []graphhistory.Upsert{linked("", "extra", "1", target.Edges...)})
	k.flush()
	want[0].Count.AtLeast = true
	if got := k.counts(allow, ""); !slices.Equal(got.Populations, want) || !got.Truncation.Truncated || !slices.Contains(got.Truncation.Causes, graphhistory.CauseScan) {
		t.Errorf("only the overflowing population should be cut: %+v", got)
	}
	k.wantFirstHopCount(allow, root, graphhistory.Count{N: graphhistory.MaxCount, AtLeast: true})
}

func (k *kit) wantFirstHopCount(allow []graphhistory.Population, root graphhistory.Ref, want graphhistory.Count) {
	k.t.Helper()
	tally := k.tally(tallyQuery(allow, root))
	if tally.Total != want || len(tally.ByRelationship) != 1 || tally.ByRelationship[0].Count != want ||
		slices.Contains(tally.Truncation.Causes, graphhistory.CauseScan) != want.AtLeast || trace(tally) {
		k.t.Errorf("first hop count %v with cuts %v, want %v", tally.Total, tally.Truncation, want)
	}
	batch := k.linked(linkedQuery(allow, []graphhistory.Ref{root}, typeWidgets, leak))
	if len(batch.Roots) != 1 || batch.Roots[0].Count != want || len(batch.Roots[0].Nodes) != graphhistory.DefaultLinkedPerRoot ||
		slices.Contains(batch.Truncation.Causes, graphhistory.CauseScan) != want.AtLeast || trace(batch) {
		k.t.Errorf("linked first hop with count %v: %+v", want, batch)
	}
}

func sentenceCountedReadBounds(t T, harness Harness) {
	k := start(t, harness)
	widgets := k.pop(typeWidgets)
	k.snapshot(widgets, nameW0)
	k.flush()
	root, allow := ref(widgets, nameW0), []graphhistory.Population{widgets}
	check := func(read string, err error) {
		t.Helper()
		if !errors.Is(err, graphhistory.ErrInvalid) {
			t.Errorf("%s did not refuse an invalid request: %v", read, err)
		}
	}
	for _, q := range []graphhistory.CountQuery{{Allow: nil, At: ""}, {Allow: allow, At: "01"}} {
		_, err := k.b.Count(k.ctx, q)
		check("Count", err)
	}
	for _, change := range []func(*graphhistory.TallyQuery){
		func(q *graphhistory.TallyQuery) { q.Allow = nil },
		func(q *graphhistory.TallyQuery) { q.Root.Name = "" },
		func(q *graphhistory.TallyQuery) { q.At = "01" },
		func(q *graphhistory.TallyQuery) { q.Up = graphhistory.MaxNeighbourhoodDepth + 1 },
		func(q *graphhistory.TallyQuery) { q.Relationships = []string{""} },
		func(q *graphhistory.TallyQuery) { q.Kinds = []string{""} },
		func(q *graphhistory.TallyQuery) {
			q.Kinds = slices.Repeat([]string{typeWidgets}, graphhistory.MaxKindFilters+1)
		},
		func(q *graphhistory.TallyQuery) { q.Attribute = "bad_name" },
	} {
		q := tallyQuery(allow, root)
		change(&q)
		_, err := k.b.Tally(k.ctx, q)
		check("Tally", err)
	}
	for _, change := range []func(*graphhistory.LinkedQuery){
		func(q *graphhistory.LinkedQuery) { q.Allow = nil },
		func(q *graphhistory.LinkedQuery) { q.Roots = nil },
		func(q *graphhistory.LinkedQuery) { q.Roots = slices.Repeat(q.Roots, graphhistory.MaxLinkedRoots+1) },
		func(q *graphhistory.LinkedQuery) { q.Roots[0].Name = "" },
		func(q *graphhistory.LinkedQuery) { q.Kinds = nil },
		func(q *graphhistory.LinkedQuery) { q.Kinds = slices.Repeat(q.Kinds, graphhistory.MaxKindFilters+1) },
		func(q *graphhistory.LinkedQuery) { q.Relationships = []string{""} },
		func(q *graphhistory.LinkedQuery) { q.At = "01" },
		func(q *graphhistory.LinkedQuery) { q.PerRoot = -1 },
		func(q *graphhistory.LinkedQuery) { q.PerRoot = graphhistory.MaxLinkedPerRoot + 1 },
	} {
		q := linkedQuery(allow, []graphhistory.Ref{root}, typeWidgets)
		change(&q)
		_, err := k.b.Linked(k.ctx, q)
		check("Linked", err)
	}
}
