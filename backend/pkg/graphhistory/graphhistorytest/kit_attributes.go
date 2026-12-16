package graphhistorytest

import (
	"bytes"
	"encoding/json"
	"errors"
	"reflect"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

const (
	sentenceNamedFacts = "attributes: a node, a match and a version hold only the named facts of the state returned"
	sentenceBareFacts  = "attributes: a sensitive type has no facts, and a resource outside the list gives nothing"
	sentenceFactNames  = "attributes: a projection names at most sixteen facts, each a valid name"
	sentenceOneFact    = "attributes: a repeated name selects just one fact"
	factReady          = "ready"
	firstFacts         = `{"ready":false,"state.rank":9007199254740993,"other":"first"}`
	firstProjection    = `{"ready":false,"state.rank":9007199254740993}`
	lastFacts          = `{"ready":true,"other":"last"}`
	lastProjection     = `{"ready":true}`
)

func withFacts(resource graphhistory.Upsert, object string) graphhistory.Upsert {
	resource.Attributes = json.RawMessage(object)
	return resource
}

func wantFacts(t T, where string, got json.RawMessage, want string) {
	t.Helper()
	read := func(raw []byte) map[string]any {
		decoder := json.NewDecoder(bytes.NewReader(raw))
		decoder.UseNumber()
		var object map[string]any
		if err := decoder.Decode(&object); err != nil || !json.Valid(raw) || object == nil {
			t.Errorf("%s: not an object of recorded facts: %s", where, raw)
		}
		return object
	}
	if !reflect.DeepEqual(read(got), read([]byte(want))) {
		t.Errorf("%s: got facts %s, want %s", where, got, want)
	}
}

func sentenceRepeatedFact(t T, harness Harness) {
	k := start(t, harness)
	widgets := k.pop(typeWidgets)
	allow := []graphhistory.Population{widgets}
	root, far := ref(widgets, nameW0), ref(widgets, nameW1)
	k.list(widgets, linked("", nameW0, "1", edgeTo(far, relUses, graphhistory.SenseForward)), withFacts(upsert("", nameW1, "1"), lastFacts))
	k.flush()
	names := []string{factReady, factReady}
	var history graphhistory.HistoryQuery
	history.Node, history.Allow, history.Attributes = far, allow, names
	page, err := k.b.History(k.ctx, history)
	k.must("History", err)
	var hood graphhistory.NeighbourhoodQuery
	hood.Root, hood.Allow, hood.Attributes = far, allow, names
	around, err := k.b.Neighbourhood(k.ctx, hood)
	k.must("Neighbourhood", err)
	find := findOf(typeWidgets, "")
	find.Attributes, find.Name = names, nameW1
	found := k.find(allow, find)
	batch := linkedQuery(allow, []graphhistory.Ref{root}, typeWidgets)
	batch.Attributes = names
	listed := k.linked(batch)
	if len(page.Versions) != 1 || len(around.Nodes) != 1 || len(found.Matches) != 1 || len(listed.Roots) != 1 || len(listed.Roots[0].Nodes) != 1 {
		t.Fatalf("a repeated name lost the projected resource")
	}
	for _, raw := range []json.RawMessage{page.Versions[0].Attributes, around.Nodes[0].Attributes, found.Matches[0].Attributes, listed.Roots[0].Nodes[0].Attributes} {
		wantFacts(t, "a repeated name", raw, lastProjection)
		// A map decoder coalesces repeated members. Read the single name and boolean value as tokens too.
		decoder := json.NewDecoder(bytes.NewReader(raw))
		for _, want := range []any{json.Delim('{'), factReady, true, json.Delim('}')} {
			if got, tokenErr := decoder.Token(); tokenErr != nil || got != want {
				t.Errorf("wanted the fact once in %s, got %v instead of %v: %v", raw, got, want, tokenErr)
				break
			}
		}
	}
}

func sentenceAttributesOfEachState(t T, harness Harness) {
	k := start(t, harness)
	widgets := k.pop(typeWidgets)
	allow := []graphhistory.Population{widgets}
	root := ref(widgets, nameW0)
	k.list(widgets, withFacts(upsert("", nameW0, "1"), firstFacts))
	first := k.mark()
	k.give(widgets, []graphhistory.Upsert{withFacts(upsert("", nameW0, "1"), lastFacts)})
	k.flush()
	names := []string{factReady, "state.rank", "absent"}
	var hood graphhistory.NeighbourhoodQuery
	hood.Root, hood.Allow, hood.Attributes = root, allow, names
	find := findOf(typeWidgets, "")
	find.Attributes = names
	for _, state := range []struct {
		at   graphhistory.Instant
		want string
	}{{first, firstProjection}, {"", lastProjection}} {
		hood.At, find.At = state.at, state.at
		around, err := k.b.Neighbourhood(k.ctx, hood)
		k.must("Neighbourhood", err)
		found := k.find(allow, find)
		if len(around.Nodes) != 1 || len(found.Matches) != 1 {
			t.Fatalf("the resource with facts at %q is not in both reads: %v, %v", state.at, around.Nodes, found.Matches)
		}
		wantFacts(t, "node", around.Nodes[0].Attributes, state.want)
		wantFacts(t, "match", found.Matches[0].Attributes, state.want)
	}
	var history graphhistory.HistoryQuery
	history.Node, history.Allow, history.Attributes = root, allow, names
	page, err := k.b.History(k.ctx, history)
	k.must("History", err)
	if len(page.Versions) != twoVersions || page.Count != nil {
		t.Fatalf("a projection must keep both versions and give no count: %+v", page)
	}
	wantFacts(t, "last version", page.Versions[0].Attributes, lastProjection)
	wantFacts(t, "first version", page.Versions[1].Attributes, firstProjection)
	k.wantDefaultFacts(widgets, allow)
	k.give(widgets, nil, remove("", nameW0))
	k.flush()
	find.At, find.IncludeRemoved = "", true
	gone := k.find(allow, find)
	if len(gone.Matches) != 1 || !gone.Matches[0].Removed {
		t.Fatalf("removed match missing: %+v", gone.Matches)
	}
	wantFacts(t, "removed match", gone.Matches[0].Attributes, lastProjection)
}

func (k *kit) wantDefaultFacts(widgets graphhistory.Population, allow []graphhistory.Population) {
	k.t.Helper()
	hood := k.neighbourhood(allow, ref(widgets, nameW0), 0, 0)
	found := k.find(allow, findOf(typeWidgets, ""))
	page := k.history(allow, widgets, nameW0)
	if len(hood.Nodes) != 1 || len(found.Matches) != 1 || len(page.Versions) != twoVersions {
		k.t.Fatalf("a read without a projection lost a resource or a version")
	}
	if len(hood.Nodes[0].Attributes) != 0 || len(found.Matches[0].Attributes) != 0 {
		k.t.Errorf("a node or match returned facts when none were asked for")
	}
	wantFacts(k.t, "history without a projection", page.Versions[0].Attributes, lastFacts)
}

func sentenceBareAndHiddenFacts(t T, harness Harness) {
	k := start(t, harness)
	widgets, hidden := k.pop(typeWidgets), k.pop(leak)
	allow := []graphhistory.Population{widgets}
	root, outside := ref(widgets, nameW0), ref(hidden, nameW0)
	// A sensitive resource arrives without either labels or facts. Only the host knows why.
	bare := linked("", nameW0, "1", edgeTo(outside, relUses, graphhistory.SenseForward))
	bare.Labels = nil
	k.list(widgets, bare)
	k.list(hidden, withFacts(upsert("", nameW0, "1"), `{"ready":"LEAK"}`))
	k.flush()
	names := []string{factReady}
	var hood graphhistory.NeighbourhoodQuery
	hood.Root, hood.Allow, hood.Attributes, hood.Down = root, allow, names, 1
	around, err := k.b.Neighbourhood(k.ctx, hood)
	k.must("Neighbourhood", err)
	find := findOf("", "")
	find.Name, find.Attributes = nameW0, names
	found := k.find(allow, find)
	var history graphhistory.HistoryQuery
	history.Node, history.Allow, history.Attributes = root, allow, names
	page, err := k.b.History(k.ctx, history)
	k.must("History", err)
	if len(around.Nodes) != 1 || len(found.Matches) != 1 || len(page.Versions) != 1 || trace(around) || trace(found) || trace(page) {
		t.Fatalf("a projected read lost the visible resource or told of the other: %+v, %+v, %+v", around, found, page)
	}
	wantFacts(t, "sensitive node", around.Nodes[0].Attributes, "{}")
	wantFacts(t, "sensitive match", found.Matches[0].Attributes, "{}")
	wantFacts(t, "sensitive version", page.Versions[0].Attributes, "{}")
	history.Node = outside
	if _, err = k.b.History(k.ctx, history); !notFound(err) {
		t.Errorf("history projected a resource outside the list: %v", err)
	}
}

func sentenceAttributeBounds(t T, harness Harness) {
	k := start(t, harness)
	widgets := k.pop(typeWidgets)
	k.snapshot(widgets, nameW0)
	k.flush()
	root, allow := ref(widgets, nameW0), []graphhistory.Population{widgets}
	var history graphhistory.HistoryQuery
	history.Node, history.Allow = root, allow
	var hood graphhistory.NeighbourhoodQuery
	hood.Root, hood.Allow = root, allow
	find := findOf(typeWidgets, "")
	find.Allow, find.Environment = allow, k.env
	batch := linkedQuery(allow, []graphhistory.Ref{root}, typeWidgets)
	check := func(names []string, valid bool) {
		t.Helper()
		history.Attributes, hood.Attributes, find.Attributes, batch.Attributes = names, names, names, names
		_, h := k.b.History(k.ctx, history)
		_, n := k.b.Neighbourhood(k.ctx, hood)
		_, f := k.b.Find(k.ctx, find)
		_, b := k.b.Linked(k.ctx, batch)
		for read, err := range map[string]error{"history projection": h, "node projection": n, "match projection": f, "linked projection": b} {
			if valid && err != nil || !valid && !errors.Is(err, graphhistory.ErrInvalid) {
				t.Errorf("%s of %q: valid=%t, got %v", read, names, valid, err)
			}
		}
	}
	longest := strings.Repeat("a", graphhistory.MaxAttributeNameBytes)
	names := []string{longest, "state.A1"}
	for len(names) < graphhistory.MaxAttributeNames {
		names = append(names, strings.Repeat("b", len(names)))
	}
	check(names, true)
	check(append(names, "another"), false)
	for _, bad := range []string{"", "A", "a_b", "é", "a/b", longest + "a"} {
		check([]string{bad}, false)
	}
}
