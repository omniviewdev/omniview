package graphhistorytest

import (
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

const (
	sentenceCountScan = "count: one scan covers each distinct population, including candidates with no state at the instant"
	sentenceWalkScan  = "tally: the scan charges reachable steps before filtering, shared by every root in a linked read"
)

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
