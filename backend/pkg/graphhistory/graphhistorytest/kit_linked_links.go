package graphhistorytest

import (
	"reflect"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

// The sentences of a linked read that crosses the links that keys make ([graphhistory.LinkedQuery.Links]).
const (
	sentenceLinkedLinks         = "linked: with links, the first hop holds the links that keys make, down and up, each neighbour once, in the order of the walk, with what joined them"
	sentenceLinkedLinkSelection = "linked: the instant, the kinds, the relationships and the list limit select a link as they select an edge"
	sentenceLinkedWeak          = "linked: a weak link is listed and counted only when the read opts into weak links"
	sentenceLinkedHidden        = "linked: a holder outside the list takes no place of the cap, changes no row, count or coverage, and makes no cut"
	sentenceLinkedFanOut        = "linked: a reference joined to more holders than the cap says fanOut and counts no lower bound for it, and the reverse is not capped"
	sentenceLinkedLinkScan      = "linked: a link that holds costs one step, and a read with no step left for it says its count is a lower bound"
)

// linkedWith is a linked read that crosses the strong links that keys make.
func linkedWith(allow []graphhistory.Population, root graphhistory.Ref, kinds ...string) graphhistory.LinkedQuery {
	query := linkedQuery(allow, []graphhistory.Ref{root}, kinds...)
	query.Links = true
	return query
}

// linkedRow reads one root.
func (k *kit) linkedRow(query graphhistory.LinkedQuery) (graphhistory.LinkedRoot, graphhistory.LinkedResult) {
	k.t.Helper()
	got := k.linked(query)
	if len(got.Roots) != 1 {
		k.t.Fatalf("a linked read of one root answered for %d", len(got.Roots))
	}
	return got.Roots[0], got
}

// listedNames is the names of the neighbours a root lists, in order.
func listedNames(row graphhistory.LinkedRoot) []string {
	names := make([]string, len(row.Nodes))
	for i := range row.Nodes {
		names[i] = row.Nodes[i].Ref.Name
	}
	return names
}

// otherRule joins the other kind of the kit, and reads from the referrer to the holder as the rule of [ruleFor] does.
func otherRule(strength graphhistory.KeyStrength) graphhistory.KeyLinkRule {
	return ruleFor(kindOther, graphhistory.SenseForward, strength)
}

// linkedKeyWorld records a widget w-0 and the gadgets around it: g-a, which holds two values that the widget refers to and declares an edge to the widget; g-b, which
// refers to a value that the widget holds; and g-c, which the widget declares an edge to and refers to by a value too. The gadgets are recorded first, so that the
// declared edge and the link to g-c begin at one instant and tie.
func (k *kit) linkedKeyWorld() (graphhistory.Ref, []graphhistory.Population) {
	widgets, gadgets := k.pop(typeWidgets), k.pop(typeGadgets)
	root := ref(widgets, nameW0)
	k.rules(ruleFor(kindID, graphhistory.SenseForward, graphhistory.KeyStrong), otherRule(graphhistory.KeyStrong))
	up := linked("", "g-a", "1", edgeTo(root, relUses, graphhistory.SenseForward))
	up.Keys = []graphhistory.Key{held(kindID, valueV3), held(kindID, valueV1)}
	k.list(gadgets, up, keyed("", "g-b", "1", referring(kindOther, valueV7)), keyed("", "g-c", "1", held(kindID, valueV2)))
	k.flush()
	widget := linked("", nameW0, "1", edgeTo(ref(gadgets, "g-c"), relUses, graphhistory.SenseForward))
	widget.Keys = []graphhistory.Key{referring(kindID, valueV3), referring(kindID, valueV1), referring(kindID, valueV2), held(kindOther, valueV7)}
	k.list(widgets, widget)
	k.flush()
	return root, []graphhistory.Population{widgets, gadgets}
}

func sentenceLinkedCrossesLinks(t T, harness Harness) {
	k := start(t, harness)
	root, allow := k.linkedKeyWorld()
	declared, _ := k.linkedRow(linkedQuery(allow, []graphhistory.Ref{root}, typeGadgets))
	if names := listedNames(declared); !slices.Equal(names, []string{"g-c", "g-a"}) || declared.Count != exactCount(len(names)) {
		t.Errorf("a read that does not ask for links holds more than the declared edges: %v, %+v", names, declared.Count)
	}
	for _, link := range declared.Links {
		if link.Via != nil {
			t.Errorf("a read that does not ask for links told a link that keys made: %+v", link)
		}
	}
	row, got := k.linkedRow(linkedWith(allow, root, typeGadgets))
	want := []string{"g-a", "g-c", "g-b"}
	if names := listedNames(row); !row.Found || !slices.Equal(names, want) || row.Count != exactCount(len(want)) || got.Truncation.Truncated || len(row.Links) != len(want) {
		t.Fatalf("expected %v, down then up, each once, got %v of %+v, cut by %v", want, names, row.Count, got.Truncation.Causes)
	}
	if depths := []int{row.Nodes[0].Depth, row.Nodes[1].Depth, row.Nodes[2].Depth}; !slices.Equal(depths, []int{1, 1, -1}) {
		t.Errorf("a link reads in the sense of its rule: down from the referrer, up from the holder, got depths %v", depths)
	}
	down, tied, up := row.Links[0], row.Links[1], row.Links[2]
	if down.Source != root || down.Target != row.Nodes[0].Ref || down.Via == nil || down.Via.Kind != kindID || down.Via.Value != valueV1 ||
		down.Via.Rule != ruleFor(kindID, graphhistory.SenseForward, graphhistory.KeyStrong).Name || down.Via.Strength != graphhistory.KeyStrong {
		t.Errorf("a link says what joined its ends, and of two that tie the lesser value is told: %+v, via %+v", down, down.Via)
	}
	if tied.Source != root || tied.Target != row.Nodes[1].Ref || tied.Via != nil {
		t.Errorf("a declared edge comes before a link that ties with it: %+v, via %+v", tied, tied.Via)
	}
	if up.Source != row.Nodes[2].Ref || up.Target != root || up.Via == nil || up.Via.Kind != kindOther || up.Via.Value != valueV7 {
		t.Errorf("a link that reads to the root joins the referrer to it: %+v, via %+v", up, up.Via)
	}
	for _, node := range row.Nodes {
		if node.Unresolved || len(node.Beyond) != 0 {
			t.Errorf("a link joins recorded resources, and tells nothing beyond the list: %+v", node)
		}
	}
}

func sentenceLinkedSelectsLinks(t T, harness Harness) {
	k := start(t, harness)
	referrers, holders, others := k.pop(typeReferrers), k.pop(typeHolders), k.pop("others")
	root := ref(referrers, nameR0)
	allow := []graphhistory.Population{referrers, holders, others}
	k.rules(ruleFor(kindID, graphhistory.SenseForward, graphhistory.KeyStrong))
	k.list(others, keyed("", nameH0, "1", held(kindID, valueV1)))
	k.snapshot(holders)
	k.list(referrers, keyed("", nameR0, "1", referring(kindID, valueV1)))
	before := k.mark()
	holding := keyed("", nameH0, "1", held(kindID, valueV1))
	holding.Attributes = []byte(`{"ready":true,"phase":"x"}`)
	k.list(holders, holding, keyed("", "h-1", "1", held(kindID, valueV1)))
	during := k.mark()
	k.list(holders, holding, upsert("", "h-1", "1"))
	k.settle()

	query := linkedWith(allow, root, typeHolders)
	query.Attributes = []string{factReady}
	for _, test := range []struct {
		at   graphhistory.Instant
		want []string
	}{{before, []string{}}, {during, []string{nameH0, "h-1"}}, {"", []string{nameH0}}} {
		query.At = test.at
		row, got := k.linkedRow(query)
		if names := listedNames(row); !slices.Equal(names, test.want) || row.Count != exactCount(len(test.want)) || got.Truncation.Truncated {
			t.Errorf("at %q: expected the holders %v of the asked type, got %v of %+v", test.at, test.want, names, row.Count)
		}
	}
	query.At = during
	row, _ := k.linkedRow(query)
	if len(row.Nodes) == 2 && (string(row.Nodes[0].Attributes) != `{"ready":true}` || row.Links[1].From == "" || row.Links[1].To == "") {
		t.Errorf("a link holds the period of its keys and its far end the facts that were asked for: %+v", row)
	}
	const bothHolders = 2
	query.PerRoot = 1
	row, got := k.linkedRow(query)
	if names := listedNames(row); !slices.Equal(names, []string{nameH0}) || row.Count != exactCount(bothHolders) || !slices.Equal(got.Truncation.Causes, []graphhistory.Cause{graphhistory.CauseNodes}) {
		t.Errorf("the list limit cuts the list of links and not their count: %v of %+v, cut by %v", names, row.Count, got.Truncation.Causes)
	}
	query.PerRoot, query.Relationships = 0, []string{relOwns}
	if row, _ = k.linkedRow(query); row.Count != exactCount(0) || len(row.Nodes) != 0 {
		t.Errorf("a list of relationships limits the links as it limits the edges: %+v", row)
	}
	query.Relationships = []string{relUses}
	if row, _ = k.linkedRow(query); row.Count != exactCount(bothHolders) {
		t.Errorf("a list that names the relationship of a rule follows its links: %+v", row)
	}
}

func sentenceLinkedWeakLinksAreOptIn(t T, harness Harness) {
	k := start(t, harness)
	referrers, holders := k.pop(typeReferrers), k.pop(typeHolders)
	root := ref(referrers, nameR0)
	k.rules(ruleFor(kindID, graphhistory.SenseForward, graphhistory.KeyStrong), otherRule(graphhistory.KeyWeak))
	// Over the cap of them hold the weak value, and one the strong one.
	const weakHolders = graphhistory.MaxLinksPerReference + 1
	values := make([]graphhistory.Upsert, weakHolders+1)
	for i := range weakHolders {
		values[i] = keyed("", numbered(typeHolders, i), "1", held(kindOther, valueV7))
	}
	values[weakHolders] = keyed("", nameH0, "1", held(kindID, valueV1))
	k.list(holders, values...)
	k.list(referrers, keyed("", nameR0, "1", referring(kindID, valueV1), referring(kindOther, valueV7)))
	k.flush()
	query := linkedWith([]graphhistory.Population{referrers, holders}, root, typeHolders)
	row, got := k.linkedRow(query)
	if names := listedNames(row); !slices.Equal(names, []string{nameH0}) || row.Count != exactCount(1) || got.Truncation.Truncated {
		t.Errorf("a weak link was listed, counted or cut without being asked for: %v of %+v, cut by %v", names, row.Count, got.Truncation.Causes)
	}
	query.Weak = true
	row, got = k.linkedRow(query)
	if row.Count != exactCount(graphhistory.MaxLinksPerReference+1) || !slices.Equal(got.Truncation.Causes, []graphhistory.Cause{graphhistory.CauseFanOut}) {
		t.Errorf("a read that opts into weak links follows them: %+v, cut by %v", row.Count, got.Truncation.Causes)
	}
	for _, link := range row.Links {
		if link.Via == nil || (link.Target.Name != nameH0) != (link.Via.Strength == graphhistory.KeyWeak) {
			t.Errorf("a link says how strong its rule is: %+v", link.Via)
		}
	}
}

// hiddenHolderType sorts before the types of the kit's holders, so that a hidden holder of it would take a place of the cap first.
const hiddenHolderType = "aaa-hidden"

func sentenceLinkedHiddenHolders(t T, harness Harness) {
	k := start(t, harness)
	referrers, holders, hidden := k.pop(typeReferrers), k.pop(typeHolders), k.pop(hiddenHolderType)
	root := ref(referrers, nameR0)
	k.rules(ruleFor(kindID, graphhistory.SenseForward, graphhistory.KeyStrong))
	visible := make([]graphhistory.Upsert, graphhistory.MaxLinksPerReference)
	for i := range visible {
		visible[i] = keyed("", numbered(typeHolders, i), "1", held(kindID, valueV1))
	}
	k.list(holders, visible...)
	k.list(referrers, keyed("", nameR0, "1", referring(kindID, valueV1)))
	k.flush()
	query := linkedWith([]graphhistory.Population{referrers, holders}, root, typeHolders, hiddenHolderType)
	before := k.linked(query)
	k.list(hidden, keyed("", nameH0, "1", held(kindID, valueV1)), keyed("", "h-1", "1", held(kindID, valueV1)))
	k.settle()
	after := k.linked(query)
	if len(before.Roots) != 1 || before.Roots[0].Count != exactCount(len(visible)) || before.Truncation.Truncated {
		t.Fatalf("expected the %d visible holders and no cut: %+v", len(visible), before)
	}
	if !reflect.DeepEqual(before.Roots, after.Roots) || !reflect.DeepEqual(before.Coverage, after.Coverage) || !reflect.DeepEqual(before.Truncation, after.Truncation) {
		t.Errorf("a holder outside the list changed the answer: before %+v, after %+v", before, after)
	}
}

func sentenceLinkedCapsReferences(t T, harness Harness) {
	k := start(t, harness)
	referrers, holders := k.pop(typeReferrers), k.pop(typeHolders)
	k.rules(ruleFor(kindID, graphhistory.SenseForward, graphhistory.KeyStrong))
	const over = graphhistory.MaxLinksPerReference + 1
	values := make([]graphhistory.Upsert, over)
	refers := make([]graphhistory.Upsert, over)
	for i := range over {
		values[i] = keyed("", numbered(typeHolders, i), "1", held(kindID, valueV1))
		refers[i] = keyed("", numbered(typeReferrers, i), "1", referring(kindID, valueV1))
	}
	k.list(holders, values...)
	k.list(referrers, refers...)
	k.flush()
	allow := []graphhistory.Population{referrers, holders}
	row, got := k.linkedRow(linkedWith(allow, ref(referrers, numbered(typeReferrers, 0)), typeHolders))
	if row.Count != exactCount(graphhistory.MaxLinksPerReference) || !slices.Equal(got.Truncation.Causes, []graphhistory.Cause{graphhistory.CauseFanOut}) {
		t.Errorf("a reference is joined to %d holders, says fanOut and no lower bound: %+v, cut by %v", graphhistory.MaxLinksPerReference, row.Count, got.Truncation.Causes)
	}
	row, got = k.linkedRow(linkedWith(allow, ref(holders, numbered(typeHolders, 0)), typeReferrers))
	if row.Count != exactCount(over) || got.Truncation.Truncated {
		t.Errorf("the referrers of a holder are not capped: %+v, cut by %v", row.Count, got.Truncation.Causes)
	}
	// The cap is applied before the kinds: the holders of a type that sorts first take every place, and the one of the type that is asked for is not joined.
	crowd := k.pop(crowdType)
	for i := range values[:graphhistory.MaxLinksPerReference] {
		values[i] = keyed("", numbered(crowdType, i), "1", held(kindID, valueV2))
	}
	k.list(crowd, values[:graphhistory.MaxLinksPerReference]...)
	k.give(holders, []graphhistory.Upsert{keyed("", nameH0, "1", held(kindID, valueV2))})
	other := numbered(typeReferrers, over)
	k.give(referrers, []graphhistory.Upsert{keyed("", other, "1", referring(kindID, valueV2))})
	k.settle()
	allow = []graphhistory.Population{referrers, holders, crowd}
	row, got = k.linkedRow(linkedWith(allow, ref(referrers, other), typeHolders))
	if row.Count != exactCount(0) || len(row.Nodes) != 0 || !slices.Equal(got.Truncation.Causes, []graphhistory.Cause{graphhistory.CauseFanOut}) {
		t.Errorf("a reference is capped before the kinds, and says so: %+v of %v, cut by %v", row.Count, listedNames(row), got.Truncation.Causes)
	}
	row, got = k.linkedRow(linkedWith(allow, ref(referrers, other), typeHolders, crowdType))
	if row.Count != exactCount(graphhistory.MaxLinksPerReference) || !slices.Equal(got.Truncation.Causes, []graphhistory.Cause{graphhistory.CauseFanOut}) {
		t.Errorf("the first holders of every type are joined: %+v, cut by %v", row.Count, got.Truncation.Causes)
	}
}

// crowdType sorts before the type of the kit's holders.
const crowdType = "aaa-crowd"

func sentenceLinkedLinksCostSteps(t T, harness Harness) {
	wantExcludedLinksToCostSteps(t, harness)
	wantEndedLinksToCostNoStep(t, harness)
	k := start(t, harness)
	widgets, early, holders := k.pop(typeWidgets), k.pop("early"), k.pop(typeHolders)
	root := ref(widgets, nameW0)
	k.rules(ruleFor(kindID, graphhistory.SenseForward, graphhistory.KeyStrong))
	// The declared edges go to a type that is not asked for, and sort before the link. They leave one step, and then none.
	edges := make([]graphhistory.Edge, graphhistory.MaxCountScan)
	for i := range edges {
		edges[i] = edgeTo(ref(early, numbered("n", graphhistory.MaxCountScan+i)), relOwns, graphhistory.SenseForward)
	}
	k.list(holders, keyed("", nameH0, "1", held(kindID, valueV1)))
	allow := []graphhistory.Population{widgets, early, holders}
	for _, test := range []struct {
		edges int
		want  graphhistory.Count
	}{
		{graphhistory.MaxCountScan - 1, exactCount(1)},
		{graphhistory.MaxCountScan, graphhistory.Count{N: 0, AtLeast: true}},
	} {
		widget := linked("", nameW0, numbered("rev", test.edges), edges[:test.edges]...)
		widget.Keys = []graphhistory.Key{referring(kindID, valueV1)}
		k.list(widgets, widget)
		k.flush()
		row, got := k.linkedRow(linkedWith(allow, root, typeHolders))
		if row.Count != test.want || scanCut(got.Truncation) != test.want.AtLeast || len(row.Nodes) != test.want.N {
			t.Errorf("after %d steps: expected %+v, got %+v with %d listed, cut by %v", test.edges, test.want, row.Count, len(row.Nodes), got.Truncation.Causes)
		}
	}
}

// unaskedEdges is declared edges from a root to a type that is not asked for, which sorts before the holders.
func unaskedEdges(early graphhistory.Population, count int) []graphhistory.Edge {
	edges := make([]graphhistory.Edge, count)
	for i := range edges {
		edges[i] = edgeTo(ref(early, numbered("n", graphhistory.MaxCountScan+i)), relOwns, graphhistory.SenseForward)
	}
	return edges
}

// wantExcludedLinksToCostSteps says that a link of a relationship that was not asked for costs its step, as a declared edge of one does.
func wantExcludedLinksToCostSteps(t T, harness Harness) {
	t.Helper()
	k := start(t, harness)
	widgets, early, holders := k.pop(typeWidgets), k.pop("early"), k.pop(typeHolders)
	root := ref(widgets, nameW0)
	k.rules(ruleFor(kindID, graphhistory.SenseForward, graphhistory.KeyStrong))
	k.list(holders, keyed("", nameH0, "1", held(kindID, valueV1)))
	allow := []graphhistory.Population{widgets, early, holders}
	// The declared edge that is asked for sorts after the link that is not.
	asked := edgeTo(ref(holders, "h-1"), relOwns, graphhistory.SenseForward)
	// The link and that edge take a step each, after those of the edges that are not asked for.
	const linkStep, askedStep = 1, 1
	for _, test := range []struct {
		unasked int
		want    graphhistory.Count
	}{
		{graphhistory.MaxCountScan - linkStep - askedStep, exactCount(1)},
		{graphhistory.MaxCountScan - linkStep, graphhistory.Count{N: 0, AtLeast: true}},
	} {
		widget := linked("", nameW0, numbered("rev", test.unasked), append(unaskedEdges(early, test.unasked), asked)...)
		widget.Keys = []graphhistory.Key{referring(kindID, valueV1)}
		k.list(widgets, widget)
		k.flush()
		query := linkedWith(allow, root, typeHolders)
		query.Relationships = []string{relOwns}
		row, got := k.linkedRow(query)
		if row.Count != test.want || scanCut(got.Truncation) != test.want.AtLeast {
			t.Errorf("a link of a relationship that was not asked for, after %d steps: expected %+v, got %+v, cut by %v", test.unasked, test.want, row.Count, got.Truncation.Causes)
		}
	}
}

// wantEndedLinksToCostNoStep says that the pieces of a link that ended before the instant cost nothing: the history keeps no closed intervals of links.
func wantEndedLinksToCostNoStep(t T, harness Harness) {
	t.Helper()
	k := start(t, harness)
	widgets, early, holders := k.pop(typeWidgets), k.pop("early"), k.pop(typeHolders)
	root := ref(widgets, nameW0)
	k.rules(holdersRule(kindOther))
	// The widget holds the value before the other holder changes: each change of the kind that the rule compares then ends a piece of the link and begins another.
	first := keyed("", nameW0, "1", held(kindID, valueV1))
	k.list(widgets, first)
	k.settle()
	for i := range len([...]int{1, 2, 3, 4}) {
		k.list(holders, keyed("", nameH0, numbered("rev", i), held(kindID, valueV1), held(kindOther, numbered("value", i))))
		k.settle()
	}
	// A link that reads both ways costs a step down and a step up.
	const linkSteps = 2
	widget := linked("", nameW0, "1", unaskedEdges(early, graphhistory.MaxCountScan-linkSteps)...)
	widget.Keys = []graphhistory.Key{held(kindID, valueV1)}
	k.list(widgets, widget)
	k.flush()
	row, got := k.linkedRow(linkedWith([]graphhistory.Population{widgets, early, holders}, root, typeHolders))
	if row.Count != exactCount(1) || len(row.Nodes) != 1 || got.Truncation.Truncated {
		t.Errorf("the pieces of a link that ended cost steps: %+v with %d listed, cut by %v", row.Count, len(row.Nodes), got.Truncation.Causes)
	}
}
