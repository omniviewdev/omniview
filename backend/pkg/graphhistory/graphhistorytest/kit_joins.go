package graphhistorytest

import (
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

// The names that the sentences about the joins of keys give resources, the relationship of the links that make two resources one, and a kind of key that no rule of the
// sentences joins.
const (
	nameH1   = "h-1"
	nameH2   = "h-2"
	nameH3   = "h-3"
	nameH4   = "h-4"
	nameH5   = "h-5"
	relSame  = "same_resource"
	kindNone = "kit.none"
	// pageOfThree is the size of the pages that the sentence about the cap on a reference reads the changes around a referrer in, and the two entries are the keys that two holders tell.
	pageOfThree = 3
	entryH0Held = "added h-0 holds kit.id=v1"
	entryH1Held = "added h-1 holds kit.id=v1"
)

// holdersRule is the rule that joins two resources that hold one value of the kind of the references of the kit, which is an exclusive kind: they are one thing seen from two places.
// It compares them on the other exclusive kinds that it is given.
func holdersRule(agree ...string) graphhistory.KeyLinkRule {
	return graphhistory.KeyLinkRule{
		Name: "kit-same-" + kindID, Join: graphhistory.JoinHolders, Kind: kindID, With: "", Agree: agree, Relationship: relSame, Sense: graphhistory.SenseSymmetric,
		Strength: graphhistory.KeyStrong,
	}
}

// pairRule is the rule that joins two resources that hold one value of each of the two kinds of the kit.
func pairRule() graphhistory.KeyLinkRule {
	return graphhistory.KeyLinkRule{
		Name: "kit-pair-" + kindID + "-" + kindOther, Join: graphhistory.JoinPair, Kind: kindID, With: kindOther, Agree: nil, Relationship: relSame, Sense: graphhistory.SenseSymmetric,
		Strength: graphhistory.KeyStrong,
	}
}

// neighbourhoodWith reads the neighbourhood of a resource as of now, a level either way, that crosses the links that keys make and, when it is asked to, tells those to what the
// list leaves out.
func (k *kit) neighbourhoodWith(allow []graphhistory.Population, root graphhistory.Ref, beyond bool) graphhistory.NeighbourhoodResult {
	k.t.Helper()
	result, err := k.b.Neighbourhood(k.ctx, graphhistory.NeighbourhoodQuery{
		Root: root, At: "", Up: 1, Down: 1, Relationships: nil, Links: true, Beyond: beyond, MaxNodes: 0, Allow: allow,
	})
	k.must("Neighbourhood", err)
	return result
}

// endsOf returns the names of the far ends of the links that keys made from the resource that refers, in order.
func endsOf(links []graphhistory.Link) []string {
	var ends []string
	for _, link := range viaLinks(links) {
		ends = append(ends, link.Target.Name)
	}
	slices.Sort(ends)
	return ends
}

// pagesOfChanges follows the pages of the changes around a resource, a few entries at a time and with the links that keys make, and returns the entries of the links that each page
// holds, and the first page.
func (k *kit) pagesOfChanges(allow []graphhistory.Population, root graphhistory.Ref, limit int) ([][]string, graphhistory.ChangesResult) {
	k.t.Helper()
	query := graphhistory.ChangesQuery{Root: root, Up: 1, Down: 1, Relationships: nil, Links: true, From: "", To: "", Limit: limit, Cursor: "", Allow: allow}
	var pages [][]string
	var first graphhistory.ChangesResult
	for range attempts {
		page, err := k.b.Changes(k.ctx, query)
		k.must("Changes", err)
		if len(pages) == 0 {
			first = page
		}
		pages = append(pages, linkEntries(page.Links))
		if page.Next == "" {
			return pages, first
		}
		query.Cursor = page.Next
	}
	k.t.Fatalf("the changes around a resource did not end in %d pages", attempts)
	return pages, first
}

func sentenceRulesJoinHoldersOfOneValue(t T, harness Harness) {
	k := start(t, harness)
	far := k.otherEnvironment()
	here, there := k.pop(typeHolders), graphhistory.Population{Environment: far, Type: typeHolders, Scope: ""}
	allow := []graphhistory.Population{here, there}
	rule := holdersRule()
	k.rules(rule)
	// Two connections to one account hold one value in two environments, and two other resources hold values of the kind that nothing else does.
	k.give(here, []graphhistory.Upsert{keyed("", nameH0, "1", held(kindID, valueV1)), keyed("", nameH2, "1", held(kindID, valueV2))})
	k.give(there, []graphhistory.Upsert{keyed("", nameH1, "1", held(kindID, valueV1)), keyed("", nameH3, "1", held(kindID, valueV3))})
	k.settle()
	first, second := ref(here, nameH0), ref(there, nameH1)
	if compareRefs(first, second) > 0 {
		first, second = second, first
	}

	// The link is made once whichever of the two the read starts from, is held by the one whose reference sorts first, and says what made it.
	want := graphhistory.LinkVia{Kind: kindID, Value: valueV1, Rule: rule.Name, Strength: graphhistory.KeyStrong, With: nil}
	for _, root := range []graphhistory.Ref{first, second} {
		links := viaLinks(k.neighbourhoodWith(allow, root, false).Links)
		if len(links) != 1 {
			t.Errorf("two resources that hold one value of an exclusive kind are %d links when the read starts from %s: %v", len(links), root.Name, links)
			continue
		}
		link := links[0]
		if link.Source != first || link.Target != second || link.Relationship != relSame || link.Sense != graphhistory.SenseSymmetric || link.Conflict {
			t.Errorf("the link of two holders of one value is %+v, and not an unmarked %s link that reads both ways and is held by the one whose reference sorts first", link, relSame)
		}
		if link.Via == nil || *link.Via != want {
			t.Errorf("the link of two holders of one value says it was made by %+v, and not by %+v", link.Via, want)
		}
	}

	// It reads both ways: down from either end reaches the other.
	for _, test := range []struct{ root, other graphhistory.Ref }{{first, second}, {second, first}} {
		down := k.neighbourhoodOf(allow, test.root, "", 0, 1, true)
		if !slices.ContainsFunc(down.Nodes, func(node graphhistory.Node) bool { return node.Ref == test.other }) {
			t.Errorf("down from %s does not reach the other holder of the value, so the link does not read both ways", test.root.Name)
		}
	}

	// A resource that holds a value that no other holds is linked to nothing, and never to itself, and one that holds another value of the kind is no holder of this one.
	for _, alone := range []graphhistory.Ref{ref(here, nameH2), ref(there, nameH3)} {
		if links := viaLinks(k.neighbourhoodWith(allow, alone, false).Links); len(links) != 0 {
			t.Errorf("%s holds a value that no other resource holds, and is linked to %v", alone.Name, links)
		}
	}

	// A rule makes the link: with none in force the two are not one.
	k.rules()
	if links := viaLinks(k.neighbourhoodWith(allow, first, false).Links); len(links) != 0 {
		t.Errorf("two holders of one value are linked with no rule in force: %v", links)
	}
}

func sentenceRulesJoinAPairOfKinds(t T, harness Harness) {
	k := start(t, harness)
	holders := k.pop(typeHolders)
	allow := []graphhistory.Population{holders}
	rule := pairRule()
	k.rules(rule)
	k.give(holders, []graphhistory.Upsert{
		keyed("", nameH0, "1", held(kindID, valueV1), held(kindOther, valueV2)),
		keyed("", nameH1, "1", held(kindID, valueV1), held(kindOther, valueV2)),
		// The first kind alone, the second kind alone, and the first kind with another value of the second: the pair does not match.
		keyed("", nameH2, "1", held(kindID, valueV1)),
		keyed("", nameH3, "1", held(kindOther, valueV2)),
		keyed("", nameH4, "1", held(kindID, valueV1), held(kindOther, valueV3)),
	})
	k.settle()
	first, second := ref(holders, nameH0), ref(holders, nameH1)
	want := graphhistory.LinkVia{
		Kind: kindID, Value: valueV1, Rule: rule.Name, Strength: graphhistory.KeyStrong, With: &graphhistory.LinkKey{Kind: kindOther, Value: valueV2},
	}
	for _, root := range []graphhistory.Ref{first, second} {
		links := viaLinks(k.neighbourhoodWith(allow, root, false).Links)
		if len(links) != 1 {
			t.Errorf("two resources that hold one value of each of the two kinds of a pair are %d links when the read starts from %s: %v", len(links), root.Name, links)
			continue
		}
		link := links[0]
		if link.Source != first || link.Target != second || link.Relationship != relSame || link.Sense != graphhistory.SenseSymmetric {
			t.Errorf("the link of a pair of kinds is %+v, and not a %s link that reads both ways and is held by the one whose reference sorts first", link, relSame)
		}
		if link.Via == nil || link.Via.With == nil || *link.Via.With != *want.With || link.Via.Kind != want.Kind || link.Via.Value != want.Value || link.Via.Rule != want.Rule {
			t.Errorf("the link of a pair of kinds says it was made by %+v, and not by %+v with the second key", link.Via, want)
		}
	}
	for _, name := range []string{nameH2, nameH3, nameH4} {
		if links := viaLinks(k.neighbourhoodWith(allow, ref(holders, name), false).Links); len(links) != 0 {
			t.Errorf("%s holds the keys of one kind of the pair, or of both with another value, and is linked to %v", name, links)
		}
	}

	// A statement that is asked to cross links finds the relationship that the pair made, and says the second key beside the first.
	const text = "MATCH (a:holders)-[x:same_resource]->(b:holders) RETURN a.name, x, b.name"
	result, err := k.b.Statement(k.ctx, graphhistory.StatementQuery{Text: text, Params: nil, At: "", Links: true, Explain: false, MaxRows: 0, Allow: allow})
	k.must("Statement", err)
	if validation := result.ValidateWithin(allow); validation != nil {
		t.Errorf("a statement that crosses a link of a pair of kinds broke the rules of the seam: %v", validation)
	}
	doc := k.read(result)
	if len(doc.Graph.Edges) != 1 {
		t.Errorf("a statement that crosses links found %d relationships between the holders of a pair of kinds, and not one: %+v", len(doc.Graph.Edges), doc.Graph.Edges)
		return
	}
	via := doc.Graph.Edges[0].Via
	if via == nil || via.With == nil || *via.With != (documentKey{Kind: kindOther, Value: valueV2}) {
		t.Errorf("the relationship that a pair of kinds made says it was joined by %+v, and does not say the second key", via)
	}
}

func sentenceRulesMarkTheDisagreementOfTwoHolders(t T, harness Harness) {
	k := start(t, harness)
	holders := k.pop(typeHolders)
	allow := []graphhistory.Population{holders}
	k.rules(holdersRule(kindOther))
	k.give(holders, []graphhistory.Upsert{
		keyed("", nameH0, "1", held(kindID, valueV1), held(kindOther, valueV2)),
		keyed("", nameH1, "1", held(kindID, valueV1), held(kindOther, valueV3)),
		keyed("", nameH2, "1", held(kindID, valueV7), held(kindOther, valueV2)),
		keyed("", nameH3, "1", held(kindID, valueV7), held(kindOther, valueV2)),
		keyed("", nameH4, "1", held(kindID, valueV9), held(kindOther, valueV2)),
		keyed("", nameH5, "1", held(kindID, valueV9)),
	})
	k.settle()
	conflictOf := func(a, b string) (bool, bool) {
		k.t.Helper()
		for _, link := range viaLinks(k.neighbourhoodWith(allow, ref(holders, a), false).Links) {
			if (link.Source.Name == a && link.Target.Name == b) || (link.Source.Name == b && link.Target.Name == a) {
				return link.Conflict, true
			}
		}
		return false, false
	}
	for _, test := range []struct {
		a, b     string
		conflict bool
		what     string
	}{
		{nameH0, nameH1, true, "two holders of one value that hold different values of another exclusive kind"},
		{nameH2, nameH3, false, "two holders of one value that hold the same value of another exclusive kind"},
		{nameH4, nameH5, false, "two holders of one value of which one holds no value of another exclusive kind"},
	} {
		conflict, found := conflictOf(test.a, test.b)
		switch {
		case !found:
			t.Errorf("%s are not linked: a disagreement hides neither", test.what)
		case conflict != test.conflict:
			t.Errorf("%s: the link says conflict %t, and not %t", test.what, conflict, test.conflict)
		}
	}
	// Neither of two that disagree is hidden: each is among the resources around the other.
	for _, test := range []struct{ root, other string }{{nameH0, nameH1}, {nameH1, nameH0}} {
		around := k.neighbourhoodWith(allow, ref(holders, test.root), false)
		if !slices.ContainsFunc(around.Nodes, func(node graphhistory.Node) bool { return node.Ref.Name == test.other }) {
			t.Errorf("%s is not among the resources around %s, which it disagrees with", test.other, test.root)
		}
	}

	// The disagreement is judged with the keys that the two held when the link began: one that begins later marks no link that was made before it.
	k.give(holders, []graphhistory.Upsert{keyed("", nameH3, "1", held(kindID, valueV7), held(kindOther, valueV9))})
	k.settle()
	if conflict, found := conflictOf(nameH2, nameH3); !found || conflict {
		t.Errorf("a link that was made while two holders agreed says conflict %t (found %t) after one of them took another value of the other kind", conflict, found)
	}
}

func sentenceRulesCapWhatAReferenceJoins(t T, harness Harness) {
	k := start(t, harness)
	holders, referrers := k.pop(typeHolders), k.pop(typeReferrers)
	allow := []graphhistory.Population{holders, referrers}
	rule := ruleFor(kindID, graphhistory.SenseForward, graphhistory.KeyStrong)
	k.rules(rule)
	const total = graphhistory.MaxLinksPerReference + 1
	// Nine resources hold one value, given in an order that is not the one they sort in, and one resource refers to it.
	var given []graphhistory.Upsert
	for _, i := range []int{4, 8, 1, 6, 0, 7, 3, 5, 2} {
		given = append(given, keyed("", "h-"+strconv.Itoa(i), "1", held(kindID, valueV1)))
	}
	k.give(holders, given)
	k.give(referrers, []graphhistory.Upsert{keyed("", nameR0, "1", referring(kindID, valueV1))})
	k.settle()
	r0 := ref(referrers, nameR0)
	var wantHolders []string
	for i := range graphhistory.MaxLinksPerReference {
		wantHolders = append(wantHolders, "h-"+strconv.Itoa(i))
	}
	wantCuts := []graphhistory.LinkCut{{Rule: rule.Name, Count: total - graphhistory.MaxLinksPerReference}}
	for range 2 {
		around := k.neighbourhoodWith(allow, r0, false)
		wantList(t, "the holders that a reference joins when more than the bound hold its value", endsOf(around.Links), wantHolders)
		if !slices.Equal(around.LinkCuts, wantCuts) {
			t.Errorf("a reference that more holders than the bound hold the value of says it left out %v, and not %v", around.LinkCuts, wantCuts)
		}
		if !slices.Contains(around.Truncation.Causes, graphhistory.CauseFanOut) {
			t.Errorf("a reference that the cap cut is not told as fan-out by its truncation: %v", around.Truncation.Causes)
		}
	}

	// The pages of the changes around it hold the holders that it joins, each once, in whatever size of page.
	pages, firstPage := k.pagesOfChanges(allow, r0, pageOfThree)
	var entries []string
	for _, page := range pages {
		entries = append(entries, page...)
	}
	slices.Sort(entries)
	var wantEntries []string
	for _, name := range wantHolders {
		wantEntries = append(wantEntries, "added r-0 -uses-> "+name+" via "+kindID+"="+valueV1)
	}
	wantList(t, "the links of the pages of the changes around a reference that more holders than the bound hold the value of", entries, wantEntries)
	if !slices.Equal(firstPage.LinkCuts, wantCuts) {
		t.Errorf("the changes around a reference that the cap cut say it left out %v, and not %v", firstPage.LinkCuts, wantCuts)
	}

	wantTheReverseSideUncapped(t, k, allow, holders, referrers)
}

// wantTheReverseSideUncapped says that the reverse side of a reference is not capped: nine resources refer to the value, and the holder that the cap leaves out of the first of them is
// linked to all nine, in whatever size of page the changes around it are read.
func wantTheReverseSideUncapped(t T, k *kit, allow []graphhistory.Population, holders, referrers graphhistory.Population) {
	t.Helper()
	const total = graphhistory.MaxLinksPerReference + 1
	var referrerUpserts []graphhistory.Upsert
	for i := range total {
		referrerUpserts = append(referrerUpserts, keyed("", "r-"+strconv.Itoa(i), "1", referring(kindID, valueV1)))
	}
	k.give(referrers, referrerUpserts)
	k.settle()
	last := ref(holders, "h-"+strconv.Itoa(total-1))
	around := k.neighbourhoodWith(allow, last, false)
	var wantReferrers []string
	for i := range total {
		wantReferrers = append(wantReferrers, "r-"+strconv.Itoa(i))
	}
	var sources []string
	for _, link := range viaLinks(around.Links) {
		sources = append(sources, link.Source.Name)
	}
	slices.Sort(sources)
	wantList(t, "the resources that refer to a value that more than the bound of resources hold, as the last of them reads them", sources, wantReferrers)
	if len(around.LinkCuts) != 0 || slices.Contains(around.Truncation.Causes, graphhistory.CauseFanOut) {
		t.Errorf("the holder that nine references name is cut by the cap on a reference: %v %v", around.LinkCuts, around.Truncation.Causes)
	}
	pages, _ := k.pagesOfChanges(allow, last, pageOfFour)
	var entries []string
	for _, page := range pages {
		entries = append(entries, page...)
	}
	slices.Sort(entries)
	var wantReverse []string
	for _, name := range wantReferrers {
		wantReverse = append(wantReverse, "added "+name+" -uses-> h-8 via "+kindID+"="+valueV1)
	}
	wantList(t, "the links of the pages of the changes around a holder that nine references name", entries, wantReverse)
}

func sentenceReachTellsWhatLiesBeyondTheListOnlyWhenAsked(t T, harness Harness) {
	k := start(t, harness)
	far := k.otherEnvironment()
	referrers, holders := k.pop(typeReferrers), graphhistory.Population{Environment: far, Type: typeHolders, Scope: ""}
	r0, h0 := ref(referrers, nameR0), ref(holders, nameH0)
	k.rules(ruleFor(kindID, graphhistory.SenseForward, graphhistory.KeyStrong))
	// r-0 refers to a value that a resource of another environment holds, and declares a relationship to that resource as well.
	declared := keyed("", nameR0, "1", referring(kindID, valueV1))
	declared.Edges, declared.EdgeOrigins = []graphhistory.Edge{edgeTo(h0, relOwns, graphhistory.SenseForward)}, []string{kitOrigin}
	k.give(referrers, []graphhistory.Upsert{declared})
	k.give(holders, []graphhistory.Upsert{keyed("", nameH0, "1", held(kindID, valueV1))})
	k.settle()
	here := []graphhistory.Population{referrers}
	wantNothingOutside := func(what string, around graphhistory.NeighbourhoodResult) {
		t.Helper()
		if len(around.Nodes) != 1 || around.Nodes[0].Ref != r0 || len(around.Links) != 0 {
			t.Errorf("%s names what lies outside the list: nodes %v, links %v", what, around.Nodes, around.Links)
		}
	}

	// A read that does not ask never meets what lies outside the list, and the reference that only it holds is one that nothing holds.
	unasked := k.neighbourhoodWith(here, r0, false)
	wantNothingOutside("a read that does not ask for what lies beyond the list", unasked)
	if len(unasked.Beyond) != 0 {
		t.Errorf("a read that does not ask for what lies beyond the list tells %v", unasked.Beyond)
	}
	wantDangling := []graphhistory.DanglingCount{{Kind: kindID, Count: 1}}
	if !slices.Equal(unasked.Coverage.Dangling, wantDangling) {
		t.Errorf("the reference that only a resource outside the list holds the value of is counted as %v, and not as %v", unasked.Coverage.Dangling, wantDangling)
	}

	// A read that asks is told the link, as the resource of the walk and the environment and the type of the far end, and no resource is a node or a link for it. The
	// relationship that r-0 declared is no link that keys made, and is told as none.
	asked := k.neighbourhoodWith(here, r0, true)
	wantNothingOutside("a read that asks for what lies beyond the list", asked)
	wantBeyond := []graphhistory.BeyondLink{{
		Near: r0, Relationship: relUses, Sense: graphhistory.SenseForward, Outgoing: true, Kind: kindID, Rule: "kit-" + kindID, Strength: graphhistory.KeyStrong,
		Environment: far, Type: typeHolders,
	}}
	if !slices.Equal(asked.Beyond, wantBeyond) {
		t.Errorf("a read that asks for what lies beyond the list is told %+v, and not %+v", asked.Beyond, wantBeyond)
	}
	if len(asked.Coverage.Dangling) != 0 {
		t.Errorf("the reference that a resource outside the list holds the value of is dangling for a read that was told of it: %v", asked.Coverage.Dangling)
	}

	// The other way round: the holder of the value is in the list, and the resource that refers to it is not.
	inside := []graphhistory.Population{holders}
	wantBack := []graphhistory.BeyondLink{{
		Near: h0, Relationship: relUses, Sense: graphhistory.SenseForward, Outgoing: false, Kind: kindID, Rule: "kit-" + kindID, Strength: graphhistory.KeyStrong,
		Environment: k.env, Type: typeReferrers,
	}}
	if back := k.neighbourhoodWith(inside, h0, true); !slices.Equal(back.Beyond, wantBack) {
		t.Errorf("a holder whose referrer lies outside the list is told %+v, and not %+v", back.Beyond, wantBack)
	}

	// The answer to the read that does not ask is the same whether the resource outside the list exists or not.
	k.give(holders, nil, remove("", nameH0))
	k.settle()
	without := k.neighbourhoodWith(here, r0, false)
	wantNothingOutside("a read that does not ask for what lies beyond the list, when what lies outside it is gone", without)
	if !slices.Equal(without.Coverage.Dangling, unasked.Coverage.Dangling) || len(without.Beyond) != 0 || !slices.Equal(without.Truncation.Causes, unasked.Truncation.Causes) {
		t.Errorf("a read that does not ask answers differently when a resource outside the list exists: dangling %v and %v, truncation %v and %v",
			unasked.Coverage.Dangling, without.Coverage.Dangling, unasked.Truncation.Causes, without.Truncation.Causes)
	}
}

func sentenceCoverageCountsTheReferencesNothingHolds(t T, harness Harness) {
	k := start(t, harness)
	holders, referrers := k.pop(typeHolders), k.pop(typeReferrers)
	allow := []graphhistory.Population{holders, referrers}
	k.rules(ruleFor(kindID, graphhistory.SenseForward, graphhistory.KeyStrong), ruleFor(kindOther, graphhistory.SenseForward, graphhistory.KeyStrong))
	k.give(holders, []graphhistory.Upsert{keyed("", nameH0, "1", held(kindID, valueV1))})
	k.give(referrers, []graphhistory.Upsert{
		// A reference to a value that a resource holds, one that nothing holds, and one of a kind that no rule joins.
		keyed("", nameR0, "1", referring(kindID, valueV1), referring(kindOther, valueV9), referring(kindNone, valueV9)),
		keyed("", nameR1, "1", referring(kindID, valueV3), referring(kindOther, valueV9)),
	})
	k.settle()
	before := k.mark()
	danglingOf := func(root string, at graphhistory.Instant, links bool) []graphhistory.DanglingCount {
		k.t.Helper()
		return k.neighbourhoodOf(allow, ref(referrers, root), at, 1, 1, links).Coverage.Dangling
	}
	wantList(t, "the references of r-0 that nothing holds, and no more than those that a rule joins", countsOf(danglingOf(nameR0, "", true)), []string{kindOther + "=1"})
	wantList(t, "the references of r-1 that nothing holds", countsOf(danglingOf(nameR1, "", true)), []string{kindID + "=1", kindOther + "=1"})
	wantList(t, "the references that nothing holds for a read that does not cross links", countsOf(danglingOf(nameR0, "", false)), nil)

	// No value and no resource is named: the count is of a kind.
	encoded, err := json.Marshal(k.neighbourhoodOf(allow, ref(referrers, nameR1), "", 1, 1, true).Coverage)
	k.must("encode the coverage", err)
	for _, secret := range []string{valueV3, valueV9, nameR1} {
		if strings.Contains(string(encoded), secret) {
			t.Errorf("the coverage of a read names %q, which a count of references that nothing holds never does: %s", secret, encoded)
		}
	}

	// A holder that comes later ends the reference's being dangling from then on, and not before.
	k.give(holders, []graphhistory.Upsert{keyed("", nameH1, "1", held(kindOther, valueV9))})
	k.settle()
	wantList(t, "the references of r-0 that nothing holds once a resource holds the value", countsOf(danglingOf(nameR0, "", true)), nil)
	wantList(t, "the references of r-0 that nothing held, as of an instant before a resource held the value", countsOf(danglingOf(nameR0, before, true)), []string{kindOther + "=1"})
}

// countsOf writes the counts of references that nothing holds as texts, in order of kind.
func countsOf(dangling []graphhistory.DanglingCount) []string {
	var counts []string
	for _, entry := range dangling {
		counts = append(counts, entry.Kind+"="+strconv.Itoa(entry.Count))
	}
	return counts
}

func sentenceKeysAResourceCarriesAtMostTheBound(t T, harness Harness) {
	k := start(t, harness)
	holders := k.pop(typeHolders)
	allow := []graphhistory.Population{holders}
	valuesOf := func(count int) []graphhistory.Key {
		keys := make([]graphhistory.Key, count)
		for i := range keys {
			keys[i] = held(kindID, "v-"+strconv.Itoa(i))
		}
		return keys
	}
	k.give(holders, []graphhistory.Upsert{keyed("", nameH0, "1", valuesOf(graphhistory.MaxKeys)...)})
	k.settle()
	last, beyond := held(kindID, "v-"+strconv.Itoa(graphhistory.MaxKeys-1)), held(kindID, "v-"+strconv.Itoa(graphhistory.MaxKeys))
	wantList(t, "the holders of the last of the most keys that a resource carries", k.holdersOf(allow, last), []string{nameH0})

	// One key more is more than a resource carries: the upsert is not valid, and what the resource carried is what it carries.
	err := k.b.Update(holders, []graphhistory.Upsert{keyed("", nameH0, "2", valuesOf(graphhistory.MaxKeys+1)...)}, nil)
	if !errors.Is(err, graphhistory.ErrInvalid) {
		t.Errorf("an upsert of more keys than a resource carries was answered with %v, and not as one that is not valid", err)
	}
	k.settle()
	wantList(t, "the holders of a key that only the upsert of too many keys gave", k.holdersOf(allow, beyond), []string{})
	wantList(t, "the holders of the last key that the resource carried before the upsert of too many", k.holdersOf(allow, last), []string{nameH0})
}

func sentenceKeysALinkWritesNoKey(t T, harness Harness) {
	k := start(t, harness)
	holders := k.pop(typeHolders)
	allow := []graphhistory.Population{holders}
	k.rules(holdersRule())
	k.give(holders, []graphhistory.Upsert{keyed("", nameH0, "1", held(kindID, valueV1)), keyed("", nameH1, "1", held(kindID, valueV1))})
	k.settle()
	h0 := ref(holders, nameH0)

	// Every read that crosses links is made, and the keys of the two resources are those that they were given: a link is made when it is read and is written nowhere.
	if links := viaLinks(k.neighbourhoodWith(allow, h0, false).Links); len(links) != 1 {
		t.Errorf("two holders of one value are %d links, and not one", len(links))
	}
	changes := k.changesAround(allow, h0, "", "", true)
	wantKeys := []string{entryH0Held, entryH1Held}
	wantList(t, "the keys that the changes around two holders tell", keyEntries(changes.Keys), wantKeys)
	wantList(t, "the keys that began, after the links of two holders were read", keyEntries(k.keyChanges(allow, nil, "", "", 0, "").Keys), wantKeys)
	wantList(t, "the holders of the key that the two were given", k.holdersOf(allow, held(kindID, valueV1)), []string{nameH0, nameH1})
}

func sentenceKeysAreComparedByteForByte(t T, harness Harness) {
	k := start(t, harness)
	holders, referrers := k.pop(typeHolders), k.pop(typeReferrers)
	allow := []graphhistory.Population{holders, referrers}
	k.rules(ruleFor(kindID, graphhistory.SenseForward, graphhistory.KeyStrong))
	// A keyed hash of a sensitive value is a value like any other to the history, which never reads it: two values that differ in case or in a space do not meet.
	const hashed = "9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08"
	k.give(holders, []graphhistory.Upsert{
		keyed("", nameH0, "1", held(kindID, "V1")),
		keyed("", nameH1, "1", held(kindID, valueV1)),
		keyed("", nameH2, "1", held(kindID, valueV1+" ")),
		keyed("", nameH3, "1", held(kindID, hashed)),
	})
	k.give(referrers, []graphhistory.Upsert{keyed("", nameR0, "1", referring(kindID, valueV1)), keyed("", nameR1, "1", referring(kindID, hashed))})
	k.settle()
	wantList(t, "what a reference to a value is joined to", endsOf(k.neighbourhoodWith(allow, ref(referrers, nameR0), false).Links), []string{nameH1})
	wantList(t, "what a reference to a keyed hash is joined to", endsOf(k.neighbourhoodWith(allow, ref(referrers, nameR1), false).Links), []string{nameH3})
	wantList(t, "the holders of a value that another spells in capitals", k.holdersOf(allow, held(kindID, "V1")), []string{nameH0})
}
