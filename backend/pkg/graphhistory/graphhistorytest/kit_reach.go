package graphhistorytest

import (
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

// leak marks everything that lies outside the allow list of a world: the names, the types, the scopes and the labels of what the caller may
// not read hold it, so that an answer that names one of them can be told by its text.
const leak = "LEAK"

// reachWorld records what a caller may read and what it may not. The caller reads the widgets of one namespace and the gadgets; it does not read
// the widgets of another namespace, and it does not read a type of its own. The gadget uses a widget of the other namespace and a resource of that
// type, and is used by neither; the widget of the other namespace and the resource of that type use a widget the caller may read. What the caller
// may not read is not observed any more: a read of what it may read that named such a population as not observed would show that it exists.
func (k *kit) reachWorld() ([]graphhistory.Population, graphhistory.Population, graphhistory.Population, graphhistory.Population, graphhistory.Population) {
	inside := graphhistory.Population{Environment: k.env, Type: typeWidgets, Scope: scopeOf("a")}
	other := graphhistory.Population{Environment: k.env, Type: typeWidgets, Scope: scopeOf(leak + "-b")}
	gadgets, vault := k.pop("gadgets"), k.pop(leak+"vault")
	w0 := ref(inside, nameW0)
	secret := ref(vault, leak+"-s0")
	hidden := ref(other, leak+"-w")
	labelled := func(resource graphhistory.Upsert) graphhistory.Upsert {
		resource.Labels = map[string]string{labelRev: "1", "leak-label": leak + "-VALUE"}
		return resource
	}
	k.list(inside, upsert(inside.Scope, nameW0, "1"), upsert(inside.Scope, nameW1, "1"))
	k.list(other, labelled(linked(other.Scope, leak+"-w", "1", edgeTo(w0, "uses", graphhistory.SenseForward))))
	k.list(vault, labelled(linked("", leak+"-s0", "1", edgeTo(w0, "uses", graphhistory.SenseForward))))
	k.list(gadgets, linked("", nameG0, "1", edgeTo(w0, relOwns, graphhistory.SenseInverse), edgeTo(secret, "uses", graphhistory.SenseForward), edgeTo(hidden, "uses", graphhistory.SenseForward)))
	k.must("Reset", k.b.Reset(other, graphhistory.ResetStopped))
	k.must("Reset", k.b.Reset(vault, graphhistory.ResetStopped))
	k.flush()
	return []graphhistory.Population{inside, gadgets}, inside, gadgets, other, vault
}

func sentenceReachRoots(t T, harness Harness) {
	k := start(t, harness)
	allow, _, _, other, vault := k.reachWorld()
	roots := map[string]graphhistory.Ref{
		"a resource of a namespace outside the list": ref(other, leak+"-w"), "a resource of a type outside the list": ref(vault, leak+"-s0"),
		"a resource that was never recorded": ref(vault, leak+"-never"),
	}
	for what, root := range roots {
		if _, err := k.b.History(k.ctx, graphhistory.HistoryQuery{Node: root, From: "", To: "", Limit: pageSize, Cursor: "", Allow: allow}); !notFound(err) {
			t.Errorf("the history of %s was answered with %v, and not as one that is not found", what, err)
		}
		if _, err := k.b.Neighbourhood(k.ctx, graphhistory.NeighbourhoodQuery{Root: root, At: "", Up: 1, Down: 1, Relationships: nil, MaxNodes: 0, Allow: allow}); !notFound(err) {
			t.Errorf("the neighbourhood of %s was answered with %v, and not as one that is not found", what, err)
		}
		if _, err := k.b.Changes(k.ctx, graphhistory.ChangesQuery{
			Root: root, Up: 1, Down: 1, Relationships: nil, From: "", To: "", Limit: 0, Cursor: "", Allow: allow,
		}); !notFound(err) {
			t.Errorf("the changes of %s were answered with %v, and not as those of one that is not found", what, err)
		}
	}
	for what, query := range map[string]graphhistory.FindQuery{
		outsideType: findOf(leak+"vault", ""), "a namespace outside the list": {
			Environment: "", Type: typeWidgets, Scope: scopeOf(leak + "-b"), Prefix: "", At: "", Limit: 0, Cursor: "", Allow: nil, IncludeRemoved: false,
		},
	} {
		query.Environment, query.Allow = k.env, allow
		if _, err := k.b.Find(k.ctx, query); !notFound(err) {
			t.Errorf("a find of %s was answered with %v, and not as one that is not found", what, err)
		}
	}
	for what, units := range map[string][]graphhistory.Unit{
		outsideType: {unit(leak + "vault")}, "a namespace outside the list": {{Type: typeWidgets, Scope: scopeOf(leak + "-b")}},
	} {
		if _, err := k.b.Coverage(k.ctx, graphhistory.CoverageQuery{Environment: k.env, Units: units, Type: "", From: "", To: "", Allow: allow}); !notFound(err) {
			t.Errorf("the coverage of %s was answered with %v, and not as one that is not found", what, err)
		}
	}
}

func sentenceReachAnswers(t T, harness Harness) {
	k := start(t, harness)
	allow, inside, gadgets, _, _ := k.reachWorld()
	w0, g0 := ref(inside, nameW0), ref(gadgets, nameG0)

	// A resource outside the list is not a node of a neighbourhood or of changes, nor is walked through, and a link to it is not returned.
	hood := k.neighbourhood(allow, g0, twoLevels, twoLevels)
	wantReached(t, "the neighbourhood of a resource with relationships to resources outside the list", hood, map[string]int{nameG0: 0, nameW0: -1})
	if len(hood.Links) != 1 || hood.Truncation.Truncated || trace(hood) {
		t.Errorf("the neighbourhood holds %d links, says %v, or names what lies outside the list: %+v", len(hood.Links), hood.Truncation, hood)
	}
	changes := k.changes(allow, w0, twoLevels, twoLevels, "", "", 0, "")
	wantKinds(t, "changes around a resource with relationships to resources outside the list", changes, map[string]string{nameW0: changeAdded, nameG0: changeAdded, linkG0W0: changeAdded})
	if trace(changes) {
		t.Errorf("changes name what lies outside the list: %+v", changes)
	}

	// A find reads the scopes of its type that the list holds, and no other.
	found := k.find(allow, findOf(typeWidgets, ""))
	wantList(t, "the widgets that the list holds", matchNames(found.Matches), []string{"namespace=a|w-0", "namespace=a|w-1"})
	if trace(found) {
		t.Errorf("a find names what lies outside the list: %+v", found)
	}
	if found.Coverage.Partial || found.Coverage.UnobservedTotal != 0 {
		t.Errorf("a find of a type that the list holds one scope of counts a scope outside the list as not observed: %+v", found.Coverage)
	}

	// Coverage discovers the populations of the list, and the catalog counts what they hold and the relationships between what they hold.
	discovered, err := k.b.Coverage(k.ctx, graphhistory.CoverageQuery{Environment: k.env, Units: nil, Type: "", From: "", To: "", Allow: allow})
	k.must("Coverage", err)
	var populations []graphhistory.Population
	for _, entry := range discovered.Populations {
		populations = append(populations, entry.Population)
	}
	slices.SortFunc(populations, comparePopulations)
	if !slices.Equal(populations, []graphhistory.Population{gadgets, inside}) || trace(discovered) {
		t.Errorf("coverage discovered %v, and not the two populations of the list, or names what lies outside it", populations)
	}
	catalog, err := k.b.Catalog(k.ctx, graphhistory.CatalogQuery{Allow: allow})
	k.must("Catalog", err)
	if len(catalog.Types) != 2 || len(catalog.Relationships) != 1 || catalog.Relationships[0] != (graphhistory.CatalogEntry{Name: relOwns, Count: 1}) ||
		len(catalog.LabelKeys) != 1 || catalog.LabelKeys[0] != (graphhistory.CatalogEntry{Name: labelRev, Count: labelledResources}) || trace(catalog) {
		t.Errorf("the catalog counts what lies outside the list: %+v", catalog)
	}
}

func sentenceReachStatements(t T, harness Harness) {
	k := start(t, harness)
	allow, _, _, _, _ := k.reachWorld()
	for what, text := range map[string]string{
		outsideType: "MATCH (n:" + leak + "vault {env: $env}) RETURN n", "its names": "MATCH (n:" + leak + "vault {env: $env}) RETURN n.name",
		"the widgets":                       "MATCH (w:widgets {env: $env}) RETURN w.name ORDER BY w.name",
		"every relationship of the gadgets": "MATCH (g:gadgets {env: $env})-[r]->(x) RETURN g.name, r, x.name",
	} {
		result, err := k.statement(allow, text, 0)
		if notFound(err) {
			continue
		}
		k.must(what, err)
		if validation := result.ValidateWithin(allow); validation != nil || trace(k.read(result)) || trace(result.Envelope) {
			t.Errorf("the answer to a statement of %s names what lies outside the list, or breaks the rules of the seam: %v", what, validation)
		}
	}
	widgets, err := k.statement(allow, "MATCH (w:widgets {env: $env}) RETURN w.name ORDER BY w.name", 0)
	k.must("the widgets", err)
	wantList(t, "the widgets that a statement reads", k.read(widgets).column(0), []string{nameW0, nameW1})
	relationships, err := k.statement(allow, "MATCH (g:gadgets {env: $env})-[r]->(x) RETURN g.name, r, x.name", 0)
	k.must("the relationships of the gadgets", err)
	if doc := k.read(relationships); len(doc.Rows) != 1 || len(doc.Graph.Edges) != 1 || doc.Graph.Edges[0].Type != relOwns {
		t.Errorf("a statement read the relationships of a resource that has some to resources outside the list: %+v", doc.Graph.Edges)
	}
}
