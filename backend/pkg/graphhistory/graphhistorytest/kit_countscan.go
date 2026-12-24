package graphhistorytest

import (
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

const (
	sentenceCountScan     = "count: one scan covers each distinct population, including candidates with no state at the instant"
	sentenceWalkScan      = "tally: the scan charges reachable steps before filtering, shared by every root in a linked read"
	sentenceIntervalSteps = "tally: both closed intervals and filtered live intervals exhaust the shared scan before a match"
	sentenceIdentitySteps = "count: dead identities spend the same shared scan now and at a past instant"
	sentenceManyScopes    = "count: every admitted scope counts even beyond ten thousand scopes"
)

func sentenceChargeBeforeFilters(t T, harness Harness) {
	k := start(t, harness)
	widgets, early, late := k.pop(typeWidgets), k.pop("early"), k.pop("late")
	first, second := ref(widgets, nameW0), ref(widgets, nameW1)
	match := edgeTo(ref(late, nameG0), relOwns, graphhistory.SenseForward)
	edges := make([]graphhistory.Edge, graphhistory.MaxCountScan+1)
	for i := range graphhistory.MaxCountScan {
		edges[i] = edgeTo(ref(early, numbered("n", graphhistory.MaxCountScan+i)), relOwns, graphhistory.SenseForward)
	}
	edges[graphhistory.MaxCountScan] = match
	k.snapshot(late, nameG0)
	k.list(widgets, linked("", first.Name, "1", edges...), linked("", second.Name, "1", match))
	k.flush()
	allow := []graphhistory.Population{widgets, early, late}
	q := tallyQuery(allow, first)
	batch := linkedQuery(allow, []graphhistory.Ref{first, second}, late.Type)
	q.Kinds = batch.Kinds
	k.wantScanBeforeMatch("live but filtered", q, batch)
	// Keep the last edge, close every predecessor, and admit both kinds. The very same
	// intervals still cost one step apiece, now because time is checked after charging.
	k.give(widgets, []graphhistory.Upsert{linked("", first.Name, "2", match)})
	k.flush()
	q.Kinds, batch.Kinds = nil, []string{early.Type, late.Type}
	k.wantScanBeforeMatch("closed", q, batch)
}

func (k *kit) wantScanBeforeMatch(why string, q graphhistory.TallyQuery, batch graphhistory.LinkedQuery) {
	k.t.Helper()
	unknown := graphhistory.Count{N: 0, AtLeast: true}
	got := k.tally(q)
	if got.Total != unknown || !scanCut(got.Truncation) || len(got.ByRelationship) != 0 || got.Coverage.Partial {
		k.t.Errorf("%s steps must cut before the first match: %+v", why, got)
	}
	listed := k.linked(batch)
	if !scanCut(listed.Truncation) || len(listed.Roots) != len(batch.Roots) || listed.Coverage.Partial {
		k.t.Fatalf("%s steps did not exhaust the linked scan: %+v", why, listed)
	}
	for i, row := range listed.Roots {
		if !row.Found || row.Count != unknown || len(row.Nodes)+len(row.Links) != 0 {
			k.t.Errorf("%s steps: root %d must be found with a lower bound of zero, got %+v", why, i, row)
		}
	}
}

func sentenceSameScanNowAndThen(t T, harness Harness) {
	k := start(t, harness)
	a, b, c := k.pop("a"), k.pop("b"), k.pop("c")
	const (
		liveA = graphhistory.MaxCount + 1
		liveB = graphhistory.MaxCountScan - liveA - 1
	)
	// The dead identity sorts first. It and the extra match needed to prove A's lower bound
	// leave exactly enough steps to finish B, and none for C.
	const dead = "dead"
	resources := make([]graphhistory.Upsert, liveA+1)
	resources[0].Name = dead
	for i := range liveA {
		resources[i+1].Name = numbered("live", graphhistory.MaxCountScan+i)
	}
	k.list(a, resources...)
	k.give(a, nil, remove("", dead))
	k.list(b, resources[1:liveB+1]...)
	k.snapshot(c, nameW0)
	at := k.mark()
	k.change(c, nameW0, "2")
	k.flush()
	allow := []graphhistory.Population{a, b, c}
	want := []graphhistory.PopulationCount{
		{Population: a, Count: graphhistory.Count{N: graphhistory.MaxCount, AtLeast: true}},
		populationWith(b, liveB),
		{Population: c, Count: graphhistory.Count{N: 0, AtLeast: true}},
	}
	for _, instant := range []graphhistory.Instant{at, ""} {
		got := k.counts(allow, instant)
		if !slices.Equal(got.Populations, want) || !scanCut(got.Truncation) || got.Coverage.Partial {
			t.Errorf("at %q, expected the same cut before C: got %+v, want %+v", instant, got, want)
		}
	}
}

func sentenceCountEveryScope(t T, harness Harness) {
	k := start(t, harness)
	wide := k.pop(typeWidgets)
	resources := make([]graphhistory.Upsert, fanoutPage+1)
	for i := range resources {
		resources[i].Scope, resources[i].Name = scopeOf(numbered("s", fanoutPage+i)), nameW0
	}
	k.list(wide, resources...)
	k.flush()
	scoped := wide
	scoped.Scope = resources[fanoutPage].Scope
	for _, want := range []graphhistory.PopulationCount{populationWith(wide, len(resources)), populationWith(scoped, 1)} {
		got := k.counts([]graphhistory.Population{want.Population}, "")
		if len(got.Populations) != 1 || got.Populations[0] != want || got.Truncation.Truncated {
			t.Errorf("wide and scoped counts must cover exactly the requested scopes: got %+v, want %+v", got, want)
		}
	}
}

func sentencePopulationScan(t T, harness Harness) {
	k := start(t, harness)
	widgets, gadgets := k.pop(typeWidgets), k.pop(typeGadgets)
	scope := widgets
	scope.Scope = scopeOf("a")
	k.snapshot(gadgets, nameG0)
	k.list(widgets, upsert(scope.Scope, nameW0, "1"))
	live := k.mark()
	k.give(widgets, nil, remove(scope.Scope, nameW0))
	gone := k.mark()
	// The type and its one scope scan the same identities. Neither past instant has many matches.
	// The second population runs out of steps and the third, with one live identity, cannot start.
	const half = graphhistory.MaxCountScan / 2
	future := make([]graphhistory.Upsert, half)
	for i := range future {
		future[i].Scope, future[i].Name = scope.Scope, numbered("z", half+i)
	}
	k.give(widgets, future)
	k.flush()
	allow := []graphhistory.Population{widgets, widgets, scope, gadgets}
	unknown := graphhistory.Count{N: 0, AtLeast: true}
	want := []graphhistory.PopulationCount{
		populationWith(widgets, 1), {Population: scope, Count: graphhistory.Count{N: 1, AtLeast: true}}, {Population: gadgets, Count: unknown},
	}
	if got := k.counts(allow, live); !slices.Equal(got.Populations, want) || !scanCut(got.Truncation) || got.Coverage.Partial {
		t.Errorf("past count cut mid-population: got %+v, want %+v and a scan cut", got, want)
	}
	want[1].Count = unknown
	if got := k.counts(allow, gone); !slices.Equal(got.Populations, want[1:]) || !scanCut(got.Truncation) || got.Coverage.Partial {
		t.Errorf("omit an exact zero, keep both unknowns: got %+v, want %+v and a scan cut", got, want[1:])
	}
}

func scanCut(truncation graphhistory.Truncation) bool {
	return truncation.Truncated && slices.Contains(truncation.Causes, graphhistory.CauseScan)
}

func sentenceFilteredScan(t T, harness Harness) {
	k := start(t, harness)
	widgets, gadgets, other, hidden := k.pop(typeWidgets), k.pop(typeGadgets), k.pop("other"), k.pop(leak)
	root, second := ref(widgets, nameW0), ref(widgets, nameW1)
	first := ref(gadgets, nameG0)
	// The matching step sorts first among those in reach. More than the entire scan then fails
	// the kind test. The far resources need no state: a step can reach an unresolved name.
	edges := make([]graphhistory.Edge, 0, graphhistory.MaxCountScan+threeNodes)
	edges = append(edges, edgeTo(ref(hidden, leak), relUses, graphhistory.SenseForward), edgeTo(first, relUses, graphhistory.SenseForward))
	for i := 0; i <= graphhistory.MaxCountScan; i++ {
		edges = append(edges, edgeTo(ref(other, numbered("n", graphhistory.MaxCountScan+i)), relUses, graphhistory.SenseForward))
	}
	k.snapshot(gadgets, nameG0)
	k.list(widgets, linked("", nameW0, "1", edges...), linked("", nameW1, "1", edgeTo(first, relUses, graphhistory.SenseForward)))
	at := k.mark()
	k.give(widgets, []graphhistory.Upsert{linked("", nameW0, "2")})
	k.flush()
	allow := []graphhistory.Population{widgets, gadgets, other}
	q := tallyQuery(allow, root)
	q.At, q.Kinds = at, []string{typeGadgets}
	want := graphhistory.Count{N: 1, AtLeast: true}
	got := k.tally(q)
	if got.Total != want || !scanCut(got.Truncation) || len(got.ByRelationship) != 1 || got.ByRelationship[0].Count != want || got.Coverage.Partial {
		t.Errorf("the tally scan must charge non-matching steps: %+v", got)
	}
	batch := linkedQuery(allow, []graphhistory.Ref{root, second, ref(hidden, leak)}, typeGadgets)
	batch.At = at
	listed := k.linked(batch)
	if len(listed.Roots) != len(batch.Roots) || !scanCut(listed.Truncation) || listed.Coverage.Partial || trace(listed) {
		t.Fatalf("the batch needs one answer per root and one scan cut: %+v", listed)
	}
	partial, unstarted, absent := listed.Roots[0], listed.Roots[1], listed.Roots[2]
	if !partial.Found || partial.Count != want || len(partial.Nodes) != 1 || partial.Nodes[0].Ref != first || !unstarted.Found ||
		!unstarted.Count.AtLeast || unstarted.Count.N != 0 || len(unstarted.Nodes)+len(unstarted.Links) != 0 || absent.Found || absent.Count != exactCount(0) {
		t.Errorf("a linked read shares work, but still distinguishes an unknown count from an absent root: %+v", listed.Roots)
	}
	// Leave the rejected type out of reach: even its hundred thousand edges cost no steps.
	q.Allow, batch.Allow = allow[:2], allow[:2]
	if exact := k.tally(q); exact.Total != exactCount(1) || exact.Truncation.Truncated {
		t.Errorf("hidden steps spent the tally scan: %+v", exact)
	}
	if exact := k.linked(batch); len(exact.Roots) != len(batch.Roots) || exact.Truncation.Truncated ||
		exact.Roots[0].Count != exactCount(1) || exact.Roots[1].Count != exactCount(1) {
		t.Errorf("hidden steps spent the linked scan: %+v", exact)
	}
}
