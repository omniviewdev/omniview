package graphhistorytest

import (
	"slices"
	"strconv"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

// senseWorld records the resources that the sentences of sense and of relationships read: widgets w-0 and w-1, and gadgets g-0 and g-1 that
// w-0 owns, one of which uses w-1. A resource that is owned holds the edge, stored from it to its owner, and the relationship reads from
// the owner: the edge is inverse. A resource that uses another holds the edge that reads from it.
func (k *kit) senseWorld() (graphhistory.Population, graphhistory.Population, []graphhistory.Population) {
	widgets, gadgets := k.pop(typeWidgets), k.pop("gadgets")
	w0, w1 := ref(widgets, nameW0), ref(widgets, nameW1)
	k.list(widgets, upsert("", nameW0, "1"), upsert("", nameW1, "1"))
	k.list(gadgets, linked("", nameG0, "1", edgeTo(w0, relOwns, graphhistory.SenseInverse), edgeTo(w1, "uses", graphhistory.SenseForward)),
		linked("", nameG1, "1", edgeTo(w0, relOwns, graphhistory.SenseInverse)))
	k.flush()
	return widgets, gadgets, []graphhistory.Population{widgets, gadgets}
}

func sentenceHistoryPages(t T, harness Harness) {
	k := start(t, harness)
	a := k.pop(typeWidgets)
	allow := []graphhistory.Population{a}
	k.snapshot(a, nameW0)
	k.settle()
	for revision := 2; revision <= 5; revision++ {
		k.change(a, nameW0, strconv.Itoa(revision))
		k.settle()
	}
	whole := k.history(allow, a, nameW0)
	wantList(t, "the versions of a resource, newest first", revisions(whole.Versions), []string{"5", "4", "3", "2", "1"})
	checkChain(t, whole.Versions)

	// A page at a time, following the cursor, holds every version once.
	var paged []graphhistory.Version
	cursor := ""
	for range attempts {
		page, err := k.b.History(k.ctx, graphhistory.HistoryQuery{Node: ref(a, nameW0), From: "", To: "", Limit: pageOfTwo, Cursor: cursor, Allow: allow})
		k.must("History", err)
		if len(page.Versions) > pageOfTwo {
			t.Errorf("a page of two versions holds %d", len(page.Versions))
		}
		paged = append(paged, page.Versions...)
		if cursor = page.Next; cursor == "" {
			break
		}
	}
	if cursor != "" {
		t.Errorf("the pages of a history did not end in %d pages", attempts)
	}
	wantList(t, "the versions of the pages, followed to the last", revisions(paged), []string{"5", "4", "3", "2", "1"})

	// A window holds the versions that were current in it: the end of the window is not part of it, and nor is the instant a version ended.
	from, to := whole.Versions[2].From, whole.Versions[0].From
	windowed, err := k.b.History(k.ctx, graphhistory.HistoryQuery{Node: ref(a, nameW0), From: from, To: to, Limit: pageSize, Cursor: "", Allow: allow})
	k.must("History of a window", err)
	wantList(t, "the versions of a window", revisions(windowed.Versions), []string{"4", "3"})
}

// revisions lists the revision that each version holds, in the order of the versions.
func revisions(versions []graphhistory.Version) []string {
	revisions := make([]string, len(versions))
	for i, version := range versions {
		revisions[i] = version.Labels[labelRev]
	}
	return revisions
}

// checkChain says that the versions that are newest first replace each other: each ended when the one before it began, for a reason that
// says it was changed, and the newest is still current.
func checkChain(t T, versions []graphhistory.Version) {
	t.Helper()
	for i, version := range versions {
		if i == 0 {
			if version.To != "" || version.EndReason != "" {
				t.Errorf("the newest version has ended: %v", version)
			}
			continue
		}
		if version.To != versions[i-1].From || version.EndReason != graphhistory.EndChanged {
			t.Errorf("version %d ended at %q for %q, and the version that replaced it began at %q", i, version.To, version.EndReason, versions[i-1].From)
		}
	}
}

func sentenceHistoryIncarnation(t T, harness Harness) {
	k := start(t, harness)
	a := k.pop(typeWidgets)
	allow := []graphhistory.Population{a}
	k.list(a, incarnate(upsert("", nameW0, "1"), "object-0"), upsert("", nameW1, "1"))
	k.settle()
	versionsOf := func(name string) []graphhistory.Version { return k.history(allow, a, name).Versions }

	// An upsert that names no incarnation makes no claim about the object: one that says what the live version says opens no version, and one
	// that changes it opens a version of the object that the live one is of.
	k.change(a, nameW0, "1")
	k.settle()
	if got := versionsOf(nameW0); len(got) != 1 {
		t.Errorf("an upsert that names no incarnation and says what the live version says left %d versions, and not one: %v", len(got), got)
	}
	k.change(a, nameW0, "2")
	k.settle()
	if got := versionsOf(nameW0); len(got) != twoVersions || got[0].Incarnation != "object-0" || got[1].EndReason != graphhistory.EndChanged {
		t.Errorf("an upsert that names no incarnation and changes a resource did not open a version of the object it was: %v", got)
	}

	// An incarnation that differs from the one that the live version names is another object under the same name: it recreates the resource,
	// whether or not anything else changed.
	k.give(a, []graphhistory.Upsert{incarnate(upsert("", nameW0, "2"), "object-1")})
	k.settle()
	if got := versionsOf(nameW0); len(got) != threeVersions || got[0].Incarnation != "object-1" || got[1].EndReason != graphhistory.EndRecreated {
		t.Errorf("an incarnation that differs from the one the resource had did not recreate it: %v", got)
	}

	// A version that names none, and an upsert that says the same of it and names one: the version is of that object, and opens no other.
	// The object it is now of is the one that a later incarnation is compared with.
	k.give(a, []graphhistory.Upsert{incarnate(upsert("", nameW1, "1"), "object-2")})
	k.settle()
	if got := versionsOf(nameW1); len(got) != 1 || got[0].Incarnation != "object-2" {
		t.Errorf("an upsert that names an incarnation and says what a version that names none says opened a version, or left it unclaimed: %v", got)
	}
	k.give(a, []graphhistory.Upsert{incarnate(upsert("", nameW1, "1"), "object-3")})
	k.settle()
	if got := versionsOf(nameW1); len(got) != twoVersions || got[1].EndReason != graphhistory.EndRecreated {
		t.Errorf("an incarnation that differs from the one a version took did not recreate the resource: %v", got)
	}
}

func sentenceNeighbourhoodSense(t T, harness Harness) {
	k := start(t, harness)
	widgets, gadgets, allow := k.senseWorld()
	w0, w1, g0 := ref(widgets, nameW0), ref(widgets, nameW1), ref(gadgets, nameG0)
	wantReached(t, "down from the owner", k.neighbourhood(allow, w0, 0, 1), map[string]int{nameW0: 0, nameG0: 1, nameG1: 1})
	wantReached(t, "up from the owner", k.neighbourhood(allow, w0, 1, 0), map[string]int{nameW0: 0})
	wantReached(t, "up from what is owned", k.neighbourhood(allow, g0, 1, 0), map[string]int{nameG0: 0, nameW0: -1})
	wantReached(t, "down from what uses", k.neighbourhood(allow, g0, 0, 1), map[string]int{nameG0: 0, nameW1: 1})
	wantReached(t, "down two levels from the owner", k.neighbourhood(allow, w0, 0, twoLevels), map[string]int{nameW0: 0, nameG0: 1, nameG1: 1, nameW1: twoLevels})
	wantReached(t, "up two levels from what is used", k.neighbourhood(allow, w1, twoLevels, 0), map[string]int{nameW1: 0, nameG0: -1, nameW0: -twoLevels})
	wantReached(t, "both ways from what is owned and uses", k.neighbourhood(allow, g0, 1, 1), map[string]int{nameG0: 0, nameW0: -1, nameW1: 1})

	// A link is returned as it is stored, from the resource that holds it, and says which way its relationship reads.
	links := k.neighbourhood(allow, w0, 0, 1).Links
	if len(links) != linksOfOwner {
		t.Errorf("the owner has %d links to what it owns, and not 2", len(links))
	}
	for _, link := range links {
		if link.Target != w0 || link.Source.Type != typeGadgets || link.Relationship != relOwns || link.Sense != graphhistory.SenseInverse || link.To != "" {
			t.Errorf("a link of an owner is not the edge its gadget holds, stored to the owner and reading from it: %v", link)
		}
	}
}

func sentenceNeighbourhoodRelationships(t T, harness Harness) {
	k := start(t, harness)
	widgets, gadgets, allow := k.senseWorld()
	w0, g0 := ref(widgets, nameW0), ref(gadgets, nameG0)
	wantReached(t, "only what is used, from what uses", k.neighbourhood(allow, g0, 1, twoLevels, "uses"), map[string]int{nameG0: 0, nameW1: 1})
	wantReached(t, "only what is owned, up from what is owned", k.neighbourhood(allow, g0, 1, 0, relOwns), map[string]int{nameG0: 0, nameW0: -1})
	wantReached(t, "only what is used, from the owner", k.neighbourhood(allow, w0, twoLevels, twoLevels, "uses"), map[string]int{nameW0: 0})
	wantReached(
		t, "what is used and what is owned", k.neighbourhood(allow, w0, 0, twoLevels, "uses", relOwns),
		map[string]int{nameW0: 0, nameG0: 1, nameG1: 1, nameW1: twoLevels},
	)
	wantReached(t, "a relationship that nothing is stored under", k.neighbourhood(allow, w0, twoLevels, twoLevels, "never-stored"), map[string]int{nameW0: 0})
}

// hasCause reports whether the truncation of an answer names a bound.
func hasCause(truncation graphhistory.Truncation, cause graphhistory.Cause) bool {
	return truncation.Truncated && slices.Contains(truncation.Causes, cause)
}

func sentenceNeighbourhoodBounds(t T, harness Harness) {
	k := start(t, harness)
	widgets, gadgets := k.pop(typeWidgets), k.pop("gadgets")
	allow := []graphhistory.Population{widgets, gadgets}
	w0, w1 := ref(widgets, nameW0), ref(widgets, nameW1)
	const star = 5
	owned := make([]graphhistory.Upsert, star)
	for i := range owned {
		owned[i] = linked("", numbered("g", i), "1", edgeTo(w0, relOwns, graphhistory.SenseInverse))
	}
	owned[0] = linked("", nameG0, "1", edgeTo(w0, relOwns, graphhistory.SenseInverse), edgeTo(w1, "uses", graphhistory.SenseForward))
	k.list(widgets, upsert("", nameW0, "1"), upsert("", nameW1, "1"))
	k.list(gadgets, owned...)
	k.flush()

	// A walk that stops short of a resource that a relationship names says that the depth cut it.
	short := k.neighbourhood(allow, w0, 0, 1)
	wantReached(t, "one level of a star", short, map[string]int{nameW0: 0, nameG0: 1, nameG1: 1, "g-2": 1, "g-3": 1, "g-4": 1})
	if !hasCause(short.Truncation, graphhistory.CauseDepth) {
		t.Errorf("a walk that left a resource out for its depth says %v", short.Truncation)
	}
	if len(short.Links) != star {
		t.Errorf("a walk of one level of a star holds %d links, and not %d", len(short.Links), star)
	}
	// A walk that reaches everything is complete.
	whole := k.neighbourhood(allow, w0, 0, twoLevels)
	if whole.Truncation.Truncated || len(whole.Nodes) != star+2 {
		t.Errorf("a walk that reached every resource holds %d nodes, and says %v", len(whole.Nodes), whole.Truncation)
	}
	// A walk that holds the most nodes it may says that the bound on nodes cut it.
	result, err := k.b.Neighbourhood(k.ctx, graphhistory.NeighbourhoodQuery{Root: w0, At: "", Up: 0, Down: twoLevels, Relationships: nil, MaxNodes: threeNodes, Allow: allow})
	k.must("Neighbourhood", err)
	if len(result.Nodes) != threeNodes || !hasCause(result.Truncation, graphhistory.CauseNodes) {
		t.Errorf("a walk of at most 3 nodes holds %d, and says %v", len(result.Nodes), result.Truncation)
	}
	checkLinks(t, "a walk of at most 3 nodes", result)

	// What the walk down did not reach for its depth the walk up may have: where the two meet round a ring, the answer lacks no resource, and the depth cut nothing.
	const ringSize = 3
	cycles := k.pop("cycles")
	ring := make([]graphhistory.Upsert, ringSize)
	for i := range ring {
		ring[i] = linked("", numbered("c", i), "1", edgeTo(ref(cycles, numbered("c", (i+1)%ringSize)), relUses, graphhistory.SenseForward))
	}
	k.list(cycles, ring...)
	k.flush()
	around := k.neighbourhood(append(slices.Clone(allow), cycles), ref(cycles, "c-0"), 1, 1)
	wantReached(t, "a ring that the walk follows both ways", around, map[string]int{"c-0": 0, "c-1": 1, "c-2": -1})
	if around.Truncation.Truncated {
		t.Errorf("a walk that reached every resource of a ring says %v", around.Truncation)
	}
}

// cutMembers are the resources of a kind of a case, each tied to the root.
func cutMembers(root graphhistory.Ref, kind CutKind) []graphhistory.Upsert {
	sense := graphhistory.SenseForward
	if kind.Down {
		sense = graphhistory.SenseInverse
	}
	members := make([]graphhistory.Upsert, kind.Have)
	for i := range members {
		edges := []graphhistory.Edge{edgeTo(root, relUses, sense)}
		for extra := 1; extra < kind.Edges; extra++ {
			edges = append(edges, edgeTo(root, numbered("also", extra), sense))
		}
		members[i] = linked("", numbered("m", i), "1", edges...)
	}
	return members
}

func sentenceNeighbourhoodSharesItsCut(t T, harness Harness) {
	for _, c := range CutCases() {
		k := start(t, harness)
		roots := k.pop(typeWidgets)
		root, allow := ref(roots, nameW0), []graphhistory.Population{roots}
		k.list(roots, upsert("", nameW0, "1"))
		want, total := make(map[string]int), 1
		for _, kind := range c.Kinds {
			population := k.pop(kind.Type)
			allow = append(allow, population)
			k.list(population, cutMembers(root, kind)...)
			want[kind.Type], total = kind.Kept, total+kind.Have
		}
		k.flush()
		result, err := k.b.Neighbourhood(k.ctx, graphhistory.NeighbourhoodQuery{Root: root, At: "", Up: 1, Down: 1, Relationships: nil, Links: false, Weak: false, Beyond: false, Attributes: nil, MaxNodes: c.MaxNodes, Allow: allow})
		k.must("Neighbourhood", err)
		got := make(map[string]int)
		for i := range result.Nodes {
			got[result.Nodes[i].Ref.Type]++
		}
		for _, kind := range c.Kinds {
			if got[kind.Type] != want[kind.Type] {
				t.Errorf("%s: the answer holds %d of %d %s, and not %d", c.Name, got[kind.Type], kind.Have, kind.Type, want[kind.Type])
			}
		}
		tied := make(map[graphhistory.Ref]bool)
		for i := range result.Links {
			tied[result.Links[i].Source], tied[result.Links[i].Target] = true, true
		}
		if len(tied) != len(result.Nodes) {
			t.Errorf("%s: %d of %d resources of the answer have a link", c.Name, len(tied), len(result.Nodes))
		}
		if hasCause(result.Truncation, graphhistory.CauseNodes) != (total > c.MaxNodes) {
			t.Errorf("%s: the answer says %v", c.Name, result.Truncation)
		}
	}
}

func sentenceNeighbourhoodStates(t T, harness Harness) {
	k := start(t, harness)
	widgets, gadgets := k.pop(typeWidgets), k.pop("gadgets")
	allow := []graphhistory.Population{widgets, gadgets}
	w1, g0 := ref(widgets, nameW1), ref(gadgets, nameG0)
	ghost := ref(widgets, "w-ghost")
	k.list(widgets, incarnate(upsert("", nameW0, "1"), "u0"), incarnate(upsert("", nameW1, "1"), "u1"))
	k.list(gadgets, linked("", nameG0, "1", edgeTo(w1, "uses", graphhistory.SenseForward), edgeTo(ghost, "uses", graphhistory.SenseForward)))
	k.settle()
	before := k.b.Clock()

	// A relationship that names a resource that was never listed is an unresolved node, which stands as its name does now.
	nodes := nodesOf(k.neighbourhood(allow, g0, 0, 1))
	wantNode(t, "a resource that is listed", nodes[w1], false, graphhistory.NodeLive, "u1")
	wantNode(t, "a resource that only a relationship names", nodes[ghost], true, graphhistory.NodeRemoved, "")

	// A resource that was removed stands removed, and is unresolved now: it has no state to return. As of before, it had one.
	k.pass()
	k.give(widgets, nil, graphhistory.Remove{Scope: "", Name: nameW1, Incarnation: "u1", EventTime: ""})
	k.settle()
	wantNode(t, "a resource that was removed", nodesOf(k.neighbourhood(allow, g0, 0, 1))[w1], true, graphhistory.NodeRemoved, "")
	wantNode(t, "a resource as it was before it was removed", nodesOf(k.neighbourhoodAt(allow, g0, before, 0, 1))[w1], false, graphhistory.NodeRemoved, "u1")

	// A name that holds another object now is historical in what was read of the past.
	k.give(widgets, []graphhistory.Upsert{incarnate(upsert("", nameW1, "1"), "u2")})
	k.settle()
	wantNode(t, "an object that replaced the one that was removed", nodesOf(k.neighbourhood(allow, g0, 0, 1))[w1], false, graphhistory.NodeLive, "u2")
	wantNode(t, "an object as it was before another took its name", nodesOf(k.neighbourhoodAt(allow, g0, before, 0, 1))[w1], false, graphhistory.NodeHistorical, "u1")
}

// nodesOf returns the nodes of a neighbourhood by the resource they are.
func nodesOf(result graphhistory.NeighbourhoodResult) map[graphhistory.Ref]graphhistory.Node {
	nodes := make(map[graphhistory.Ref]graphhistory.Node, len(result.Nodes))
	for _, node := range result.Nodes {
		nodes[node.Ref] = node
	}
	return nodes
}

// wantNode says how a node must stand: whether only a relationship names it, how its name stands now, and the incarnation it had.
func wantNode(t T, what string, node graphhistory.Node, unresolved bool, state graphhistory.NodeState, incarnation string) {
	t.Helper()
	if node.Unresolved != unresolved || node.State != state || node.Incarnation != incarnation {
		t.Errorf("%s: the node is unresolved %t, %q now, with incarnation %q; it must be unresolved %t, %q, with %q",
			what, node.Unresolved, node.State, node.Incarnation, unresolved, state, incarnation)
	}
}
