package graphhistorytest

import (
	"maps"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

// kinds lists what a page of changes says happened to each resource and each link of it, by name: the resource, or the two ends of the link
// with an arrow.
func kinds(result graphhistory.ChangesResult) map[string]string {
	named := make(map[string]string, len(result.Nodes)+len(result.Links))
	for _, change := range result.Nodes {
		named[change.Ref.Name] = string(change.Kind)
	}
	for _, change := range result.Links {
		named[change.Link.Source.Name+"->"+change.Link.Target.Name] = string(change.Kind)
	}
	return named
}

// wantKinds says what a page of changes must hold: each of the changes of the window, and each of them once.
func wantKinds(t T, what string, result graphhistory.ChangesResult, want map[string]string) {
	t.Helper()
	got := kinds(result)
	switch entries := len(result.Nodes) + len(result.Links); {
	case !maps.Equal(got, want):
		t.Errorf("%s: the changes are %v, and not %v", what, got, want)
	case entries != len(want):
		t.Errorf("%s: the page holds %d changes, and not the %d of the window, each once", what, entries, len(want))
	}
}

// inOrder says that the instants of a list of entries do not go back.
func inOrder(t T, what string, instants []graphhistory.Instant) {
	t.Helper()
	var previous int64
	for _, at := range instants {
		micros := micros(t, "the instant of a change", at)
		if micros < previous {
			t.Errorf("%s: the changes are not in order of time: %d comes after %d", what, micros, previous)
		}
		previous = micros
	}
}

func sentenceChangesWindow(t T, harness Harness) {
	k := start(t, harness)
	widgets, gadgets := k.pop(typeWidgets), k.pop("gadgets")
	allow := []graphhistory.Population{widgets, gadgets}
	w0 := ref(widgets, nameW0)
	k.list(widgets, upsert("", nameW0, "1"))
	k.list(gadgets, linked("", nameG0, "1", edgeTo(w0, relOwns, graphhistory.SenseInverse)))
	k.settle()
	// The history starts with its first change, and the end of a window is part of it: the window that ends at that instant holds the change.
	first := k.history(allow, widgets, nameW0).Versions[0].From
	begin := k.b.Clock()
	k.change(widgets, nameW0, "2")
	k.settle()
	modified := k.history(allow, widgets, nameW0).Versions[0].From
	k.give(gadgets, []graphhistory.Upsert{linked("", nameG1, "1", edgeTo(w0, relOwns, graphhistory.SenseInverse))})
	k.settle()
	k.give(gadgets, nil, remove("", nameG0))
	k.settle()
	end := k.b.Clock()

	// What began, changed and ended in the window, and the relationships that began and ended, are told as what they are. A resource that was
	// linked to the root at the start of the window and at its end is looked at, and the one that was linked at either.
	window := k.changes(allow, w0, 0, 1, begin, end, 0, "")
	wantKinds(t, "the window", window, map[string]string{
		nameW0: changeModified, nameG1: changeAdded, nameG0: changeRemoved, "g-1->w-0": changeAdded, linkG0W0: changeRemoved,
	})
	inOrder(t, "the resources of the window", instantsOf(window.Nodes))
	for _, change := range window.Links {
		inOrder(t, "the relationships of the window", []graphhistory.Instant{begin, change.At, end})
	}

	// The window begins after its start and goes up to its end: a change at the start is not in it, and one at the end is.
	wantKinds(t, "the window that begins at a change", k.changes(allow, w0, 0, 1, modified, end, 0, ""), map[string]string{
		nameG1: changeAdded, nameG0: changeRemoved, "g-1->w-0": changeAdded, linkG0W0: changeRemoved,
	})
	wantKinds(t, "the window that ends at a change", k.changes(allow, w0, 0, 1, begin, modified, 0, ""), map[string]string{nameW0: changeModified})

	// A resource alone has the changes of itself.
	wantKinds(t, "a resource alone", k.changes(allow, w0, 0, 0, begin, end, 0, ""), map[string]string{nameW0: changeModified})
	wantKinds(t, "the window that ends at the first instant of the history", k.changes(allow, w0, 0, 0, "", first, 0, ""), map[string]string{nameW0: changeAdded})
}

// instantsOf lists the instants of the changes of resources.
func instantsOf(changes []graphhistory.NodeChange) []graphhistory.Instant {
	instants := make([]graphhistory.Instant, len(changes))
	for i, change := range changes {
		instants[i] = change.At
	}
	return instants
}

func sentenceChangesOfASharedCut(t T, harness Harness) {
	k := start(t, harness)
	widgets, many, few := k.pop(typeWidgets), k.pop(alphas), k.pop(gammas)
	allow := []graphhistory.Population{widgets, many, few}
	w0 := ref(widgets, nameW0)
	k.list(widgets, upsert("", nameW0, "1"))
	k.list(many, owners(w0, graphhistory.MaxNeighbourhoodNodes+1, "1")...)
	one := func(revision string) graphhistory.Upsert {
		return linked("", "the-one", revision, edgeTo(w0, relOwns, graphhistory.SenseInverse))
	}
	k.list(few, one("1"))
	k.settle()
	begin := k.b.Clock()
	k.give(few, []graphhistory.Upsert{one("2")})
	k.settle()

	// The neighbourhood holds the one resource of the small kind, so its window tells what changes of it.
	wantKinds(t, "a window around a resource with more neighbours than an answer holds", k.changes(allow, w0, 0, 1, begin, k.b.Clock(), 0, ""), map[string]string{"the-one": changeModified})
}

func sentenceChangesPages(t T, harness Harness) {
	k := start(t, harness)
	widgets, gadgets := k.pop(typeWidgets), k.pop("gadgets")
	allow := []graphhistory.Population{widgets, gadgets}
	w0 := ref(widgets, nameW0)
	const owned = 5
	k.list(widgets, upsert("", nameW0, "1"))
	k.list(gadgets, owners(w0, owned, "1")...)
	k.settle()
	for revision := range 3 {
		text := string(rune('2' + revision))
		k.give(widgets, []graphhistory.Upsert{upsert("", nameW0, text)})
		k.give(gadgets, owners(w0, owned, text))
		k.settle()
	}
	k.give(gadgets, nil, remove("", numbered("g", owned-1)))
	k.settle()
	end := k.b.Clock()

	whole := k.changes(allow, w0, 0, 1, "", end, graphhistory.MaxChangeEntries, "")
	every := changeNames(whole)
	if len(every) < changesPerOwned*owned || whole.Next != "" {
		t.Errorf("the window holds %d changes, which is not more than %d, or more than a page of the most the seam gives", len(every), changesPerOwned*owned)
	}
	slices.Sort(every)

	// The pages of a window hold every change of it once, in order of time, a page at a time.
	var paged []string
	var nodes, links []graphhistory.Instant
	pages := k.everyChange(allow, w0, 0, 1, "", end, pageOfFour)
	for i, page := range pages {
		if len(page.Nodes)+len(page.Links) > pageOfFour {
			t.Errorf("a page of four changes holds %d", len(page.Nodes)+len(page.Links))
		}
		if (page.Next == "") != (i == len(pages)-1) {
			t.Errorf("page %d of %d says %q is next", i+1, len(pages), page.Next)
		}
		paged = append(paged, changeNames(page)...)
		nodes = append(nodes, instantsOf(page.Nodes)...)
		for _, change := range page.Links {
			links = append(links, change.At)
		}
	}
	inOrder(t, "the resources of the pages", nodes)
	inOrder(t, "the relationships of the pages", links)
	slices.Sort(paged)
	if !slices.Equal(paged, every) {
		t.Errorf("the pages of a window hold %d changes, and its whole holds %d, which are not the same changes:\n%q\n%q", len(paged), len(every), paged, every)
	}
	if len(slices.Compact(slices.Clone(paged))) != len(paged) {
		t.Errorf("the pages of a window hold a change twice: %q", paged)
	}
}

// owners lists gadgets that a widget owns, at a revision.
func owners(owner graphhistory.Ref, n int, revision string) []graphhistory.Upsert {
	gadgets := make([]graphhistory.Upsert, n)
	for i := range gadgets {
		gadgets[i] = linked("", numbered("g", i), revision, edgeTo(owner, relOwns, graphhistory.SenseInverse))
	}
	return gadgets
}
