package graphhistorytest

import (
	"errors"
	"slices"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

// inFindOrder orders two resources as the matches of a find come: by environment, type, scope key and name, byte for byte.
func inFindOrder(a, b graphhistory.Ref) int {
	for _, pair := range [...][2]string{{string(a.Environment), string(b.Environment)}, {a.Type, b.Type}, {a.Scope, b.Scope}, {a.Name, b.Name}} {
		if order := strings.Compare(pair[0], pair[1]); order != 0 {
			return order
		}
	}
	return 0
}

// refsOf lists the resources of matches, in the order the matches came in.
func refsOf(matches []graphhistory.Match) []graphhistory.Ref {
	refs := make([]graphhistory.Ref, len(matches))
	for i, match := range matches {
		refs[i] = match.Ref
	}
	return refs
}

// byKey is a query of a find that names a key and nothing else, across every environment and type that the list holds.
func byKey(allow []graphhistory.Population, key graphhistory.Key) graphhistory.FindQuery {
	return graphhistory.FindQuery{
		Environment: "", Type: "", Scope: "", Prefix: "", Name: "", Labels: nil, Key: key, At: "", Limit: 0, Cursor: "", Allow: allow, IncludeRemoved: false,
	}
}

func sentenceFindKeyAcrossEnvironments(t T, harness Harness) {
	k := start(t, harness)
	other := k.environment("other")
	widgets, gadgets := k.pop(typeWidgets), k.pop("gadgets")
	abroad := graphhistory.Population{Environment: other, Type: typeWidgets, Scope: ""}
	allow := []graphhistory.Population{widgets, gadgets, abroad}
	k.give(widgets, []graphhistory.Upsert{
		keyed("", nameW0, "1", held(kindID, valueV1)), keyed("", nameW1, "1", referring(kindID, valueV1)), keyed("", nameW2, "1", held(kindID, valueV2)),
	})
	k.give(gadgets, []graphhistory.Upsert{keyed("", nameG0, "1", held(kindID, valueV1))})
	k.give(abroad, []graphhistory.Upsert{keyed("", nameW0, "1", held(kindID, valueV1)), keyed("", nameW1, "1", held(kindID, valueV2))})
	k.settle()
	holders := []graphhistory.Ref{ref(widgets, nameW0), ref(gadgets, nameG0), ref(abroad, nameW0)}
	slices.SortFunc(holders, inFindOrder)

	found := k.findAll(byKey(allow, held(kindID, valueV1)))
	if got := refsOf(found); !slices.Equal(got, holders) {
		t.Errorf("a find by a key holds %v, and not the resources that hold it, in order of environment, type, scope key and name: %v", got, holders)
	}
	// A reference to a value is not a holder of it, and is found by the key it refers to.
	if got := refsOf(k.findAll(byKey(allow, referring(kindID, valueV1)))); !slices.Equal(got, []graphhistory.Ref{ref(widgets, nameW1)}) {
		t.Errorf("a find by a key that a resource refers to holds %v", got)
	}
	// A key narrows a find of one environment, or one type, and does not need it.
	query := byKey(allow, held(kindID, valueV1))
	query.Environment = other
	if got := refsOf(k.findAll(query)); !slices.Equal(got, []graphhistory.Ref{ref(abroad, nameW0)}) {
		t.Errorf("a find by a key in one environment holds %v", got)
	}
	query = byKey(allow, held(kindID, valueV1))
	query.Type = typeWidgets
	typed := []graphhistory.Ref{ref(widgets, nameW0), ref(abroad, nameW0)}
	slices.SortFunc(typed, inFindOrder)
	if got := refsOf(k.findAll(query)); !slices.Equal(got, typed) {
		t.Errorf("a find by a key of one type holds %v, and not %v", got, typed)
	}

	// The pages hold every match once, in order, though the order crosses types and environments.
	query = byKey(allow, held(kindID, valueV1))
	query.Limit = 1
	var paged []graphhistory.Match
	for range attempts {
		page, err := k.b.Find(k.ctx, query)
		k.must("Find", err)
		paged = append(paged, page.Matches...)
		if len(page.Matches) > 1 {
			t.Errorf("a page of one match holds %d", len(page.Matches))
		}
		if query.Cursor = page.Next; query.Cursor == "" {
			break
		}
	}
	if got := refsOf(paged); !slices.Equal(got, holders) {
		t.Errorf("the pages of a find by a key hold %v, and not %v", got, holders)
	}
}

func sentenceFindLabelsAndName(t T, harness Harness) {
	k := start(t, harness)
	widgets, gadgets := k.pop(typeWidgets), k.pop("gadgets")
	allow := []graphhistory.Population{widgets, gadgets}
	labelled := func(name, revision, tier string) graphhistory.Upsert {
		resource := upsert("", name, revision)
		resource.Labels[labelTier] = tier
		return resource
	}
	k.give(widgets, []graphhistory.Upsert{
		labelled(nameW0, "1", "web"), labelled(nameW1, "1", "db"), labelled(nameW2, "2", "web"), labelled("w-10", "1", "web"),
	})
	k.give(gadgets, []graphhistory.Upsert{labelled(nameW1, "1", "web")})
	k.settle()
	query := func(labels map[string]string, name string) graphhistory.FindQuery {
		return graphhistory.FindQuery{
			Environment: "", Type: "", Scope: "", Prefix: "", Name: name, Labels: labels, Key: noKey(), At: "", Limit: 0, Cursor: "", Allow: allow, IncludeRemoved: false,
		}
	}
	names := func(find graphhistory.FindQuery) []string {
		k.t.Helper()
		return matchNames(k.findAll(find))
	}
	// A resource is found by labels only when it carries every one of them.
	wantList(t, "the resources that carry both labels", names(query(map[string]string{labelRev: "1", labelTier: tierWeb}, "")), []string{matchW1, "|w-0", "|w-10"})
	wantList(t, "the resources that carry one label", names(query(map[string]string{labelTier: tierWeb}, "")), []string{matchW1, "|w-0", "|w-10", "|w-2"})
	wantList(t, "the resources that carry a label with another value", names(query(map[string]string{labelTier: "cache"}, "")), []string{})
	// A name is matched in full, in every type, and not as a prefix.
	wantList(t, "the resources of every type that have a name", names(query(nil, nameW1)), []string{matchW1, matchW1})
	wantList(t, "the resources that have a name and carry a label", names(query(map[string]string{labelTier: "db"}, nameW1)), []string{matchW1})
	wantList(t, "the resources that have a name that none has", names(query(nil, "w")), []string{})
	crowd := make(map[string]string, graphhistory.MaxFindLabels+1)
	for i := range graphhistory.MaxFindLabels + 1 {
		crowd["label-"+string(rune('a'+i))] = "x"
	}
	if _, err := k.b.Find(k.ctx, query(crowd, "")); !errors.Is(err, graphhistory.ErrInvalid) {
		t.Errorf("a find of more labels than the bound was answered with %v, and not as one that is not valid", err)
	}
}

func sentenceFindKeyAsOfAnInstant(t T, harness Harness) {
	k := start(t, harness)
	widgets := k.pop(typeWidgets)
	allow := []graphhistory.Population{widgets}
	k.give(widgets, []graphhistory.Upsert{keyed("", nameW0, "1", held(kindID, valueV1))})
	first := k.mark()
	k.give(widgets, []graphhistory.Upsert{keyed("", nameW0, "1", held(kindID, valueV2))})
	second := k.mark()
	at := func(key graphhistory.Key, instant graphhistory.Instant, removed bool) []graphhistory.Match {
		query := byKey(allow, key)
		query.At, query.IncludeRemoved = instant, removed
		return k.findAll(query)
	}
	// A resource is found by the keys it carried at the instant, and not by those it carries now.
	if got := at(held(kindID, valueV1), first, false); len(got) != 1 {
		t.Errorf("a find as of an instant does not find the resource by the key it carried then: %v", got)
	}
	if got := at(held(kindID, valueV2), first, false); len(got) != 0 {
		t.Errorf("a find as of an instant finds a resource by a key it carries only later: %v", got)
	}
	if got := at(held(kindID, valueV1), "", false); len(got) != 0 {
		t.Errorf("a find of now finds a resource by a key that it no longer carries: %v", got)
	}
	if got := at(held(kindID, valueV2), second, false); len(got) != 1 {
		t.Errorf("a find as of an instant does not find the resource by the key it carries: %v", got)
	}

	// A resource that was removed is found, when asked for, by the keys of the last state it had.
	k.give(widgets, nil, remove("", nameW0))
	k.settle()
	if got := at(held(kindID, valueV2), "", false); len(got) != 0 {
		t.Errorf("a find of what exists finds a resource that was removed: %v", got)
	}
	gone := at(held(kindID, valueV2), "", true)
	if len(gone) != 1 || !gone[0].Removed {
		t.Errorf("a find that asks for what was removed does not find the resource by the key of its last state: %v", gone)
	}
	if got := at(held(kindID, valueV1), "", true); len(got) != 0 {
		t.Errorf("a find that asks for what was removed finds the resource by a key that it did not carry at the end: %v", got)
	}
}

func sentenceFindNeedsAScope(t T, harness Harness) {
	k := start(t, harness)
	widgets := k.pop(typeWidgets)
	allow := []graphhistory.Population{widgets}
	k.give(widgets, []graphhistory.Upsert{keyed("", nameW0, "1", held(kindID, valueV1))})
	k.settle()
	refused := map[string]graphhistory.FindQuery{
		"nothing to find by":                {Environment: "", Type: "", Scope: "", Prefix: "", Name: "", Labels: nil, Key: noKey(), At: "", Limit: 0, Cursor: "", Allow: allow, IncludeRemoved: false},
		"no type and no key, label or name": {Environment: k.env, Type: "", Scope: "", Prefix: "w", Name: "", Labels: nil, Key: noKey(), At: "", Limit: 0, Cursor: "", Allow: allow, IncludeRemoved: false},
		"no environment and no key, label or name": {
			Environment: "", Type: typeWidgets, Scope: "", Prefix: "w", Name: "", Labels: nil, Key: noKey(), At: "", Limit: 0, Cursor: "", Allow: allow, IncludeRemoved: false,
		},
		"a scope with no type": {
			Environment: k.env, Type: "", Scope: scopeOf("a"), Prefix: "", Name: nameW0, Labels: nil, Key: noKey(), At: "", Limit: 0, Cursor: "", Allow: allow, IncludeRemoved: false,
		},
		"a key of no kind": {
			Environment: "", Type: "", Scope: "", Prefix: "", Name: "", Labels: nil, Key: graphhistory.Key{Kind: "", Value: valueV1, Relationship: ""}, At: "", Limit: 0,
			Cursor: "", Allow: allow, IncludeRemoved: false,
		},
	}
	for what, query := range refused {
		if _, err := k.b.Find(k.ctx, query); !errors.Is(err, graphhistory.ErrInvalid) {
			t.Errorf("a find with %s was answered with %v, and not as one that is not valid", what, err)
		}
	}
	// A key is enough to find by, and so is a name; a type of an environment is as it was.
	if len(k.findAll(byKey(allow, held(kindID, valueV1)))) != 1 {
		t.Errorf("a find that names a key and nothing else does not find the resource that holds it")
	}
	if len(k.find(allow, findOf(typeWidgets, "")).Matches) != 1 {
		t.Errorf("a find that names a type of an environment does not find what it holds")
	}
}
