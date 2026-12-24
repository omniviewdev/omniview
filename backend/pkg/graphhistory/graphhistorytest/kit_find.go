package graphhistorytest

import (
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

// findWorld records widgets in two namespaces, and a gadget whose name is that of a widget. It returns the allow list of the world.
func (k *kit) findWorld() []graphhistory.Population {
	widgets, gadgets := k.pop(typeWidgets), k.pop("gadgets")
	a, b := scopeOf("a"), scopeOf("b")
	k.list(
		widgets, upsert(a, "Web-1", "1"), upsert(a, "api-1", "1"), upsert(a, "api-2", "1"), upsert(a, "web-1", "1"), upsert(a, "web-10", "1"),
		upsert(a, "web-2", "1"), upsert(b, "web-1", "1"),
	)
	k.list(gadgets, upsert("", "web-1", "1"))
	k.flush()
	return []graphhistory.Population{widgets, gadgets}
}

// everyWidget is what a find of the widgets of findWorld holds, in order of scope key and then name, byte for byte.
func everyWidget() []string {
	return []string{
		"namespace=a|Web-1", "namespace=a|api-1", "namespace=a|api-2", matchWebA1, matchWebA10, "namespace=a|web-2", matchWebB1,
	}
}

func sentenceFindPrefix(t T, harness Harness) {
	k := start(t, harness)
	allow := k.findWorld()
	all := k.find(allow, findOf(typeWidgets, ""))
	wantList(t, "every widget, in order of scope key and name", matchNames(all.Matches), everyWidget())
	for _, match := range all.Matches {
		if match.Ref.Type != typeWidgets || match.Ref.Environment != k.env || match.State != graphhistory.NodeLive || match.Removed || match.RemovedAt != "" {
			t.Errorf("a widget that exists is not found as a live resource of its type: %v", match)
		}
	}
	wantList(
		t, "a prefix", matchNames(k.find(allow, findOf(typeWidgets, "web-")).Matches),
		[]string{matchWebA1, matchWebA10, "namespace=a|web-2", matchWebB1},
	)
	wantList(t, "a prefix that is the name of a resource", matchNames(k.find(allow, findOf(typeWidgets, "web-1")).Matches), []string{matchWebA1, matchWebA10, matchWebB1})
	wantList(t, "a prefix in another case", matchNames(k.find(allow, findOf(typeWidgets, "WEB")).Matches), []string{})
	wantList(t, "a prefix that holds a wildcard", matchNames(k.find(allow, findOf(typeWidgets, "web-*")).Matches), []string{})
	wantList(t, "a prefix of the names of another type", matchNames(k.find(allow, findOf("gadgets", "web")).Matches), []string{"|web-1"})
	narrow := findOf(typeWidgets, "web")
	narrow.Scope = scopeOf("b")
	wantList(t, "a prefix in one scope", matchNames(k.find(allow, narrow).Matches), []string{matchWebB1})
}

func sentenceFindPages(t T, harness Harness) {
	k := start(t, harness)
	allow := k.findWorld()
	var got []string
	cursor, pages := "", 0
	for range attempts {
		query := findOf(typeWidgets, "")
		query.Limit, query.Cursor = pageOfTwo, cursor
		page := k.find(allow, query)
		if len(page.Matches) > pageOfTwo {
			t.Errorf("a page of two matches holds %d", len(page.Matches))
		}
		got = append(got, matchNames(page.Matches)...)
		pages++
		if cursor = page.Next; cursor == "" {
			break
		}
	}
	if cursor != "" {
		t.Errorf("the pages of a find did not end in %d pages", attempts)
	}
	wantList(t, "the pages of a find, followed to the last", got, everyWidget())
	if pages < fewestPages {
		t.Errorf("seven matches in pages of two come in %d pages, and not in at least four", pages)
	}

	// A cursor holds no state of the history: a resource that is added between two pages is found or missed as it sorts, and none is
	// returned twice. The one that sorts after the last match of the page that was read is found by the pages that follow, and the one that
	// sorts before it is missed.
	first := findOf(typeWidgets, "")
	first.Limit = 2
	page := k.find(allow, first)
	// The cursor stands for the last match of this page, "api-1" of the namespace a: that "aaa-0" sorts before it, and "zzz-9" after it, is true of the page that
	// was read, so the page is checked before anything is added.
	wantList(t, "the first page of a find, before the history changes", matchNames(page.Matches), everyWidget()[:pageOfTwo])
	if page.Next == "" {
		t.Fatalf("a page of two matches of seven has no cursor")
	}
	widgets := k.pop(typeWidgets)
	k.give(widgets, []graphhistory.Upsert{upsert(scopeOf("a"), "aaa-0", "1"), upsert(scopeOf("a"), "zzz-9", "1")})
	k.flush()
	seen := matchNames(page.Matches)
	cursor = page.Next
	for range attempts {
		if cursor == "" {
			break
		}
		next := findOf(typeWidgets, "")
		next.Limit, next.Cursor = 2, cursor
		page = k.find(allow, next)
		seen = append(seen, matchNames(page.Matches)...)
		cursor = page.Next
	}
	if cursor != "" {
		t.Errorf("a find that went on while the history changed did not end in %d pages", attempts)
	}
	want := everyWidget()
	want = slices.Insert(want, len(want)-1, "namespace=a|zzz-9")
	wantList(t, "a find that went on while the history changed", seen, want)
}

func sentenceFindRemoved(t T, harness Harness) {
	k := start(t, harness)
	widgets := k.pop(typeWidgets)
	allow := []graphhistory.Population{widgets}
	k.list(widgets, upsert("", nameW0, "1"), upsert("", nameW1, "1"), upsert("", "w-2", "1"))
	k.settle()
	before := k.b.Clock()
	k.give(widgets, nil, remove("", nameW1))
	k.settle()
	k.give(widgets, []graphhistory.Upsert{upsert("", "w-3", "1")})
	k.settle()

	wantList(t, "what exists now", matchNames(k.find(allow, findOf(typeWidgets, "")).Matches), []string{matchW0, matchW2, "|w-3"})
	asked := findOf(typeWidgets, "")
	asked.IncludeRemoved = true
	found := k.find(allow, asked)
	wantList(t, "what exists now and what was removed", matchNames(found.Matches), []string{matchW0, matchW1, matchW2, "|w-3"})
	if len(found.Matches) == matchesWithRemoved {
		if gone := found.Matches[1]; !gone.Removed || gone.State != graphhistory.NodeRemoved || gone.RemovedAt == "" {
			t.Errorf("a resource that was removed is not found as the last state it had, removed: %v", gone)
		}
		if there := found.Matches[0]; there.Removed || there.RemovedAt != "" {
			t.Errorf("a resource that exists is found as one that was removed: %v", there)
		}
	}

	// As of an instant before the removal the resource exists, and says that it is gone now; one that began later is not found, as one that
	// was removed.
	then := findOf(typeWidgets, "")
	then.At = before
	wantList(t, "what existed before the removal", matchNames(k.find(allow, then).Matches), []string{matchW0, matchW1, matchW2})
	then.IncludeRemoved = true
	existed := k.find(allow, then)
	wantList(t, "what existed before the removal, asking for what was removed", matchNames(existed.Matches), []string{matchW0, matchW1, matchW2})
	for _, match := range existed.Matches {
		if match.Removed || (match.Ref.Name == nameW1) != (match.State == graphhistory.NodeRemoved) {
			t.Errorf("a resource of before the removal is not found as it stands now: %v", match)
		}
	}
}
