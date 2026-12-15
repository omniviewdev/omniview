package graphhistorytest

import (
	"errors"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

// The instants that the worlds of the sentences about walks mark, by number, and the resources of the world of paths, by number.
const (
	step0 = iota
	step1
	step2
	step3
	step4
)

const (
	n0 = iota
	n1
	n2
	n3
	n4
	n5
	// pathNodes is how many resources the world of paths holds.
	pathNodes
)

// diff reads what differs around a resource, a level up and a level down, between two instants.
func (k *kit) diff(allow []graphhistory.Population, root graphhistory.Ref, from, to graphhistory.Instant, links bool) graphhistory.DiffResult {
	k.t.Helper()
	result, err := k.b.Diff(k.ctx, graphhistory.DiffQuery{
		Root: root, Up: 1, Down: 1, Relationships: nil, Links: links, From: from, To: to, Allow: allow,
	})
	k.must("Diff", err)
	return result
}

// netWorld is four widgets and the changes that are given to them, so that a diff of two of its instants has something to say and something to leave out.
// marks[i] is an instant after the i-th step and before the next:
//
//	0: w-0 owns w-1.
//	1: w-0 is modified, and owns w-2 as well, which is added.
//	2: w-0 is modified again, and owns w-3, which is added.
//	3: w-0 is what it was at 1, and owns no w-3, which is removed.
//	4: w-1 is removed, and w-0 owns it no more.
//
// Between marks[1] and marks[3] a resource and a relationship begin and end, and a resource changes and changes back.
type netWorld struct {
	k     *kit
	allow []graphhistory.Population
	root  graphhistory.Ref
	marks []graphhistory.Instant
}

func (k *kit) netWorld() *netWorld {
	widgets := k.pop(typeWidgets)
	w0, w1, w2, w3 := ref(widgets, nameW0), ref(widgets, nameW1), ref(widgets, nameW2), ref(widgets, nameW3)
	owner := func(revision string, owned ...graphhistory.Ref) graphhistory.Upsert {
		edges := make([]graphhistory.Edge, len(owned))
		for i, target := range owned {
			edges[i] = edgeTo(target, relOwns, graphhistory.SenseForward)
		}
		return linked("", nameW0, revision, edges...)
	}
	k.list(widgets, owner("1", w1), upsert("", nameW1, "1"))
	world := &netWorld{k: k, allow: []graphhistory.Population{widgets}, root: w0, marks: []graphhistory.Instant{k.mark()}}
	for _, step := range []struct {
		upserts []graphhistory.Upsert
		removes []graphhistory.Remove
	}{
		{[]graphhistory.Upsert{owner("2", w1, w2), upsert("", nameW2, "1")}, nil},
		{[]graphhistory.Upsert{owner("3", w1, w2, w3), upsert("", nameW3, "1")}, nil},
		{[]graphhistory.Upsert{owner("2", w1, w2)}, []graphhistory.Remove{remove("", nameW3)}},
		{[]graphhistory.Upsert{owner("2", w2)}, []graphhistory.Remove{remove("", nameW1)}},
	} {
		k.give(widgets, step.upserts, step.removes...)
		world.marks = append(world.marks, k.mark())
	}
	return world
}

func sentenceDiffIsTheNet(t T, harness Harness) {
	w := start(t, harness).netWorld()
	diff := func(from, to int) graphhistory.DiffResult {
		return w.k.diff(w.allow, w.root, w.marks[from], w.marks[to], false)
	}

	began := diff(step0, step1)
	wantList(t, "the resources that differ between two instants", nodeEntries(began.Nodes), []string{entryAddedW2, entryModifiedW0})
	wantList(t, "the relationships that differ between two instants", linkEntries(began.Links), []string{"added w-0 -owns-> w-2"})
	ended := diff(step3, step4)
	wantList(t, "the resources that were removed between two instants", nodeEntries(ended.Nodes), []string{entryRemovedW1})
	wantList(t, "the relationships that ended between two instants", linkEntries(ended.Links), []string{entryOwnsRemoved})
	whole := diff(step0, step4)
	wantList(t, "the resources that differ between the first and the last instant", nodeEntries(whole.Nodes), []string{entryAddedW2, entryModifiedW0, entryRemovedW1})
	wantList(t, "the relationships that differ between the first and the last instant", linkEntries(whole.Links), []string{"added w-0 -owns-> w-2", entryOwnsRemoved})

	// What began and ended in between is no difference, and a resource that changed and changed back is none.
	between := diff(step1, step3)
	wantList(t, "the resources of two instants that a resource began and ended between", nodeEntries(between.Nodes), []string{})
	wantList(t, "the relationships of two instants that a relationship began and ended between", linkEntries(between.Links), []string{})
	for _, entries := range [][]graphhistory.NodeChange{began.Nodes, ended.Nodes, whole.Nodes} {
		for _, entry := range entries {
			if micros(t, "the instant of an entry of a diff", entry.At) == 0 {
				t.Errorf("an entry of a diff says no instant: %+v", entry)
			}
		}
	}
	if whole.Truncation.Truncated || whole.Coverage.Partial || micros(t, "the Settled of a diff", whole.Settled) == 0 {
		t.Errorf("a diff of a history that was observed throughout says it is cut, partial or settled at no instant: %+v", whole)
	}

	// A start that is not before the end, and one that is not given, are not valid.
	for what, query := range map[string]graphhistory.DiffQuery{
		"a start that is the end":  {Root: w.root, Up: 1, Down: 1, Relationships: nil, Links: false, From: w.marks[step2], To: w.marks[step2], Allow: w.allow},
		"a start that is after it": {Root: w.root, Up: 1, Down: 1, Relationships: nil, Links: false, From: w.marks[step3], To: w.marks[step2], Allow: w.allow},
		"no start":                 {Root: w.root, Up: 1, Down: 1, Relationships: nil, Links: false, From: "", To: w.marks[step2], Allow: w.allow},
	} {
		if _, err := w.k.b.Diff(w.k.ctx, query); !errors.Is(err, graphhistory.ErrInvalid) {
			t.Errorf("a diff with %s was answered with %v, and not as one that is not valid", what, err)
		}
	}
}

// pathWorld is six widgets that relationships join, and the change that makes the short way between two of them the long one:
//
//	n-0 owns n-1 owns n-2 owns n-3     the long way
//	n-0 uses n-4 uses n-3              the short way, until n-4 stops using n-3
//	n-5 owns n-0, stored the other way round, so that it reads from n-0 to n-5.
type pathWorld struct {
	k      *kit
	allow  []graphhistory.Population
	nodes  []graphhistory.Ref
	before graphhistory.Instant
}

func nodeName(i int) string { return numbered("n", i) }

// nodeNames lists the names of the resources of the world of paths that the numbers give, in order.
func nodeNames(numbers ...int) []string {
	names := make([]string, len(numbers))
	for i, number := range numbers {
		names[i] = nodeName(number)
	}
	return names
}

func (k *kit) pathWorld() *pathWorld {
	widgets := k.pop(typeWidgets)
	world := &pathWorld{k: k, allow: []graphhistory.Population{widgets}, nodes: make([]graphhistory.Ref, pathNodes), before: ""}
	for i := range pathNodes {
		world.nodes[i] = ref(widgets, nodeName(i))
	}
	n := world.nodes
	k.list(widgets,
		linked("", nodeName(n0), "1", edgeTo(n[n1], relOwns, graphhistory.SenseForward), edgeTo(n[n4], relUses, graphhistory.SenseForward)),
		linked("", nodeName(n1), "1", edgeTo(n[n2], relOwns, graphhistory.SenseForward)),
		linked("", nodeName(n2), "1", edgeTo(n[n3], relOwns, graphhistory.SenseForward)),
		upsert("", nodeName(n3), "1"),
		linked("", nodeName(n4), "1", edgeTo(n[n3], relUses, graphhistory.SenseForward)),
		linked("", nodeName(n5), "1", edgeTo(n[n0], relOwns, graphhistory.SenseInverse)),
	)
	world.before = k.mark()
	// The short way goes: n-4 declares no relationship any more.
	k.give(widgets, []graphhistory.Upsert{linked("", nodeName(n4), "1")})
	k.settle()
	return world
}

// route reads the shortest path between two nodes of the world, as of an instant, and fails the sentence when the read does.
func (w *pathWorld) route(from, to int, direction graphhistory.PathDirection, at graphhistory.Instant) graphhistory.PathResult {
	w.k.t.Helper()
	return w.k.path(w.query(from, to, direction, at))
}

func (w *pathWorld) query(from, to int, direction graphhistory.PathDirection, at graphhistory.Instant) graphhistory.PathQuery {
	return graphhistory.PathQuery{
		From: w.nodes[from], To: w.nodes[to], Direction: direction, At: at, MaxHops: 0, Relationships: nil, Links: false, Allow: w.allow,
	}
}

func (k *kit) path(query graphhistory.PathQuery) graphhistory.PathResult {
	k.t.Helper()
	result, err := k.b.Path(k.ctx, query)
	k.must("Path", err)
	return result
}

// pathNames lists the resources of a path, in order, by name.
func pathNames(result graphhistory.PathResult) []string {
	names := make([]string, len(result.Nodes))
	for i, node := range result.Nodes {
		names[i] = node.Ref.Name
	}
	return names
}

func sentencePathIsTheShortest(t T, harness Harness) {
	w := start(t, harness).pathWorld()
	// As of the instant when both ways existed, the short one is the path.
	short := w.route(n0, n3, graphhistory.PathDown, w.before)
	if !short.Found {
		t.Fatalf("a path between two resources that relationships join is not found")
	}
	wantList(t, "the shortest path", pathNames(short), nodeNames(n0, n4, n3))
	for i, node := range short.Nodes {
		if node.Depth != i {
			t.Errorf("a node of a path says it is %d relationships from the start, and is the %dth", node.Depth, i)
		}
	}
	if len(short.Links) != len(short.Nodes)-1 || short.Links[0].Source != w.nodes[n0] || short.Links[0].Target != w.nodes[n4] || short.Links[0].Relationship != relUses {
		t.Errorf("the relationships of a path do not join its resources one after the other: %+v", short.Links)
	}
	if short.Truncation.Truncated || short.Coverage.Partial || micros(t, "the Settled of a path", short.Settled) == 0 {
		t.Errorf("a path through a history that was observed throughout says it is cut, partial or settled at no instant: %+v", short)
	}

	// A path from a resource to itself is that resource alone.
	itself := w.route(n2, n2, graphhistory.PathDown, "")
	if !itself.Found || len(itself.Nodes) != 1 || len(itself.Links) != 0 {
		t.Errorf("a path from a resource to itself is not that resource alone: %+v", itself)
	}

	// A resource that was never recorded is not found, and a path that does not exist is not an error.
	never := w.query(n0, n3, graphhistory.PathDown, "")
	never.To = ref(w.allow[0], "n-never")
	if _, err := w.k.b.Path(w.k.ctx, never); !notFound(err) {
		t.Errorf("a path to a resource that was never recorded was answered with %v, and not as one that is not found", err)
	}
	if none := w.route(n3, n0, graphhistory.PathDown, ""); none.Found || len(none.Nodes) != 0 || len(none.Links) != 0 || none.Truncation.Truncated {
		t.Errorf("a path that does not exist is found, or says it is cut though the search was not: %+v", none)
	}
}

func sentencePathKeepsTheSense(t T, harness Harness) {
	w := start(t, harness).pathWorld()
	// Down crosses a relationship in the sense it reads, and going up is going against it.
	if up := w.route(n3, n0, graphhistory.PathDown, w.before); up.Found {
		t.Errorf("a path against the sense of its relationships is found when it was asked to go down: %v", pathNames(up))
	}
	either := w.route(n3, n0, graphhistory.PathAny, w.before)
	wantList(t, "the path that crosses relationships either way", pathNames(either), nodeNames(n3, n4, n0))
	if len(either.Links) != 2 || either.Links[0].Source != w.nodes[n4] || either.Links[0].Target != w.nodes[n3] {
		t.Errorf("a link of a path that crosses a relationship against its sense is not returned as it was stored: %+v", either.Links)
	}

	// A relationship that is stored from the other end reads from the first resource, and the link says so.
	down := w.route(n0, n5, graphhistory.PathDown, "")
	wantList(t, "the path along a relationship that is stored the other way round", pathNames(down), nodeNames(n0, n5))
	if len(down.Links) != 1 || down.Links[0].Sense != graphhistory.SenseInverse || down.Links[0].Source != w.nodes[n5] || down.Links[0].Target != w.nodes[n0] {
		t.Errorf("the link of a relationship that is stored the other way round is not returned as it was stored: %+v", down.Links)
	}
	if back := w.route(n5, n0, graphhistory.PathDown, ""); back.Found {
		t.Errorf("a path against a relationship that is stored the other way round is found when it was asked to go down: %v", pathNames(back))
	}
}

func sentencePathIsLimited(t T, harness Harness) {
	w := start(t, harness).pathWorld()
	owned := w.query(n0, n3, graphhistory.PathDown, w.before)
	owned.Relationships = []string{relOwns}
	wantList(t, "the path that a list of relationships limits", pathNames(w.k.path(owned)), nodeNames(n0, n1, n2, n3))

	// The hops that a path may cross are bounded, and a path that the bound cuts is not shown not to exist.
	tooShort := owned
	tooShort.MaxHops = n2
	cut := w.k.path(tooShort)
	if cut.Found || !cut.Truncation.Truncated || !slices.Contains(cut.Truncation.Causes, graphhistory.CauseDepth) {
		t.Errorf("a path that the bound on its hops cut is found, or does not say that the depth cut it: %+v", cut)
	}
	exact := owned
	exact.MaxHops = n3
	wantList(t, "the path that the bound on the hops just allows", pathNames(w.k.path(exact)), nodeNames(n0, n1, n2, n3))
	over := owned
	over.MaxHops = graphhistory.MaxPathHops + 1
	if _, err := w.k.b.Path(w.k.ctx, over); !errors.Is(err, graphhistory.ErrInvalid) {
		t.Errorf("a path of more hops than the bound was answered with %v, and not as one that is not valid", err)
	}
	none := owned
	none.Direction = ""
	if _, err := w.k.b.Path(w.k.ctx, none); !errors.Is(err, graphhistory.ErrInvalid) {
		t.Errorf("a path with no direction was answered with %v, and not as one that is not valid", err)
	}
}

func sentencePathIsReadAsOfAnInstant(t T, harness Harness) {
	w := start(t, harness).pathWorld()
	wantList(t, "the path as of the instant when the short way was there", pathNames(w.route(n0, n3, graphhistory.PathDown, w.before)), nodeNames(n0, n4, n3))
	wantList(t, "the path as of now, when the short way is gone", pathNames(w.route(n0, n3, graphhistory.PathDown, "")), nodeNames(n0, n1, n2, n3))
}

func sentencePathCrossesLinksWhenAsked(t T, harness Harness) {
	k := start(t, harness)
	holders, referrers := k.pop(typeHolders), k.pop(typeReferrers)
	allow := []graphhistory.Population{holders, referrers}
	h0, r0 := ref(holders, nameH0), ref(referrers, nameR0)
	k.rules(ruleFor(kindID, graphhistory.SenseForward, graphhistory.KeyStrong))
	k.give(holders, []graphhistory.Upsert{keyed("", nameH0, "1", held(kindID, valueV1))})
	k.give(referrers, []graphhistory.Upsert{keyed("", nameR0, "1", referring(kindID, valueV1))})
	k.settle()
	query := graphhistory.PathQuery{From: r0, To: h0, Direction: graphhistory.PathDown, At: "", MaxHops: 0, Relationships: nil, Links: false, Allow: allow}
	if without := k.path(query); without.Found {
		t.Errorf("a path crosses a link that keys make when it was not asked to: %+v", without.Links)
	}
	query.Links = true
	with := k.path(query)
	if !with.Found || len(with.Links) != 1 || with.Links[0].Via == nil || with.Links[0].Via.Kind != kindID || with.Links[0].Via.Value != valueV1 {
		t.Errorf("a path that was asked to cross links does not cross the link that keys make, with what made it: %+v", with)
	}
	// The link reads from the resource that refers to the one that holds, so a path that goes down from the holder does not cross it.
	back := query
	back.From, back.To = h0, r0
	if reverse := k.path(back); reverse.Found {
		t.Errorf("a path crossed a link that keys make against the sense it reads in, when it was asked to go down")
	}
	back.Direction = graphhistory.PathAny
	if reverse := k.path(back); !reverse.Found {
		t.Errorf("a path that may go either way does not cross a link that keys make from the end it was made to")
	}
}
