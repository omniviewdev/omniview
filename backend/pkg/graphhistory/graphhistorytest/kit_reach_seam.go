package graphhistorytest

import (
	"errors"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

// keyReachWorld records what a caller may read and what it may not, for the reads that keys and links make possible. The caller reads the widgets of
// one namespace. The widgets of another namespace and a type of its own hold the key that the caller's widgets refer to, and refer to the key that one
// of the caller's widgets holds, so that a rule joins them either way; one of the caller's widgets also declares a relationship to the other namespace.
// None of what the caller may not read is observed any more.
func (k *kit) keyReachWorld() ([]graphhistory.Population, graphhistory.Population, graphhistory.Population, graphhistory.Population) {
	inside := graphhistory.Population{Environment: k.env, Type: typeWidgets, Scope: scopeOf("a")}
	other := graphhistory.Population{Environment: k.env, Type: typeWidgets, Scope: scopeOf(leak + "-b")}
	vault := k.pop(leak + "vault")
	k.rules(ruleFor(kindID, graphhistory.SenseForward, graphhistory.KeyStrong))
	k.list(inside,
		keyed(inside.Scope, nameW0, "1", held(kindID, valueV1), referring(kindID, valueV2)),
		withEdge(keyed(inside.Scope, nameW1, "1", referring(kindID, valueV2)), ref(other, leak+"-w")),
	)
	k.list(other, keyed(other.Scope, leak+"-w", "1", held(kindID, valueV2), referring(kindID, valueV1)))
	k.list(vault, keyed("", leak+"-s0", "1", held(kindID, valueV2), referring(kindID, valueV1)))
	k.must("Reset", k.b.Reset(other, graphhistory.ResetStopped))
	k.must("Reset", k.b.Reset(vault, graphhistory.ResetStopped))
	k.flush()
	return []graphhistory.Population{inside}, inside, other, vault
}

// withEdge gives a resource a relationship that it declares to another.
func withEdge(resource graphhistory.Upsert, target graphhistory.Ref) graphhistory.Upsert {
	resource.Edges, resource.EdgeOrigins = []graphhistory.Edge{edgeTo(target, relUses, graphhistory.SenseForward)}, []string{kitOrigin}
	return resource
}

func sentenceReachKeys(t T, harness Harness) {
	k := start(t, harness)
	allow, inside, other, _ := k.keyReachWorld()
	w0 := ref(inside, nameW0)
	// A key begins in a resource that the list holds, and one in a resource that it does not.
	before := k.mark()
	k.give(inside, []graphhistory.Upsert{keyed(inside.Scope, nameW0, "1", held(kindID, valueV1), referring(kindID, valueV2), held(kindOther, valueV3))})
	k.give(other, []graphhistory.Upsert{keyed(other.Scope, leak+"-w", "1", held(kindID, valueV2), referring(kindID, valueV1), held(kindOther, leak+"-x"))})
	k.settle()

	// A link is made between resources that the list holds, and a resource outside it is neither a node nor a link of a read of it.
	hood := k.walk(allow, w0, twoLevels, twoLevels)
	wantReached(t, "the neighbourhood of a resource whose keys join resources outside the list", hood, map[string]int{nameW0: 0})
	if len(hood.Links) != 0 || trace(hood) {
		t.Errorf("the neighbourhood holds links that keys made to what lies outside the list, or names it: %+v", hood)
	}
	changes := k.changesAround(allow, w0, "", "", true)
	if len(changes.Links) != 0 || trace(changes) {
		t.Errorf("changes name what lies outside the list, or the links that keys made to it: %+v", changes)
	}
	diff := k.diff(allow, w0, before, "", true)
	if len(diff.Links) != 0 || trace(diff) {
		t.Errorf("a diff names what lies outside the list, or the links that keys made to it: %+v", diff)
	}
	wantList(t, "the keys that a diff tells of what the list holds", keyEntries(diff.Keys), []string{"added w-0 holds kit.other=v3"})

	// A find by a key finds what the list holds, and the key of what lies outside it finds nothing.
	for what, key := range map[string]graphhistory.Key{
		"a key that a resource outside the list holds": held(kindID, valueV2), "a key that a resource outside the list refers to": referring(kindID, valueV1),
	} {
		if found := k.findAll(byKey(allow, key)); len(found) != 0 || trace(found) {
			t.Errorf("a find by %s found %v", what, found)
		}
	}
	wantList(t, "the holders of a key that the list holds", k.holdersOf(allow, held(kindID, valueV1)), []string{nameW0})

	// The feed of keys tells the keys of what the list holds, and never of what lies outside it.
	feed := k.keyChanges(allow, nil, "", "", 0, "")
	wantList(t, "the keys that the feed of keys tells", keyEntries(feed.Keys), []string{
		entryW0HoldsKey, "added w-0 holds kit.other=v3", "added w-0 uses kit.id=v2", "added w-1 uses kit.id=v2",
	})
	if trace(feed) {
		t.Errorf("the feed of keys names what lies outside the list: %+v", feed)
	}
}

func sentenceReachWalks(t T, harness Harness) {
	k := start(t, harness)
	allow, inside, other, vault := k.keyReachWorld()
	w0, w1, hidden := ref(inside, nameW0), ref(inside, nameW1), ref(other, leak+"-w")

	// A path starts and ends at resources that the list holds, and crosses nothing that it does not.
	for what, query := range map[string]graphhistory.PathQuery{
		"a resource outside the list": {From: w0, To: hidden, Direction: graphhistory.PathAny, At: "", MaxHops: 0, Relationships: nil, Links: true, Allow: allow},
		"from a resource outside the list": {
			From: hidden, To: w0, Direction: graphhistory.PathAny, At: "", MaxHops: 0, Relationships: nil, Links: true, Allow: allow,
		},
	} {
		if _, err := k.b.Path(k.ctx, query); !notFound(err) {
			t.Errorf("a path to or %s was answered with %v, and not as one that is not found", what, err)
		}
	}
	// The one way from a widget to the other goes through resources that the list does not hold, by a link of keys and by a relationship.
	through := graphhistory.PathQuery{From: w0, To: w1, Direction: graphhistory.PathAny, At: "", MaxHops: 0, Relationships: nil, Links: true, Allow: allow}
	if route := k.path(through); route.Found || trace(route) {
		t.Errorf("a path crosses a resource that lies outside the list: %v", pathNames(route))
	}

	// A feed reads the populations of the list, and tells no relationship to a resource outside it.
	if _, err := k.populationChanges(allow, []graphhistory.Population{other}, "", "", 0, ""); !notFound(err) {
		t.Errorf("the feed of a population outside the list was answered with %v, and not as one that is not found", err)
	}
	feed := k.feed(allow, []graphhistory.Population{inside}, "", "")
	wantList(t, "the resources that the feed of the list tells", nodeEntries(feed.Nodes), []string{"added w-0", "added w-1"})
	if len(feed.Links) != 0 || trace(feed) {
		t.Errorf("the feed of a population tells a relationship to a resource outside the list, or names one: %+v", feed)
	}

	// A read of runs by populations names none outside the list either.
	if _, err := k.b.PopulationActionRuns(k.ctx, runsOf([]graphhistory.Population{vault}, allow)); !notFound(err) {
		t.Errorf("a read of the runs of a population outside the list was answered with %v, and not as one that is not found", err)
	}
	if _, err := k.b.Diff(k.ctx, graphhistory.DiffQuery{
		Root: hidden, Up: 1, Down: 1, Relationships: nil, Links: true, From: graphhistory.InstantFromMicros(1), To: "", Allow: allow,
	}); !errors.Is(err, graphhistory.ErrNotFound) {
		t.Errorf("a diff around a resource outside the list was answered with %v, and not as one that is not found", err)
	}
}

// findReach is what a find that names no environment and no type may read, and what it may not: the populations of a world that findReachWorld records.
type findReach struct {
	allow               []graphhistory.Population
	inside, abroad      graphhistory.Population
	other, vault, exile graphhistory.Population
}

// findReachWorld records, for the finds that name no environment and no type, what the caller may read and what it may not. The caller reads the widgets of one namespace of the
// environment of the kit, and the gadgets of an environment of its own. The widgets of another namespace, a type of its own and a whole environment of its own are outside the
// list, and the resources of each carry the label and have the names that the resources of the list carry and have. None of what the caller may not read is observed any more.
func (k *kit) findReachWorld() *findReach {
	world := &findReach{
		allow:  nil,
		inside: graphhistory.Population{Environment: k.env, Type: typeWidgets, Scope: scopeOf("a")},
		abroad: graphhistory.Population{Environment: k.environment("abroad"), Type: typeGadgets, Scope: ""},
		other:  graphhistory.Population{Environment: k.env, Type: typeWidgets, Scope: scopeOf(leak + "-b")},
		vault:  k.pop(leak + "vault"),
		exile:  graphhistory.Population{Environment: k.environment("exile"), Type: typeWidgets, Scope: ""},
	}
	world.allow = []graphhistory.Population{world.inside, world.abroad}
	labelled := func(scope, name, tier string) graphhistory.Upsert {
		resource := upsert(scope, name, "1")
		resource.Labels[labelTier] = tier
		return resource
	}
	k.list(world.inside, labelled(world.inside.Scope, nameW0, tierWeb), labelled(world.inside.Scope, nameW1, "db"))
	k.list(world.abroad, labelled("", nameW0, tierWeb))
	k.list(world.other, labelled(world.other.Scope, nameW0, tierWeb), labelled(world.other.Scope, nameW1, "db"))
	k.list(world.vault, labelled("", nameW0, tierWeb), labelled("", leak+"-s0", tierWeb))
	k.list(world.exile, labelled("", nameW0, tierWeb), labelled("", nameW1, "db"))
	for _, hidden := range []graphhistory.Population{world.other, world.vault, world.exile} {
		k.must("Reset", k.b.Reset(hidden, graphhistory.ResetStopped))
	}
	k.flush()
	return world
}

func sentenceReachFinds(t T, harness Harness) {
	k := start(t, harness)
	w := k.findReachWorld()
	query := func(labels map[string]string, name string) graphhistory.FindQuery {
		return graphhistory.FindQuery{
			Environment: "", Type: "", Scope: "", Prefix: "", Name: name, Labels: labels, Key: noKey(), At: "", Limit: 0, Cursor: "", Allow: w.allow, IncludeRemoved: false,
		}
	}
	web := []graphhistory.Ref{ref(w.inside, nameW0), ref(w.abroad, nameW0)}
	slices.SortFunc(web, inFindOrder)

	// A find by labels or by name needs no environment and no type, and reads every population of the list: it finds the resources of those that carry the labels or have
	// the name, whatever the resources that lie outside the list carry and are called, and a name that only they have finds nothing.
	for what, read := range map[string]struct {
		query graphhistory.FindQuery
		want  []graphhistory.Ref
	}{
		"labels that resources outside the list carry too": {query(map[string]string{labelTier: tierWeb}, ""), web},
		"a name that resources outside the list have too":  {query(nil, nameW1), []graphhistory.Ref{ref(w.inside, nameW1)}},
		"a name that only resources outside the list have": {query(nil, leak+"-s0"), nil},
	} {
		found, err := k.b.Find(k.ctx, read.query)
		k.must("Find", err)
		if got := refsOf(found.Matches); !slices.Equal(got, read.want) || trace(found) {
			t.Errorf("a find by %s found %v, and not %v, or names what lies outside the list: %+v", what, got, read.want, found)
		}
	}

	// An environment or a type that the find names and the list leaves out is not found, as a root that it leaves out is.
	for what, narrow := range map[string]func(*graphhistory.FindQuery){
		"an environment": func(q *graphhistory.FindQuery) { q.Environment = w.exile.Environment },
		"a type":         func(q *graphhistory.FindQuery) { q.Type = w.vault.Type },
	} {
		named := query(map[string]string{labelTier: tierWeb}, "")
		narrow(&named)
		if _, err := k.b.Find(k.ctx, named); !notFound(err) {
			t.Errorf("a find by labels that names %s outside the list was answered with %v, and not as one that is not found", what, err)
		}
	}
}

func sentenceReachRuns(t T, harness Harness) {
	k := start(t, harness)
	allow, inside, other, _ := k.keyReachWorld()
	// A run that touched a resource that the list holds and one that it does not tells of the first only.
	touched := []graphhistory.ActionLink{targetLink(inside, nameW0, "uid"), targetLink(other, leak+"-w", "uid-hidden")}
	k.must("record", k.recordAction(k.actionRun("both", "succeeded", touched...)))
	k.pass()
	page := k.populationRuns(runsOf([]graphhistory.Population{inside}, allow))
	if ids := runIDs(page); !slices.Equal(ids, []string{"both"}) || len(page.Runs[0].Links) != 1 || trace(page) {
		t.Errorf("a read of the runs of a population returned %v with %+v, and not the run with the link to the resource the list holds", ids, page.Runs)
	}
}
