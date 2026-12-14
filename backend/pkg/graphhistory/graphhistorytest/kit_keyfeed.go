package graphhistorytest

import (
	"slices"
	"strconv"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

func sentenceKeyFeedDependsOnTheList(t T, harness Harness) {
	k := start(t, harness)
	widgets, gadgets := k.pop(typeWidgets), k.pop("gadgets")
	allow := []graphhistory.Population{widgets, gadgets}
	// The gadgets carry no key, and are not observed for the rest of the history; a widget carries one.
	k.list(widgets, keyed("", nameW0, "1", held(kindID, valueV1)))
	k.list(gadgets, upsert("", nameG0, "1"))
	k.must("Reset", k.b.Reset(gadgets, graphhistory.ResetStopped))
	k.settle()

	feed := k.keyChanges(allow, nil, "", "", 0, "")
	wantList(t, "the keys of the widgets", keyEntries(feed.Keys), []string{entryW0HoldsKey})
	// The feed reads every resource that the list holds, so it depends on every population of it: nothing was told of the gadgets because nobody saw them.
	if !feed.Coverage.Partial || !slices.Equal(feed.Coverage.Unobserved, []graphhistory.Population{gadgets}) {
		t.Errorf("a feed of keys of a list that holds a population that was not observed, and carries no key, says %+v, and not that the population was not observed", feed.Coverage)
	}
	// A list that holds the widgets alone has no such population.
	if only := k.keyChanges([]graphhistory.Population{widgets}, nil, "", "", 0, ""); only.Coverage.Partial {
		t.Errorf("a feed of keys of a list that holds populations that were observed says it is partial: %+v", only.Coverage)
	}
}

// scanWorld is resources that carry the most keys of a kind that a read of another kind leaves out, and then one that carries the key that it asks for: so that
// a page that looks at the changes of keys in order, and keeps those of the kind it names, has many to look at before the first it keeps.
func (k *kit) scanWorld() ([]graphhistory.Population, []string) {
	widgets := k.pop(typeWidgets)
	const resources = 3
	for i := range resources {
		keys := make([]graphhistory.Key, graphhistory.MaxKeys)
		for j := range keys {
			keys[j] = held(kindOther, "v-"+strconv.Itoa(i)+"-"+strconv.Itoa(j))
		}
		k.give(widgets, []graphhistory.Upsert{keyed("", numbered("w", i), "1", keys...)})
		k.settle()
	}
	k.give(widgets, []graphhistory.Upsert{keyed("", numbered("w", resources), "1", held(kindID, valueV1))})
	k.settle()
	return []graphhistory.Population{widgets}, []string{"added w-3 holds kit.id=v1"}
}

func sentenceKeyFeedMayBeCutByItsWork(t T, harness Harness) {
	k := start(t, harness)
	allow, want := k.scanWorld()
	// A read of the keys of one kind that few resources carry may be cut by the bound on its work before a page is full: the page is short, or empty, names
	// the cause of scan and has a cursor, and the caller goes on from it until there is none.
	const limit = 10
	var found []graphhistory.KeyChange
	cursor := ""
	for range attempts {
		page := k.keyChanges(allow, []string{kindID}, "", "", limit, cursor)
		found = append(found, page.Keys...)
		scanned := slices.Contains(page.Truncation.Causes, graphhistory.CauseScan)
		if page.Next != "" && len(page.Keys) < limit && !scanned {
			t.Errorf("a page of %d keys of a feed that goes on, when a page holds %d, does not say that the bound on its work ended it: %+v", len(page.Keys), limit, page.Truncation)
		}
		if scanned && page.Next == "" {
			t.Errorf("a page that the bound on its work ended has no cursor to go on from")
		}
		if cursor = page.Next; cursor == "" {
			break
		}
	}
	if cursor != "" {
		t.Fatalf("the pages of a feed of keys did not end in %d pages", attempts)
	}
	wantList(t, "the keys of the kind, found by following the cursor to the last page", keyEntries(found), want)
}
