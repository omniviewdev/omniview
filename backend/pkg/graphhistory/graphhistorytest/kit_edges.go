package graphhistorytest

import (
	"maps"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

// relationshipCounts reads how many live edges the catalog counts for each relationship of the allowed populations.
func (k *kit) relationshipCounts(allow []graphhistory.Population) map[string]int {
	k.t.Helper()
	catalog, err := k.b.Catalog(k.ctx, graphhistory.CatalogQuery{Allow: allow})
	k.must("Catalog", err)
	counts := make(map[string]int, len(catalog.Relationships))
	for _, entry := range catalog.Relationships {
		counts[entry.Name] = entry.Count
	}
	return counts
}

func sentenceEdgeOrigins(t T, harness Harness) {
	k := start(t, harness)
	widgets, gadgets := k.pop(typeWidgets), k.pop("gadgets")
	allow := []graphhistory.Population{widgets, gadgets}
	w0, g0 := ref(widgets, nameW0), ref(gadgets, nameG0)
	const first, second = "first", "second"
	declares := func(origin string) graphhistory.Edge { return edgeFrom(origin, w0, relUses, graphhistory.SenseForward) }
	k.list(widgets, upsert("", nameW0, "1"))
	k.list(gadgets, declaredBy(linked("", nameG0, "1", declares(first)), first))
	k.settle()
	k.give(gadgets, []graphhistory.Upsert{declaredBy(linked("", nameG0, "1", declares(first), declares(second)), first, second)})
	k.settle()

	// An edge is told by where it points, its relationship, its label and its sense, and not by the origin that declared it: two origins that
	// declare the same relationship declare one, a link and a count of its relationship. The first origin opened it: the seam does not say which of two
	// origins that declare an edge in one frame opens it.
	hood := k.neighbourhood(allow, g0, 0, 1)
	if len(hood.Links) != 1 {
		t.Fatalf("a relationship that two origins declare is %d links, and not one: %v", len(hood.Links), hood.Links)
	}
	if counts := k.relationshipCounts(allow); !maps.Equal(counts, map[string]int{relUses: 1}) {
		t.Errorf("the catalog counts %v for a relationship that two origins declare, and not one", counts)
	}
	opened := hood.Links[0].From

	// An origin that declares it later changes nothing: the edge stays as it was, and keeps the origin that opened it, which is the first to
	// have declared it.
	k.pass()
	k.give(gadgets, []graphhistory.Upsert{declaredBy(linked("", nameG0, "1", declares(second)), second)})
	k.settle()
	if links := k.neighbourhood(allow, g0, 0, 1).Links; len(links) != 1 || links[0].From != opened || links[0].To != "" {
		t.Errorf("an origin that declared a relationship that was declared already changed it: %v, which was opened at %s", links, opened)
	}

	// So an origin that did not open it does not close it by declaring none, and the origin that did closes it.
	k.give(gadgets, []graphhistory.Upsert{declaredBy(linked("", nameG0, "1"), second)})
	k.settle()
	if links := k.neighbourhood(allow, g0, 0, 1).Links; len(links) != 1 || links[0].To != "" {
		t.Errorf("an origin that did not open a relationship closed it by declaring none: %v", links)
	}
	k.pass()
	k.give(gadgets, []graphhistory.Upsert{declaredBy(linked("", nameG0, "1"), first)})
	k.settle()
	if links := k.neighbourhood(allow, g0, 0, 1).Links; len(links) != 0 {
		t.Errorf("the origin that opened a relationship did not close it by declaring none: %v", links)
	}
}

func sentenceEdgeRecreation(t T, harness Harness) {
	k := start(t, harness)
	widgets, gadgets := k.pop(typeWidgets), k.pop("gadgets")
	allow := []graphhistory.Population{widgets, gadgets}
	w0 := ref(widgets, nameW0)
	k.list(widgets, upsert("", nameW0, "1"))
	k.list(gadgets, incarnate(linked("", nameG0, "1", edgeTo(w0, relOwns, graphhistory.SenseInverse)), "object-1"))
	k.settle()
	begin := k.b.Clock()
	k.pass()

	// The name comes back as another object, which declares the same relationship that the one before it did.
	k.give(gadgets, []graphhistory.Upsert{incarnate(linked("", nameG0, "1", edgeTo(w0, relOwns, graphhistory.SenseInverse)), "object-2")})
	k.settle()
	end := k.b.Clock()
	versions := k.history(allow, gadgets, nameG0).Versions
	if len(versions) != twoVersions || versions[1].EndReason != graphhistory.EndRecreated {
		t.Fatalf("a name that another object took did not end the version of the object before it as recreated: %v", versions)
	}
	recreated := versions[0].From

	// The links of the object that went close when it was replaced, and the ones that the object that came declares open then, so that the
	// window tells both.
	var opening, closing int
	for _, change := range k.changes(allow, w0, 0, 1, begin, end, 0, "").Links {
		switch {
		case change.Kind == graphhistory.ChangeAdded && change.At == recreated:
			opening++
		case change.Kind == graphhistory.ChangeRemoved && change.At == recreated:
			closing++
		}
	}
	if opening != 1 || closing != 1 {
		t.Errorf("a resource that was recreated opened %d of its links and closed %d at the instant it was replaced, and not one of each", opening, closing)
	}
	if links := k.neighbourhood(allow, w0, 0, 1).Links; len(links) != 1 || links[0].From != recreated || links[0].To != "" {
		t.Errorf("the link of a resource that was recreated did not begin when it was: %v, and it was replaced at %s", links, recreated)
	}
}
