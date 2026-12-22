package graphhistorytest

import (
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

// The sentence of the object that a match names ([graphhistory.Match.Incarnation]).
const sentenceFindIncarnation = "find: a match names the object of the state it returns, the last of a removed one, none when none was given, and nothing of a match it refuses"

// The objects that a name of the sentence holds, one after the other.
const (
	objectOne = "object-1"
	objectTwo = "object-2"
)

// objectOf is a resource of a revision that is the object of an incarnation.
func objectOf(name, revision, incarnation string) graphhistory.Upsert {
	resource := upsert("", name, revision)
	resource.Incarnation = incarnation
	return resource
}

// wantObjects runs a find and says which object each of its matches names, by name.
func (k *kit) wantObjects(what string, query graphhistory.FindQuery, want map[string]string) {
	k.t.Helper()
	got, err := k.b.Find(k.ctx, query)
	k.must(what, err)
	if len(got.Matches) != len(want) {
		k.t.Errorf("%s: expected %d matches, got %+v", what, len(want), got.Matches)
		return
	}
	for _, match := range got.Matches {
		incarnation, expected := want[match.Ref.Name]
		if !expected || match.Incarnation != incarnation {
			k.t.Errorf("%s: %s names the object %q, and not %q", what, match.Ref.Name, match.Incarnation, incarnation)
		}
	}
}

func sentenceFindNamesTheObject(t T, harness Harness) {
	k := start(t, harness)
	widgets, hidden := k.pop(typeWidgets), k.pop(leak)
	k.list(widgets, objectOf(nameW0, "1", objectOne), objectOf(nameW1, "1", ""))
	k.list(hidden, objectOf(nameW0, "1", "unseen"))
	first := k.mark()
	query := graphhistory.FindQuery{
		Environment: k.env, Type: typeWidgets, Scope: "", Prefix: "", Name: "", Labels: nil, Key: graphhistory.Key{Kind: "", Value: "", Relationship: ""},
		At: "", Attributes: nil, IncludeRemoved: false, Limit: 0, Cursor: "", Allow: []graphhistory.Population{widgets},
	}
	k.wantObjects("the objects that are live", query, map[string]string{nameW0: objectOne, nameW1: ""})

	k.list(widgets, objectOf(nameW0, "2", objectTwo), objectOf(nameW1, "1", ""))
	k.settle()
	k.wantObjects("the object that took the name", query, map[string]string{nameW0: objectTwo, nameW1: ""})
	then := query
	then.At = first
	k.wantObjects("the object that the name held at the instant", then, map[string]string{nameW0: objectOne, nameW1: ""})

	k.give(widgets, nil, remove("", nameW0))
	k.settle()
	k.wantObjects("a removed resource that was not asked for", query, map[string]string{nameW1: ""})
	removed := query
	removed.IncludeRemoved = true
	k.wantObjects("the last object of a removed resource", removed, map[string]string{nameW0: objectTwo, nameW1: ""})

	// A find that names no type reads by name across the history, and names the objects of the list alone.
	named := query
	named.Environment, named.Type, named.Name, named.IncludeRemoved = "", "", nameW0, true
	k.wantObjects("a find by a name", named, map[string]string{nameW0: objectTwo})
}
