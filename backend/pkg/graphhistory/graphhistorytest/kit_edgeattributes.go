package graphhistorytest

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

const (
	sentenceEdgeFacts    = "edge attributes: a relationship holds the facts it was sent with, and a neighbourhood, a path and a linked read return them as sent, and none for one that was sent none"
	sentenceEdgeIdentity = "edge attributes: they are part of what an edge is: a change of them ends the edge and begins another, the same facts sent again change nothing, and two edges that differ in them alone are two"
	sentenceEdgeSlim     = "edge attributes: changes, diffs and feeds are slim: a change of attributes is told as an edge that ended and one that began, with none of them"
	sentenceEdgeBounds   = "edge attributes: an edge holds from one to eight facts of at most five hundred and twelve bytes, each a string, a number, a boolean, a list of strings or a map of strings, and any other attributes are not valid and record nothing"
	// The facts that the sentences give the relationship from w-0 to w-1, as the host writes them: in the order of their names, with no space.
	mountReadOnly  = `{"mountPath":"/etc/a","readOnly":true}`
	mountWritable  = `{"mountPath":"/etc/a","readOnly":false}`
	mountElsewhere = `{"mountPath":"/etc/b","readOnly":true}`
	// edgeFactsBytes is the length of the longest attributes an edge holds, and edgeFactsFacts the most facts they hold.
	edgeFactsBytes = 512
	edgeFactsFacts = 8
	edgeFactsItems = 16
	// The entries of the changes of the relationship from w-0 to w-1 that the sentences expect, as linkEntries writes them.
	entryUsesAdded   = "added w-0 -uses-> w-1"
	entryUsesRemoved = "removed w-0 -uses-> w-1"
)

// withEdgeFacts gives an edge the attributes that its link carried.
func withEdgeFacts(held graphhistory.Edge, attributes string) graphhistory.Edge {
	if attributes != "" {
		held.Attributes = json.RawMessage(attributes)
	}
	return held
}

// factsByTarget lists the attributes of the links of a read, as text, by the name of the resource that each of them points at: the empty text for a link that holds none.
func factsByTarget(links []graphhistory.Link) map[string][]string {
	held := make(map[string][]string, len(links))
	for i := range links {
		name := links[i].Target.Name
		held[name] = append(held[name], string(links[i].Attributes))
	}
	for _, texts := range held {
		slices.Sort(texts)
	}
	return held
}

// wantEdgeFacts says that the links of a read hold the attributes they were sent with, as they were sent, by target.
func wantEdgeFacts(t T, what string, links []graphhistory.Link, want map[string][]string) {
	t.Helper()
	got := factsByTarget(links)
	if len(got) != len(want) {
		t.Errorf("%s: the links point at %v, and not at %v", what, got, want)
		return
	}
	for name, texts := range want {
		if sorted := slices.Sorted(slices.Values(texts)); !slices.Equal(got[name], sorted) {
			t.Errorf("%s: the links to %s hold the attributes %q, and not %q", what, name, got[name], sorted)
		}
	}
}

func sentenceEdgeAttributesAreReturned(t T, harness Harness) {
	k := start(t, harness)
	widgets := k.pop(typeWidgets)
	allow := []graphhistory.Population{widgets}
	w0, w1, w2 := ref(widgets, nameW0), ref(widgets, nameW1), ref(widgets, nameW2)
	holds := func(facts string) []graphhistory.Upsert {
		return []graphhistory.Upsert{linked("", nameW0, "1", withEdgeFacts(edgeTo(w1, relUses, graphhistory.SenseForward), facts), edgeTo(w2, relUses, graphhistory.SenseForward))}
	}
	// w-0 holds two relationships: the one to w-1 is sent with facts, which change later, and the one to w-2 with none.
	k.list(widgets, append(holds(mountReadOnly), upsert("", nameW1, "1"), upsert("", nameW2, "1"))...)
	before := k.mark()
	k.give(widgets, holds(mountWritable))
	k.settle()

	for _, state := range []struct {
		at   graphhistory.Instant
		want map[string][]string
	}{
		{before, map[string][]string{nameW1: {mountReadOnly}, nameW2: {""}}},
		{"", map[string][]string{nameW1: {mountWritable}, nameW2: {""}}},
	} {
		around := k.neighbourhoodAt(allow, w0, state.at, 0, 1)
		wantEdgeFacts(t, "a neighbourhood", around.Links, state.want)
		batch := linkedQuery(allow, []graphhistory.Ref{w0}, typeWidgets)
		batch.At = state.at
		if listed := k.linked(batch); len(listed.Roots) != 1 {
			t.Fatalf("a linked read of one root answered %d roots", len(listed.Roots))
		} else {
			wantEdgeFacts(t, "a linked read", listed.Roots[0].Links, state.want)
		}
		for _, far := range []graphhistory.Ref{w1, w2} {
			route := k.path(graphhistory.PathQuery{
				From: w0, To: far, Direction: graphhistory.PathDown, At: state.at, MaxHops: 0, Relationships: nil, Links: false, Weak: false, Allow: allow,
			})
			wantEdgeFacts(t, "a path to "+far.Name, route.Links, map[string][]string{far.Name: state.want[far.Name]})
		}
	}
}

func sentenceEdgeAttributesAreIdentity(t T, harness Harness) {
	k := start(t, harness)
	widgets := k.pop(typeWidgets)
	allow := []graphhistory.Population{widgets}
	w0, w1 := ref(widgets, nameW0), ref(widgets, nameW1)
	holds := func(facts ...string) []graphhistory.Upsert {
		edges := make([]graphhistory.Edge, len(facts))
		for i := range facts {
			edges[i] = withEdgeFacts(edgeTo(w1, relUses, graphhistory.SenseForward), facts[i])
		}
		return []graphhistory.Upsert{linked("", nameW0, "1", edges...)}
	}
	linksAt := func(at graphhistory.Instant) []graphhistory.Link { return k.neighbourhoodAt(allow, w0, at, 0, 1).Links }
	k.list(widgets, append(holds(mountReadOnly), upsert("", nameW1, "1"))...)
	k.settle()
	first := linksAt("")
	if len(first) != 1 || first[0].To != "" {
		t.Fatalf("the relationship that was sent is %d links, and not one that goes on: %v", len(first), first)
	}

	// The same facts sent again change nothing: the edge is the one that began, and no change is told of it.
	k.give(widgets, holds(mountReadOnly))
	repeated := k.mark()
	if again := linksAt(""); len(again) != 1 || again[0].From != first[0].From || again[0].To != "" {
		t.Errorf("the same facts sent again made another edge: %v, and the first began at %s", again, first[0].From)
	}
	wantList(t, "the links that a repeat of the facts of an edge told", linkEntries(k.changesAround(allow, w0, "", "", false).Links), []string{entryUsesAdded})

	// Other facts end that edge and begin another: the edge that held the old facts is read as it was, and ends where the new one begins.
	k.give(widgets, holds(mountWritable))
	changed := k.mark()
	old, current := linksAt(repeated), linksAt(changed)
	if len(old) != 1 || len(current) != 1 || string(old[0].Attributes) != mountReadOnly || string(current[0].Attributes) != mountWritable {
		t.Fatalf("a change of facts is read as %v before it and %v after it, and not as the facts that stood", old, current)
	}
	if old[0].To == "" || old[0].To != current[0].From || current[0].To != "" {
		t.Errorf("a change of facts did not end the edge where the next began: the edge ended at %q, and the next began at %q and ends at %q", old[0].To, current[0].From, current[0].To)
	}

	// Two edges that differ in their facts alone are two edges: each is closed by itself, and the one that stays goes on.
	k.give(widgets, holds(mountWritable, mountElsewhere))
	both := k.mark()
	wantEdgeFacts(t, "two relationships that differ in their facts alone", linksAt(both), map[string][]string{nameW1: {mountElsewhere, mountWritable}})
	k.give(widgets, holds(mountElsewhere))
	last := k.mark()
	left := linksAt(last)
	if len(left) != 1 || string(left[0].Attributes) != mountElsewhere {
		t.Fatalf("the edge that the next sending leaves out was not the only one that ended: %v", left)
	}
	for _, link := range linksAt(both) {
		if string(link.Attributes) == mountWritable && link.To == "" {
			t.Errorf("an edge that a sending left out is still current: %v", link)
		}
		if string(link.Attributes) == mountElsewhere && link.To != "" {
			t.Errorf("an edge that a sending kept ended: %v", link)
		}
	}
}

func sentenceEdgeAttributesAreSlim(t T, harness Harness) {
	k := start(t, harness)
	widgets := k.pop(typeWidgets)
	allow := []graphhistory.Population{widgets}
	w0, w1 := ref(widgets, nameW0), ref(widgets, nameW1)
	holds := func(facts string) []graphhistory.Upsert {
		return []graphhistory.Upsert{linked("", nameW0, "1", withEdgeFacts(edgeTo(w1, relUses, graphhistory.SenseForward), facts))}
	}
	k.list(widgets, append(holds(mountReadOnly), upsert("", nameW1, "1"))...)
	before := k.mark()
	k.give(widgets, holds(mountWritable))
	after := k.mark()

	// A change of facts is the end of an edge and the beginning of another, and a diff of the two instants tells the edge that went and the edge that came.
	wantList(t, "the links that a diff of a change of facts told", linkEntries(k.diff(allow, w0, before, after, false).Links), []string{entryUsesAdded, entryUsesRemoved})
	wantList(t, "the links that the changes of a change of facts told", linkEntries(k.changesAround(allow, w0, "", "", false).Links), []string{
		entryUsesAdded, entryUsesAdded, entryUsesRemoved,
	})

	// None of them carries the facts, whatever the edge was sent with.
	for what, links := range map[string][]graphhistory.LinkChange{
		"changes around a resource": k.changesAround(allow, w0, "", "", false).Links,
		"a diff":                    k.diff(allow, w0, before, after, false).Links,
		"a feed":                    k.feed(allow, []graphhistory.Population{widgets}, "", "").Links,
	} {
		if len(links) == 0 {
			t.Errorf("%s told no link", what)
		}
		for _, change := range links {
			if len(change.Link.Attributes) != 0 {
				t.Errorf("%s told the facts of an edge, which a slim read does not: %s", what, change.Link.Attributes)
			}
		}
	}
}

// edgeFactsOf is the attributes of the given number of facts, each of the value zero.
func edgeFactsOf(facts int) string {
	var text strings.Builder
	text.WriteByte('{')
	for i := range facts {
		if i > 0 {
			text.WriteByte(',')
		}
		fmt.Fprintf(&text, `"f%d":0`, i)
	}
	text.WriteByte('}')
	return text.String()
}

// edgeFactsLong is the attributes of two facts whose texts make them the given number of bytes long, each text within the bound of a text.
func edgeFactsLong(length int) string {
	const frame = len(`{"f":"","g":""}`)
	rest := length - frame
	first := min(rest, graphhistory.MaxEdgeFactTextBytes)
	return `{"f":"` + strings.Repeat("x", first) + `","g":"` + strings.Repeat("y", rest-first) + `"}`
}

func sentenceEdgeAttributeBounds(t T, harness Harness) {
	k := start(t, harness)
	widgets := k.pop(typeWidgets)
	allow := []graphhistory.Population{widgets}
	w0, w1 := ref(widgets, nameW0), ref(widgets, nameW1)
	k.list(widgets, upsert("", nameW0, "1"), upsert("", nameW1, "1"))
	k.flush()
	send := func(facts string) error {
		return k.b.Update(widgets, []graphhistory.Upsert{linked("", nameW0, "1", withEdgeFacts(edgeTo(w1, relUses, graphhistory.SenseForward), facts))}, nil)
	}
	for what, facts := range map[string]string{
		"one fact": `{"a":1}`, "the most facts": edgeFactsOf(edgeFactsFacts), "the longest facts": edgeFactsLong(edgeFactsBytes), "facts of every kind": `{"a":"s","b":["x"],"c":{"k":"v"},"d":true,"e":1.5}`,
	} {
		if err := send(facts); err != nil {
			t.Errorf("%s were answered with %v, and not taken", what, err)
		}
		k.settle()
		if links := k.neighbourhood(allow, w0, 0, 1).Links; len(links) != 1 || !bytes.Equal(links[0].Attributes, []byte(facts)) {
			t.Errorf("%s were taken and read back as %v, and not as they were sent", what, links)
		}
	}
	taken := k.neighbourhood(allow, w0, 0, 1).Links

	for what, facts := range map[string]string{
		"more facts than the most":   edgeFactsOf(edgeFactsFacts + 1),
		"more bytes than the most":   edgeFactsLong(edgeFactsBytes + 1),
		"no fact":                    `{}`,
		"a list":                     `[1]`,
		"a text":                     `"text"`,
		"nothing but null":           `null`,
		"an object that is cut":      `{"a":1`,
		"a name no fact has":         `{"A":1}`,
		"a name with a space":        `{"a b":1}`,
		"a name that is not a name":  `{"":1}`,
		"a name that is named twice": `{"a":1,"a":2}`,
	} {
		err := send(facts)
		if !errors.Is(err, graphhistory.ErrInvalid) {
			t.Errorf("%s were answered with %v, and not as attributes that are not valid", what, err)
		}
	}
	tooManyEntries := make([]string, edgeFactsItems+1)
	for i := range tooManyEntries {
		tooManyEntries[i] = fmt.Sprintf(`"k%d":"v"`, i)
	}
	for _, bad := range []struct{ what, facts string }{
		{"a fact that is null", `{"a":null}`},
		{"a fact that is an object that holds an object", `{"a":{"k":{"x":"y"}}}`},
		{"a fact that is a list of numbers", `{"a":[1,2]}`},
		{"a fact that is a list that holds a list", `{"a":[["x"]]}`},
		{"a fact that is a map of numbers", `{"a":{"k":1}}`},
		{"a fact that is a map that names a key twice", `{"a":{"k":"v","k":"w"}}`},
		{"a fact that is a list of more items than a fact holds", `{"a":[` + strings.Repeat(`"x",`, edgeFactsItems) + `"x"]}`},
		{"a fact that is a map of more entries than a fact holds", `{"a":{` + strings.Join(tooManyEntries, ",") + `}}`},
		{"a fact that is a text with a control character", `{"a":"\u0007"}`},
		{"a fact that is a text with a character that sets the direction of text", `{"a":"\u202e"}`},
		{"a fact that is a map whose key holds a control character", `{"a":{"\u0007":"v"}}`},
	} {
		if err := send(bad.facts); !errors.Is(err, graphhistory.ErrInvalid) {
			t.Errorf("attributes with %s were answered with %v, and not as attributes that are not valid", bad.what, err)
		}
	}
	k.settle()
	if links := k.neighbourhood(allow, w0, 0, 1).Links; !slices.EqualFunc(links, taken, func(a, b graphhistory.Link) bool {
		return a.From == b.From && a.To == b.To && bytes.Equal(a.Attributes, b.Attributes)
	}) {
		t.Errorf("attributes that are not valid changed what was held: %v, and it was %v", links, taken)
	}
}
