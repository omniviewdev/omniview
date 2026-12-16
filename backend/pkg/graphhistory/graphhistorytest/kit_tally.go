package graphhistorytest

import (
	"maps"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

const (
	sentenceTallyGroups = "tally: the first hop groups by relationship, sense, direction, far type and the recorded value or its absence"
	sentenceTallyWalk   = "tally: a deeper walk counts each reached resource once, never the root, and never changes direction"
	sentenceTallyBound  = "tally: a walk counts past the node limit and a breakdown by fact or a deeper walk has its own bound"
	relPeers            = "peers"
)

func tallyQuery(allow []graphhistory.Population, root graphhistory.Ref) graphhistory.TallyQuery {
	return graphhistory.TallyQuery{Root: root, At: "", Up: 1, Down: 1, Relationships: nil, Kinds: nil, Attribute: "", Allow: allow}
}

func (k *kit) tally(q graphhistory.TallyQuery) graphhistory.TallyResult {
	k.t.Helper()
	result, err := k.b.Tally(k.ctx, q)
	k.must("Tally", err)
	return result
}

func groupOf(relationship string, sense graphhistory.Sense, direction graphhistory.TallyDirection, kind string, n int) graphhistory.RelationshipCount {
	return graphhistory.RelationshipCount{Relationship: relationship, Sense: sense, Direction: direction, Kind: kind, Count: exactCount(n)}
}

const (
	// Cross a page of work, not a seam result limit. The page boundary must not affect an answer.
	fanoutPage            = 10_000
	sentenceTailSenses    = "tally: inverse and symmetric tails keep their senses after ten thousand forward edges"
	sentenceParallelEdges = "tally: thousands of labels to one unresolved name count once across the whole walk"
	sentenceWholeLevel    = "tally: finish the first hop before assigning groups at the next level"
	sentenceCutLevel      = "tally: a cut deep walk never adds a group absent from the complete walk"
)

// parallelEdges names one neighbour through distinct labels, already in label order.
func parallelEdges(far graphhistory.Ref, n int) []graphhistory.Edge {
	edges := make([]graphhistory.Edge, n)
	for i := range edges {
		edges[i] = edgeTo(far, relOwns, graphhistory.SenseForward)
		edges[i].Label = numbered("label", graphhistory.MaxCountScan+i)
	}
	return edges
}

func sentenceLargeWalkSenses(t T, harness Harness) {
	k := start(t, harness)
	widgets, gadgets := k.pop(typeWidgets), k.pop(typeGadgets)
	allow := []graphhistory.Population{widgets, gadgets}
	root, peer := ref(widgets, nameW0), ref(gadgets, "z-peer")
	edges := make([]graphhistory.Edge, fanoutPage, fanoutPage+linksOfOwner)
	for i := range edges {
		edges[i] = edgeTo(ref(gadgets, numbered("g", fanoutPage+i)), relUses, graphhistory.SenseForward)
	}
	edges = append(edges, edgeTo(ref(gadgets, "z-inverse"), relUses, graphhistory.SenseInverse))
	k.list(widgets, linked("", root.Name, "1", edges...))
	k.snapshot(gadgets, peer.Name)
	k.flush()
	q := tallyQuery(allow, root)
	forward := groupOf(relUses, graphhistory.SenseForward, graphhistory.TallyDown, typeGadgets, fanoutPage)
	inverse := groupOf(relUses, graphhistory.SenseInverse, graphhistory.TallyUp, typeGadgets, 1)
	k.wantExactGroups(q, forward, inverse)
	edges = append(edges, edgeTo(peer, relUses, graphhistory.SenseSymmetric))
	k.give(widgets, []graphhistory.Upsert{linked("", root.Name, "2", edges...)})
	k.flush()
	symmetric := groupOf(relUses, graphhistory.SenseSymmetric, graphhistory.TallyDown, typeGadgets, 1)
	k.wantExactGroups(q, forward, symmetric, inverse)
	q.Down = 0
	symmetric.Direction = graphhistory.TallyUp
	k.wantExactGroups(q, inverse, symmetric)
	q.Root, symmetric.Kind = peer, typeWidgets
	k.wantExactGroups(q, symmetric)
	q.Up, q.Down, symmetric.Direction = 0, 1, graphhistory.TallyDown
	k.wantExactGroups(q, symmetric)
}

func (k *kit) wantExactGroups(q graphhistory.TallyQuery, groups ...graphhistory.RelationshipCount) {
	k.t.Helper()
	total := 0
	for _, group := range groups {
		total += group.Count.N
	}
	got := k.tally(q)
	if got.Total != exactCount(total) || got.Truncation.Truncated || !slices.Equal(got.ByRelationship, groups) {
		k.t.Errorf("groups from %v (up %d, down %d): got %+v, want %+v", q.Root, q.Up, q.Down, got, groups)
	}
}

func sentenceOneNameManyLabels(t T, harness Harness) {
	k := start(t, harness)
	widgets, gadgets := k.pop(typeWidgets), k.pop(typeGadgets)
	root, far := ref(widgets, nameW0), ref(gadgets, nameG0)
	allow := []graphhistory.Population{widgets, gadgets}
	q := tallyQuery(allow, root)
	batch := linkedQuery(allow, []graphhistory.Ref{root}, typeGadgets)
	edges := parallelEdges(far, graphhistory.MaxCount+fanoutPage)
	for _, n := range []int{fanoutPage + 1, len(edges)} {
		k.list(widgets, linked("", root.Name, numbered("revision", n), edges[:n]...))
		k.flush()
		k.wantExactGroups(q, groupOf(relOwns, graphhistory.SenseForward, graphhistory.TallyDown, typeGadgets, 1))
		q.Attribute = factReady
		got := k.tally(q)
		if got.Total != exactCount(1) || got.Truncation.Truncated || len(got.ByAttribute) != 1 ||
			len(got.ByAttribute[0].Value) != 0 || got.ByAttribute[0].Count != got.Total ||
			len(got.ByRelationship) != 1 || got.ByRelationship[0].Count != got.Total {
			t.Errorf("%d labels must partition a total of one: %+v", n, got)
		}
		q.Attribute = ""
		listed := k.linked(batch)
		if len(listed.Roots) != 1 || listed.Roots[0].Count != exactCount(1) || len(listed.Roots[0].Nodes) != 1 ||
			!listed.Roots[0].Nodes[0].Unresolved || len(listed.Roots[0].Links) != 1 || listed.Roots[0].Links[0].Label != edges[0].Label || listed.Truncation.Truncated {
			t.Errorf("%d labels must give a single linked neighbour: %+v", n, listed)
		}
		if counts := k.counts(allow, ""); !slices.Equal(counts.Populations, []graphhistory.PopulationCount{populationWith(widgets, 1)}) || counts.Truncation.Truncated {
			t.Errorf("only the holder has live state: %+v", counts)
		}
	}
}

func sentenceFinishLevelBeforeExpanding(t T, harness Harness) {
	k := start(t, harness)
	widgets, gadgets := k.pop(typeWidgets), k.pop(typeGadgets)
	root, x, y := ref(widgets, nameW0), ref(gadgets, "x"), ref(gadgets, "y")
	edges := parallelEdges(x, fanoutPage+1)
	edges[fanoutPage].Target = y
	k.list(widgets, linked("", root.Name, "1", edges...))
	k.list(gadgets, linked("", x.Name, "1", edgeTo(y, relUses, graphhistory.SenseForward)), upsert("", y.Name, "1"))
	k.flush()
	q := tallyQuery([]graphhistory.Population{widgets, gadgets}, root)
	q.Up, q.Down = 0, twoLevels
	k.wantExactGroups(q, groupOf(relOwns, graphhistory.SenseForward, graphhistory.TallyDown, typeGadgets, linksOfOwner))
}

func sentenceCutOnlyRealGroups(t T, harness Harness) {
	k := start(t, harness)
	widgets, gadgets := k.pop(typeWidgets), k.pop(typeGadgets)
	root, x, y := ref(widgets, nameW0), ref(gadgets, "a"), ref(gadgets, "z")
	// x is first and y last. Expanding x early would put y in the uses group. In the
	// complete walk every one of the neighbours, including y, was reached by owns.
	edges := make([]graphhistory.Edge, fanoutPage+1)
	edges[0], edges[fanoutPage] = edgeTo(x, relOwns, graphhistory.SenseForward), edgeTo(y, relOwns, graphhistory.SenseForward)
	for i := 1; i < fanoutPage; i++ {
		edges[i] = edgeTo(ref(gadgets, numbered("g", fanoutPage+i)), relOwns, graphhistory.SenseForward)
	}
	k.list(widgets, linked("", root.Name, "1", edges...))
	k.list(gadgets, linked("", x.Name, "1", edgeTo(y, relUses, graphhistory.SenseForward)), upsert("", y.Name, "1"))
	k.flush()
	q := tallyQuery([]graphhistory.Population{widgets, gadgets}, root)
	q.Up = 0
	group := groupOf(relOwns, graphhistory.SenseForward, graphhistory.TallyDown, typeGadgets, len(edges))
	k.wantExactGroups(q, group)
	q.Down = twoLevels
	got := k.tally(q)
	group.Count = graphhistory.Count{N: graphhistory.MaxTally, AtLeast: true}
	if got.Total != group.Count || !scanCut(got.Truncation) || !slices.Equal(got.ByRelationship, []graphhistory.RelationshipCount{group}) {
		t.Errorf("a truncated prefix cannot introduce a second-hop group: %+v", got)
	}
}

func sentenceTallyFirstHop(t T, harness Harness) {
	k := start(t, harness)
	widgets, gadgets := k.pop(typeWidgets), k.pop(typeGadgets)
	root := ref(widgets, nameW0)
	k.list(widgets,
		linked("", nameW0, "1", edgeTo(ref(gadgets, "g-2"), relUses, graphhistory.SenseForward)),
		withFacts(linked("", nameW1, "1", edgeTo(root, relUses, graphhistory.SenseForward)), lastFacts),
		linked("", nameW2, "1", edgeTo(root, relPeers, graphhistory.SenseSymmetric)))
	k.list(gadgets,
		withFacts(linked("", nameG0, "1", edgeTo(root, relOwns, graphhistory.SenseInverse)), firstFacts),
		withFacts(linked("", nameG1, "1", edgeTo(root, relOwns, graphhistory.SenseInverse)), lastFacts),
		upsert("", "g-2", "1"))
	q := tallyQuery([]graphhistory.Population{widgets, gadgets}, root)
	q.At, q.Attribute = k.mark(), factReady
	k.give(gadgets, nil, remove("", nameG0))
	k.flush()
	want := []graphhistory.RelationshipCount{
		groupOf(relOwns, graphhistory.SenseInverse, graphhistory.TallyDown, typeGadgets, linksOfOwner),
		groupOf(relUses, graphhistory.SenseForward, graphhistory.TallyDown, typeGadgets, 1),
		groupOf(relPeers, graphhistory.SenseSymmetric, graphhistory.TallyDown, typeWidgets, 1),
		groupOf(relUses, graphhistory.SenseForward, graphhistory.TallyUp, typeWidgets, 1),
	}
	got := k.tally(q)
	const neighbours, ready, missing = 5, 2, 2
	if got.Total != exactCount(neighbours) || got.Truncation.Truncated || !slices.Equal(got.ByRelationship, want) {
		t.Errorf("first hop: got %+v, want %+v", got, want)
	}
	values := make(map[string]graphhistory.Count)
	for _, group := range got.ByAttribute {
		values[string(group.Value)] = group.Count
	}
	byValue := map[string]graphhistory.Count{"false": exactCount(1), "true": exactCount(ready), "": exactCount(missing)}
	if len(got.ByAttribute) != len(byValue) || !maps.Equal(values, byValue) {
		t.Errorf("breakdown by fact: got %+v, want %+v", got.ByAttribute, byValue)
	}
	q.Kinds, q.Relationships, q.Attribute = []string{typeGadgets}, []string{relUses}, ""
	if got = k.tally(q); got.Total != exactCount(1) || !slices.Equal(got.ByRelationship, want[1:2]) || len(got.ByAttribute) != 0 {
		t.Errorf("a tally limited by kind and relationship counted the wrong neighbours: %+v", got)
	}
}

func sentenceTallyDeeper(t T, harness Harness) {
	k := start(t, harness)
	widgets, gadgets, allow := k.senseWorld()
	root, other := ref(widgets, nameW0), ref(widgets, nameW1)
	// A diamond, a cycle back to the root, and a resource reached only by turning around.
	k.give(gadgets, []graphhistory.Upsert{linked("", nameG1, "2", edgeTo(root, relOwns, graphhistory.SenseInverse),
		edgeTo(other, relUses, graphhistory.SenseForward), edgeTo(root, relUses, graphhistory.SenseForward))})
	k.give(widgets, []graphhistory.Upsert{linked("", nameW2, "1", edgeTo(ref(gadgets, nameG0), relUses, graphhistory.SenseForward))})
	k.flush()
	q := tallyQuery(allow, root)
	q.Down, q.Up = twoLevels, 0
	want := []graphhistory.RelationshipCount{
		groupOf(relOwns, graphhistory.SenseInverse, graphhistory.TallyDown, typeGadgets, linksOfOwner),
		groupOf(relUses, graphhistory.SenseForward, graphhistory.TallyDown, typeWidgets, 1),
	}
	got := k.tally(q)
	if got.Total != exactCount(threeNodes) || !slices.Equal(got.ByRelationship, want) || got.Truncation.Truncated {
		t.Errorf("the two-hop tally: got %+v, want %+v", got, want)
	}
	q.Root, q.Up, q.Down = other, twoLevels, 0
	got = k.tally(q)
	const bothPairs = 4
	if got.Total != exactCount(bothPairs) || got.Truncation.Truncated {
		t.Errorf("the walk back up from the common target must count both gadgets and both widgets: %+v", got)
	}
}

func sentenceTallyLimits(t T, harness Harness) {
	k := start(t, harness)
	widgets, gadgets := k.pop(typeWidgets), k.pop(typeGadgets)
	allow := []graphhistory.Population{widgets, gadgets}
	root := ref(widgets, nameW0)
	k.snapshot(widgets, nameW0)
	owned := func(i int) graphhistory.Upsert {
		return linked("", numbered("g", i), "1", edgeTo(root, relOwns, graphhistory.SenseInverse))
	}
	resources := make([]graphhistory.Upsert, graphhistory.MaxTally)
	for i := range resources {
		resources[i] = owned(i)
	}
	k.list(gadgets, resources...)
	k.list(k.pop(leak), linked("", leak, "1", edgeTo(root, relOwns, graphhistory.SenseInverse)))
	k.flush()
	q := tallyQuery(allow, root)
	q.Attribute = factReady
	if got := k.tally(q); got.Total != exactCount(graphhistory.MaxTally) || got.Truncation.Truncated {
		t.Errorf("a tally at its bound is exact: %+v", got)
	}
	k.give(gadgets, []graphhistory.Upsert{owned(graphhistory.MaxTally)})
	k.flush()
	cut := graphhistory.Count{N: graphhistory.MaxTally, AtLeast: true}
	got := k.tally(q)
	if got.Total != cut || len(got.ByAttribute) != 1 || got.ByAttribute[0].Count != cut || len(got.ByRelationship) != 1 ||
		got.ByRelationship[0].Count != cut || !got.Truncation.Truncated || !slices.Contains(got.Truncation.Causes, graphhistory.CauseScan) {
		t.Errorf("a tally by a fact past the bound must name the cut and give lower bounds: %+v", got)
	}
	q.Attribute, q.Down = "", twoLevels
	if got = k.tally(q); got.Total != cut || !got.Truncation.Truncated {
		t.Errorf("a deeper tally past its bound: %+v", got)
	}
	q.Down = 1
	want := exactCount(graphhistory.MaxTally + 1)
	if got = k.tally(q); got.Total != want || got.Truncation.Truncated {
		t.Errorf("the same first hop without facts is exact: %+v", got)
	}
	batch := linkedQuery(allow, []graphhistory.Ref{root}, typeGadgets)
	batch.PerRoot = graphhistory.MaxLinkedPerRoot
	listed := k.linked(batch)
	if len(listed.Roots) != 1 || listed.Roots[0].Count != want || len(listed.Roots[0].Nodes) != batch.PerRoot {
		t.Errorf("the linked count is independent of the list and the walk's node bound: %+v", listed.Roots)
	}
}
