package graphhistorytest

import (
	"encoding/json"
	"fmt"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

// The sentences about the rest of what an edge holds: that a history says it holds attributes, how its private order tells edges apart, how it lists edges that differ in them alone, what a removal of details does to them,
// that a statement is too slim to tell them and that they count against a cap.
const (
	sentenceEdgeSaid      = "edge attributes: a history that holds them says so in Info"
	sentenceEdgeTie       = "edge attributes: two edges that differ in their attributes alone, begun by one frame, are each told once by changes and by a feed that is read a change at a time"
	sentenceEdgeOrder     = "edge attributes: edges that differ in their attributes alone are listed in the order of the bytes of their attributes, a linked read and a path name the first of them, and a count counts each"
	sentenceEdgeDetails   = "edge attributes: a removal of details clears the attributes of the edges that began before it, keeps each of them with its interval and does not merge two that differed in their attributes alone"
	sentenceEdgeStatement = "edge attributes: the graph of a statement is slim: it tells no attributes of an edge"
	sentenceEdgeCap       = "edge attributes: the bytes of the attributes of an edge count against the cap of its environment"
)

// documentAttributes is the member of an edge of the graph of a statement that no answer may hold.
type documentAttributes struct {
	Attributes json.RawMessage `json:"attributes"`
}

// edgesWithFacts is the upserts of w-0 that hold the given edges to w-1, each of the relationship uses with the facts it is given, and of w-1 that holds none.
func edgesWithFacts(widgets graphhistory.Population, facts ...string) []graphhistory.Upsert {
	w1 := ref(widgets, nameW1)
	edges := make([]graphhistory.Edge, len(facts))
	for i := range facts {
		edges[i] = withEdgeFacts(edgeTo(w1, relUses, graphhistory.SenseForward), facts[i])
	}
	return []graphhistory.Upsert{linked("", nameW0, "1", edges...), upsert("", nameW1, "1")}
}

func sentenceEdgeAttributesAreSaid(t T, harness Harness) {
	k := start(t, harness)
	info, err := k.b.Info(k.ctx)
	k.must("Info", err)
	if !info.Available || !info.EdgeAttributes {
		t.Errorf("a history that holds the attributes of an edge says %+v of itself, and not that it holds them", info)
	}
}

func sentenceEdgeAttributesTie(t T, harness Harness) {
	k := start(t, harness)
	widgets := k.pop(typeWidgets)
	allow := []graphhistory.Population{widgets}
	k.list(widgets, edgesWithFacts(widgets, mountReadOnly, mountElsewhere)...)
	listed := k.mark()
	check := func(stage string, from graphhistory.Instant, kind graphhistory.ChangeKind) {
		t.Helper()
		wantTwinChanges(t, "changes around a resource "+stage, k.everyChange(allow, ref(widgets, nameW0), 0, 1, from, "", 1), kind)
		wantTwinChanges(t, "the population feed "+stage, k.feedPages(allow, allow, from, "", 1), kind)
	}
	check("with attributes", "", graphhistory.ChangeAdded)
	k.give(widgets, edgesWithFacts(widgets)[:1])
	k.settle()
	// Start at the listing so the far resource belongs to the walk at one end of the window.
	check("after both edges ended", listed, graphhistory.ChangeRemoved)
	clearEdgeDetails(k, widgets, "")
	check("after redaction", listed, graphhistory.ChangeRemoved)
}

func wantTwinChanges(t T, read string, pages []graphhistory.ChangesResult, kind graphhistory.ChangeKind) {
	t.Helper()
	var got []graphhistory.ChangeKind
	for _, page := range pages {
		if len(page.Links)+len(page.Nodes) > 1 {
			t.Errorf("%s returned more than one change in a page of one", read)
		}
		for _, change := range page.Links {
			got = append(got, change.Kind)
		}
	}
	if !slices.Equal(got, []graphhistory.ChangeKind{kind, kind}) {
		t.Errorf("%s read a change at a time told %v, want two %s", read, got, kind)
	}
}

func clearEdgeDetails(k *kit, population graphhistory.Population, before graphhistory.Instant) int {
	k.t.Helper()
	request := graphhistory.RedactRequest{Population: population, Before: before, MaxVersions: 1}
	edges := 0
	for n := 1; n <= attempts; n++ {
		result, err := k.b.Redact(k.ctx, request)
		k.must("Redact", err)
		if result.Removed+result.Edges > request.MaxVersions || result.Removed < 0 || result.Edges < 0 {
			k.t.Errorf("a step of one removed details of %d versions and %d edges", result.Removed, result.Edges)
		}
		edges += result.Edges
		if !result.More {
			return edges
		}
		request.Before = result.Before
	}
	k.t.Fatalf("removing edge details did not end in %d steps", attempts)
	return 0
}

func sentenceEdgeAttributesAreInOrder(t T, harness Harness) {
	k := start(t, harness)
	widgets := k.pop(typeWidgets)
	allow := []graphhistory.Population{widgets}
	w0, w1 := ref(widgets, nameW0), ref(widgets, nameW1)
	// The edges are sent in the reverse of the order of their bytes, so that the order they came in is not taken for it.
	k.list(widgets, edgesWithFacts(widgets, mountElsewhere, mountReadOnly)...)
	k.settle()
	want := []string{mountReadOnly, mountElsewhere}
	texts := func(links []graphhistory.Link) []string {
		listed := make([]string, len(links))
		for i := range links {
			listed[i] = string(links[i].Attributes)
		}
		return listed
	}
	if got := texts(k.neighbourhood(allow, w0, 0, 1).Links); !slices.Equal(got, want) {
		t.Errorf("two edges that differ in their attributes alone are listed as %q, and not in the order of their bytes, %q", got, want)
	}
	if listed := k.linked(linkedQuery(allow, []graphhistory.Ref{w0}, typeWidgets)); len(listed.Roots) != 1 || !slices.Equal(texts(listed.Roots[0].Links), want[:1]) {
		t.Errorf("a linked read lists %+v for a resource that two edges join, and not the first of them, %s", listed.Roots, want[0])
	}
	route := k.path(graphhistory.PathQuery{
		From: w0, To: w1, Direction: graphhistory.PathDown, At: "", MaxHops: 0, Relationships: nil, Links: false, Weak: false, Allow: allow,
	})
	if !slices.Equal(texts(route.Links), want[:1]) {
		t.Errorf("a path lists %q for a hop that two edges make, and not the first of them, %q", texts(route.Links), want[:1])
	}
	if counts := k.relationshipCounts(allow); counts[relUses] != len(want) {
		t.Errorf("the catalog counts %d relationships of two edges that differ in their attributes alone, and not each of them", counts[relUses])
	}
	checkParallelIntervals(k, widgets)
}

func checkParallelIntervals(k *kit, widgets graphhistory.Population) {
	k.t.Helper()
	allow := []graphhistory.Population{widgets}
	w0, w1 := ref(widgets, nameW0), ref(widgets, nameW1)
	both := k.mark()
	k.give(widgets, edgesWithFacts(widgets, mountElsewhere)[:1])
	k.settle()
	k.give(widgets, edgesWithFacts(widgets, mountReadOnly, mountElsewhere)[:1])
	k.settle()
	// The older edge wins even when the later edge sorts first by bytes.
	check := func(at graphhistory.Instant, facts string) {
		k.t.Helper()
		batch := linkedQuery(allow, []graphhistory.Ref{w0}, typeWidgets)
		batch.At = at
		listed := k.linked(batch)
		if len(listed.Roots) != 1 {
			k.t.Fatalf("a linked read of one root returned %d roots", len(listed.Roots))
		}
		route := k.path(graphhistory.PathQuery{From: w0, To: w1, Direction: graphhistory.PathDown, At: at, MaxHops: 0, Relationships: nil, Links: false, Weak: false, Allow: allow})
		around := k.neighbourhoodAt(allow, w0, at, 0, 1)
		const twins = 2
		if len(around.Links) != twins {
			k.t.Fatalf("a neighbourhood returned %d parallel edges, want both", len(around.Links))
		}
		for what, links := range map[string][]graphhistory.Link{"a neighbourhood": around.Links, "a path": route.Links, "a linked read": listed.Roots[0].Links} {
			if len(links) == 0 || string(links[0].Attributes) != facts || links[0].To != "" {
				k.t.Errorf("%s at %q did not select the older, still-open edge with facts %q first: %v", what, at, facts, links)
			}
		}
	}
	check("", mountElsewhere)
	clearEdgeDetails(k, widgets, "")
	// At the first instant both start together and now have no attributes.
	// The open edge comes before the closed interval by the final To tie.
	check(both, "")
	checkClosedTwin(k, widgets)
}

// Only the attributed twin has closed when details are erased. Once the
// bare twin closes too, the earlier end wins the historical tie.
func checkClosedTwin(k *kit, widgets graphhistory.Population) {
	k.t.Helper()
	allow := []graphhistory.Population{widgets}
	holder := ref(widgets, nameW0)
	k.give(widgets, edgesWithFacts(widgets)[:1])
	k.settle()
	k.give(widgets, edgesWithFacts(widgets, "", mountReadOnly)[:1])
	both := k.mark()
	k.give(widgets, edgesWithFacts(widgets, "")[:1])
	k.settle()
	clearEdgeDetails(k, widgets, "")
	k.give(widgets, nil, remove("", nameW0))
	k.settle()
	around := k.neighbourhoodAt(allow, holder, both, 0, 1)
	query := linkedQuery(allow, []graphhistory.Ref{holder}, typeWidgets)
	query.At = both
	listed := k.linked(query)
	if len(around.Links) != 2 || len(listed.Roots) != 1 || len(listed.Roots[0].Links) != 1 {
		k.t.Fatalf("expected two historical twins and one linked representative, got %v and %v", around.Links, listed.Roots)
	}
	if got, want := listed.Roots[0].Links[0].To, around.Links[0].To; got != want || want == "" || want == around.Links[1].To {
		k.t.Errorf("linked end %q, want the earlier of the two neighbourhood ends %q and %q", got, want, around.Links[1].To)
	}
}

func sentenceEdgeAttributesAreDetails(t T, harness Harness) {
	k := start(t, harness)
	widgets := k.pop(typeWidgets)
	allow := []graphhistory.Population{widgets}
	w0 := ref(widgets, nameW0)
	linksAt := func(at graphhistory.Instant) []graphhistory.Link { return k.neighbourhoodAt(allow, w0, at, 0, 1).Links }
	intervalsOf := func(links []graphhistory.Link) []string {
		listed := make([]string, len(links))
		for i := range links {
			listed[i] = fmt.Sprintf("%s>%s", links[i].From, links[i].To)
		}
		slices.Sort(listed)
		return listed
	}
	// One edge, which other facts end and another takes the place of, and a second that begins beside it: three instants, of one edge, of one other, and of two.
	k.list(widgets, edgesWithFacts(widgets, mountReadOnly)...)
	first := k.mark()
	k.give(widgets, edgesWithFacts(widgets, mountWritable)[:1])
	second := k.mark()
	k.give(widgets, edgesWithFacts(widgets, mountWritable, mountElsewhere)[:1])
	third := k.mark()
	k.settle()
	instants := []graphhistory.Instant{first, second, third}
	before := make([][]string, len(instants))
	for i, at := range instants {
		before[i] = intervalsOf(linksAt(at))
	}
	if len(before[0]) != 1 || len(before[1]) != 1 || len(before[2]) != 2 {
		t.Fatalf("the edges that were sent are read as %v, and not as one, one and two", before)
	}

	const attributedIntervals = 3
	if n := clearEdgeDetails(k, widgets, ""); n != attributedIntervals {
		t.Errorf("steps of one reported %d cleared edges, want %d", n, attributedIntervals)
	}
	for i, at := range instants {
		links := linksAt(at)
		for _, link := range links {
			if len(link.Attributes) != 0 {
				t.Errorf("an edge kept its attributes after the details of its holder were removed: %s", link.Attributes)
			}
		}
		if got := intervalsOf(links); !slices.Equal(got, before[i]) {
			t.Errorf("the edges that were current at instant %d read as %v after the details were removed, and not as %v: none is deleted, moved or merged", i+1, got, before[i])
		}
	}
	wantList(t, "a replacement that differs only in the removed details", linkEntries(k.diff(allow, w0, first, second, false).Links), nil)
	wantList(t, "a replacement and an extra bare edge", linkEntries(k.diff(allow, w0, first, third, false).Links), []string{entryUsesAdded})
	wantList(t, "the extra edge beside an unchanged interval", linkEntries(k.diff(allow, w0, second, third, false).Links), []string{entryUsesAdded})
	k.give(widgets, edgesWithFacts(widgets, "")[:1])
	k.settle()
	if got := intervalsOf(linksAt("")); !slices.Equal(got, before[2]) {
		t.Errorf("repeating the bare edge moved or merged its intervals: got %v, want %v", got, before[2])
	}
	k.give(widgets, edgesWithFacts(widgets)[:1])
	k.settle()
	if got := linksAt(""); len(got) != 0 {
		t.Errorf("ending the bare edge left %d redacted intervals open", len(got))
	}
	checkEdgeDetailBoundary(k, widgets)
	checkRedactedRemovalTime(k, widgets)
}

// A redacted interval and a bare one both held at the earlier instant.
// Neither survives until the later instant, where a new bare edge is present.
// Pairing oldest first leaves the later-started interval's removal to report.
func checkRedactedRemovalTime(k *kit, widgets graphhistory.Population) {
	k.t.Helper()
	allow := []graphhistory.Population{widgets}
	holder := ref(widgets, nameW2)
	bare := edgeTo(ref(widgets, nameW3), relUses, graphhistory.SenseForward)
	attributed := withEdgeFacts(bare, mountReadOnly)
	holds := func(edges ...graphhistory.Edge) graphhistory.Upsert {
		return linked("", nameW2, "1", edges...)
	}
	k.give(widgets, []graphhistory.Upsert{holds(attributed), upsert("", nameW3, "1")})
	k.settle()
	k.give(widgets, []graphhistory.Upsert{holds(attributed, bare)})
	both := k.mark()
	k.give(widgets, []graphhistory.Upsert{holds(bare)})
	k.settle()
	k.give(widgets, []graphhistory.Upsert{holds()})
	k.settle()
	k.give(widgets, []graphhistory.Upsert{holds(bare)})
	reopened := k.mark()

	var ended graphhistory.Instant
	for _, edge := range k.neighbourhoodAt(allow, holder, both, 0, 1).Links {
		if len(edge.Attributes) == 0 {
			ended = edge.To
		}
	}
	if ended == "" {
		k.t.Fatalf("the bare interval at the earlier instant has no end")
	}
	clearEdgeDetails(k, widgets, "")
	changes := k.diff(allow, holder, both, reopened, false).Links
	if len(changes) != 1 || changes[0].Kind != graphhistory.ChangeRemoved || changes[0].At != ended {
		k.t.Errorf("the net loss after redaction was %v, want one removal at the bare interval's end %s", changes, ended)
	}
}

// The cutoff is exclusive and belongs to the holder, not the target.
func checkEdgeDetailBoundary(k *kit, widgets graphhistory.Population) {
	k.t.Helper()
	w0 := ref(widgets, nameW0)
	gadgets := k.pop(typeGadgets)
	allow := []graphhistory.Population{widgets, gadgets}
	k.list(gadgets, linked("", nameG0, "1", withEdgeFacts(edgeTo(w0, relUses, graphhistory.SenseForward), mountReadOnly)))
	k.give(widgets, edgesWithFacts(widgets, mountWritable)[:1])
	k.settle()
	k.give(widgets, edgesWithFacts(widgets, mountWritable, mountElsewhere)[:1])
	k.settle()
	var cutoff graphhistory.Instant
	for _, edge := range k.neighbourhood(allow, w0, 0, 1).Links {
		if string(edge.Attributes) == mountElsewhere {
			cutoff = edge.From
		}
	}
	if cutoff == "" {
		k.t.Fatalf("no start for the edge at the cutoff")
	}
	clearEdgeDetails(k, widgets, cutoff)
	wantEdgeFacts(k.t, "a removal up to an edge's start", k.neighbourhood(allow, w0, 1, 1).Links, map[string][]string{
		nameW0: {mountReadOnly}, nameW1: {"", mountElsewhere},
	})
}

func sentenceEdgeAttributesAreNotInStatements(t T, harness Harness) {
	k := start(t, harness)
	widgets := k.pop(typeWidgets)
	allow := []graphhistory.Population{widgets}
	k.list(widgets, edgesWithFacts(widgets, mountReadOnly, mountElsewhere)...)
	k.settle()
	doc := k.statementAt(allow, "MATCH (a:widgets)-[r]->(b) RETURN a, r, b", "")
	const twins = 2
	if len(doc.Graph.Edges) != twins {
		t.Fatalf("a statement did not retain both parallel edges: %+v", doc.Graph)
	}
	for _, edge := range doc.Graph.Edges {
		if len(edge.Attributes) != 0 {
			t.Errorf("the graph of a statement told the attributes of an edge, which it is too slim to tell: %s", edge.Attributes)
		}
	}
}

func sentenceEdgeAttributesCount(t T, harness Harness) {
	k := start(t, harness)
	widgets := k.pop(typeWidgets)
	k.list(widgets, edgesWithFacts(widgets, "")...)
	k.settle()
	bare := k.usage(k.env).UsedBytes
	k.give(widgets, edgesWithFacts(widgets, edgeFactsLong(edgeFactsBytes))[:1])
	k.settle()
	if grown := k.usage(k.env).UsedBytes - bare; grown < edgeFactsBytes {
		t.Errorf("an edge that was sent again with %d bytes of attributes made the environment hold %d bytes more, which is fewer than the attributes", edgeFactsBytes, grown)
	}
}
