package graphhistorytest

import (
	"reflect"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

const (
	sentenceTallyValues = "tally: fact groups compare recorded bytes, including null, in first encounter order"
	sentenceUnresolved  = "linked: two edges to one unresolved name give one neighbour, one link and an empty projection"
	sentenceRootState   = "tally: a root needs state at the instant, and a batch marks each missing root not found"
	sentenceWalkCover   = "coverage: a tally and a batch depend on found roots and counted neighbours only"
	sentenceCountCover  = "coverage: a population count omits exact zeros but judges every requested population"
)

const (
	sentenceRejectedCoverage = "coverage: a large rejected direction or a filter cannot make the answer partial"
	sentenceFirstObservation = "coverage: before a population's first observation is before history, not a gap"
	sentenceFactSpacing      = "tally: whitespace inside a recorded fact distinguishes groups"
)

func sentenceIgnoreRejectedPopulations(t T, harness Harness) {
	k := start(t, harness)
	widgets, gadgets := k.pop(typeWidgets), k.pop(typeGadgets)
	down := make([]graphhistory.Edge, fanoutPage+1)
	for i := range down {
		down[i] = edgeTo(ref(gadgets, numbered("g", fanoutPage+i)), relOwns, graphhistory.SenseForward)
	}
	filtered := make([]graphhistory.Edge, graphhistory.MaxUnobserved+1)
	allow := []graphhistory.Population{widgets, gadgets}
	for i := range filtered {
		p := k.pop(numbered("unobserved", i))
		allow = append(allow, p)
		filtered[i] = edgeTo(ref(p, nameG0), relOwns, graphhistory.SenseForward)
	}
	k.list(widgets, linked("", nameW0, "1", down...), linked("", nameW1, "1", filtered...))
	k.flush()
	q := tallyQuery(allow, ref(widgets, nameW0))
	q.Down = 0
	k.wantEmptyCoveredWalk(q)
	q.Root, q.Down, q.Kinds = ref(widgets, nameW1), 1, []string{typeWidgets}
	k.wantEmptyCoveredWalk(q)
	listed := k.linked(linkedQuery(allow, []graphhistory.Ref{q.Root}, typeWidgets))
	if len(listed.Roots) != 1 || !listed.Roots[0].Found || listed.Roots[0].Count != exactCount(0) ||
		listed.Truncation.Truncated || listed.Coverage.BeforeHistoryStart {
		t.Errorf("the linked answer should be empty and complete: %+v", listed)
	}
	wantUnobserved(t, listed.Coverage)
}

func (k *kit) wantEmptyCoveredWalk(q graphhistory.TallyQuery) {
	k.t.Helper()
	got := k.tally(q)
	if got.Total != exactCount(0) || len(got.ByRelationship) != 0 || got.Truncation.Truncated || got.Coverage.BeforeHistoryStart {
		k.t.Errorf("a rejected population affected the answer: %+v", got)
	}
	wantUnobserved(k.t, got.Coverage)
}

func sentenceReadBeforeObservation(t T, harness Harness) {
	k := start(t, harness)
	widgets, gadgets := k.pop(typeWidgets), k.pop(typeGadgets)
	allow := []graphhistory.Population{widgets, gadgets}
	root := ref(widgets, nameW0)
	k.list(widgets, linked("", root.Name, "1", edgeTo(ref(gadgets, nameG0), relUses, graphhistory.SenseForward)))
	at := k.mark()
	k.snapshot(gadgets, nameG0)
	k.flush()
	units := k.coverageOf(allow, unit(typeGadgets)).Populations
	if len(units) != 1 || micros(t, "FirstObserved", units[0].FirstObserved) <= micros(t, "At", at) {
		t.Fatalf("the gadget listing must begin after %s: %+v", at, units)
	}
	first := units[0].FirstObserved
	check := func(read string, coverage graphhistory.Coverage) {
		t.Helper()
		wantUnobserved(t, coverage)
		if !coverage.BeforeHistoryStart || coverage.HistoryStart != first {
			t.Errorf("%s before the first observation: got %+v, want history starting at %s", read, coverage, first)
		}
	}
	counts := k.counts(allow, at)
	if !slices.Equal(counts.Populations, []graphhistory.PopulationCount{populationWith(widgets, 1)}) {
		t.Errorf("only the root had state at %s: %+v", at, counts)
	}
	check("count", counts.Coverage)
	q := tallyQuery(allow, root)
	q.At = at
	check("tally", k.tally(q).Coverage)
	batch := linkedQuery(allow, []graphhistory.Ref{root}, typeGadgets)
	batch.At = at
	check("linked", k.linked(batch).Coverage)
}

func sentenceKeepFactSpacing(t T, harness Harness) {
	k := start(t, harness)
	widgets, gadgets := k.pop(typeWidgets), k.pop(typeGadgets)
	root := ref(widgets, nameW0)
	k.snapshot(widgets, nameW0)
	edge := edgeTo(root, relUses, graphhistory.SenseInverse)
	k.list(gadgets,
		withFacts(linked("", nameG0, "1", edge), `{"values":[1, 2]}`),
		withFacts(linked("", nameG1, "1", edge), `{"values":[1,2]}`))
	k.flush()
	q := tallyQuery([]graphhistory.Population{widgets, gadgets}, root)
	q.Attribute = "values"
	got := k.tally(q)
	want := []graphhistory.AttributeCount{
		{Value: []byte("[1, 2]"), Count: exactCount(1)},
		{Value: []byte("[1,2]"), Count: exactCount(1)},
	}
	if got.Total != exactCount(len(want)) || !reflect.DeepEqual(got.ByAttribute, want) {
		t.Errorf("recorded array bytes changed or merged: got %+v, want %+v", got.ByAttribute, want)
	}
}

func sentenceTallyRecordedBytes(t T, harness Harness) {
	k := start(t, harness)
	widgets, gadgets := k.pop(typeWidgets), k.pop(typeGadgets)
	root := ref(widgets, nameW0)
	k.snapshot(widgets, nameW0)
	// The values in name order differ both from lexical value order and from frame order.
	neighbour := func(name, value string) graphhistory.Upsert {
		u := linked("", name, "1", edgeTo(root, relOwns, graphhistory.SenseInverse))
		if value != "" {
			u = withFacts(u, `{"ready":`+value+`}`)
		}
		return u
	}
	k.list(gadgets, neighbour("e", "1"), neighbour("b", "null"), neighbour("a", "1"), neighbour("d", "1.0"), neighbour("c", ""))
	k.flush()
	q := tallyQuery([]graphhistory.Population{widgets, gadgets}, root)
	q.Attribute = factReady
	got := k.tally(q)
	const ones = 2
	want := []graphhistory.AttributeCount{
		{Value: []byte("1"), Count: exactCount(ones)}, {Value: []byte("null"), Count: exactCount(1)},
		{Value: nil, Count: exactCount(1)}, {Value: []byte("1.0"), Count: exactCount(1)},
	}
	if !reflect.DeepEqual(got.ByAttribute, want) {
		t.Errorf("groups by recorded bytes in encounter order: got %+v, want %+v", got.ByAttribute, want)
	}
}

func sentenceOneUnresolvedNeighbour(t T, harness Harness) {
	k := start(t, harness)
	widgets, gadgets := k.pop(typeWidgets), k.pop(typeGadgets)
	root, far := ref(widgets, nameW0), ref(gadgets, nameG0)
	allow := []graphhistory.Population{widgets, gadgets}
	k.list(widgets, linked("", nameW0, "1", edgeTo(far, relUses, graphhistory.SenseForward), edgeTo(far, relOwns, graphhistory.SenseForward)))
	k.flush()
	q := tallyQuery(allow, root)
	q.Attribute = factReady
	got := k.tally(q)
	if got.Total != exactCount(1) || len(got.ByAttribute) != 1 || got.ByAttribute[0].Count != exactCount(1) || len(got.ByAttribute[0].Value) != 0 ||
		len(got.ByRelationship) != 1 || got.ByRelationship[0] != groupOf(relOwns, graphhistory.SenseForward, graphhistory.TallyDown, typeGadgets, 1) {
		t.Errorf("one unresolved neighbour, with no fact: %+v", got)
	}
	batch := linkedQuery(allow, []graphhistory.Ref{root}, typeGadgets)
	batch.Attributes = []string{factReady}
	listed := k.linked(batch)
	if len(listed.Roots) != 1 || !listed.Roots[0].Found || listed.Roots[0].Count != exactCount(1) || len(listed.Roots[0].Nodes) != 1 ||
		len(listed.Roots[0].Links) != 1 || listed.Roots[0].Links[0].Relationship != relOwns || listed.Roots[0].Links[0].Target != far {
		t.Fatalf("wanted one neighbour and only its first edge: %+v", listed)
	}
	var hood graphhistory.NeighbourhoodQuery
	hood.Root, hood.Allow, hood.Down, hood.Attributes = root, allow, 1, batch.Attributes
	around, err := k.b.Neighbourhood(k.ctx, hood)
	k.must("Neighbourhood", err)
	if len(around.Nodes) != rootAndNeighbour {
		t.Fatalf("unresolved name missing from neighbourhood: %+v", around)
	}
	for _, node := range []graphhistory.Node{around.Nodes[1], listed.Roots[0].Nodes[0]} {
		if node.Ref != far || !node.Unresolved {
			t.Errorf("not the unresolved neighbour: %+v", node)
		}
		wantFacts(t, "unresolved neighbour", node.Attributes, "{}")
	}
}

func sentenceRootsWithNoState(t T, harness Harness) {
	k := start(t, harness)
	widgets, hidden := k.pop(typeWidgets), k.pop(leak)
	allow := []graphhistory.Population{widgets}
	removed, future, named := ref(widgets, nameW0), ref(widgets, nameW1), ref(widgets, nameW2)
	k.list(widgets, upsert("", nameW0, "1"), linked("", nameW3, "1", edgeTo(named, relUses, graphhistory.SenseForward)))
	k.snapshot(hidden, leak)
	k.settle()
	k.give(widgets, nil, remove("", nameW0))
	at := k.mark()
	k.change(widgets, nameW1, "1")
	k.flush()
	roots := []graphhistory.Ref{removed, future, named, ref(widgets, "absent"), ref(hidden, leak)}
	for _, root := range roots {
		q := tallyQuery(allow, root)
		q.At = at
		if _, err := k.b.Tally(k.ctx, q); !notFound(err) {
			t.Errorf("root %v without state: want not found, got %v", root, err)
		}
	}
	batch := linkedQuery(allow, roots, typeWidgets)
	batch.At = at
	got := k.linked(batch)
	if len(got.Roots) != len(roots) || got.Coverage.Partial || got.Truncation.Truncated || trace(got) {
		t.Fatalf("a missing root affected the batch: %+v", got)
	}
	for i, row := range got.Roots {
		if row.Found || row.Count != exactCount(0) || len(row.Nodes)+len(row.Links) != 0 || !reflect.DeepEqual(row, got.Roots[0]) {
			t.Errorf("root %v must be indistinguishable from a missing one: %+v", roots[i], row)
		}
	}
}

func sentenceCountCoverage(t T, harness Harness) {
	k := start(t, harness)
	widgets, empty, unseen := k.pop(typeWidgets), k.pop(typeGadgets), k.pop("unseen")
	k.snapshot(widgets, nameW0)
	k.list(empty)
	at := k.mark()
	k.change(empty, nameG0, "1")
	k.flush()
	got := k.counts([]graphhistory.Population{empty, unseen, widgets, unseen}, at)
	if !slices.Equal(got.Populations, []graphhistory.PopulationCount{populationWith(widgets, 1)}) || got.Truncation.Truncated {
		t.Errorf("at the earlier instant only the widget was live: %+v", got)
	}
	wantUnobserved(t, got.Coverage, unseen)
}

func sentenceWalkCoverage(t T, harness Harness) {
	k := start(t, harness)
	widgets, gadgets, last, pending := k.pop(typeWidgets), k.pop(typeGadgets), k.pop("last"), k.pop("pending")
	root := ref(widgets, nameW0)
	k.list(widgets, linked("", nameW0, "1", edgeTo(ref(last, nameG0), relUses, graphhistory.SenseForward),
		edgeTo(ref(gadgets, nameG0), relUses, graphhistory.SenseForward)))
	for _, population := range []graphhistory.Population{gadgets, last, pending} {
		k.snapshot(population, nameG0)
	}
	allow := []graphhistory.Population{widgets, gadgets, last, pending}
	batch := linkedQuery(allow, []graphhistory.Ref{root}, gadgets.Type, last.Type)
	batch.PerRoot = 1
	check := func(missing ...graphhistory.Population) {
		t.Helper()
		k.flush()
		wantUnobserved(t, k.tally(tallyQuery(allow, root)).Coverage, missing...)
		wantUnobserved(t, k.linked(batch).Coverage, missing...)
	}
	k.must("Reset", k.b.Reset(pending, graphhistory.ResetStopped))
	check()
	// The last neighbour is counted but past the linked list limit.
	k.must("Reset", k.b.Reset(last, graphhistory.ResetStopped))
	check(last)
	k.must("Reset", k.b.Reset(widgets, graphhistory.ResetStopped))
	check(last, widgets)
}

func wantUnobserved(t T, got graphhistory.Coverage, missing ...graphhistory.Population) {
	t.Helper()
	if got.Partial != (len(missing) != 0) || got.UnobservedTotal != len(missing) || !slices.Equal(got.Unobserved, missing) {
		t.Errorf("coverage %+v, want only %v unobserved", got, missing)
	}
}
