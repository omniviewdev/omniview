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
