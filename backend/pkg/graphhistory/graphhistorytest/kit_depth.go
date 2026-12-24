package graphhistorytest

import (
	"slices"
	"strconv"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

// depthEntries lists the changes of resources, relationships and keys with how far each is from the root of the read, as "<entry> @<depth>", in order.
func depthEntries(nodes []graphhistory.NodeChange, links []graphhistory.LinkChange, keys []graphhistory.KeyChange) []string {
	entries := make([]string, 0, len(nodes)+len(links)+len(keys))
	for _, change := range nodes {
		entries = append(entries, string(change.Kind)+" "+change.Ref.Name+" @"+strconv.Itoa(change.Depth))
	}
	for _, change := range links {
		entries = append(entries, linkEntries([]graphhistory.LinkChange{change})[0]+" @"+strconv.Itoa(change.Depth))
	}
	for _, change := range keys {
		entries = append(entries, keyEntries([]graphhistory.KeyChange{change})[0]+" @"+strconv.Itoa(change.Depth))
	}
	slices.Sort(entries)
	return entries
}

// depthWorld is a root, w-0, that owns w-1, which owns w-2, and is owned by w-3. The window after its first mark changes w-2; makes the root own w-2 as well,
// so that w-2 is two relationships away at the start of the window and one away at its end; gives w-1 a key; and changes w-3 and then the root.
func (k *kit) depthWorld() ([]graphhistory.Population, graphhistory.Ref, graphhistory.Instant) {
	widgets := k.pop(typeWidgets)
	w0, w1, w2 := ref(widgets, nameW0), ref(widgets, nameW1), ref(widgets, nameW2)
	owner := func(name, revision string, owned ...graphhistory.Ref) graphhistory.Upsert {
		edges := make([]graphhistory.Edge, len(owned))
		for i, target := range owned {
			edges[i] = edgeTo(target, relOwns, graphhistory.SenseForward)
		}
		return linked("", name, revision, edges...)
	}
	k.list(widgets, owner(nameW0, "1", w1), owner(nameW1, "1", w2), upsert("", nameW2, "1"), owner(nameW3, "1", w0))
	from := k.mark()
	keyHolder := owner(nameW1, "1", w2)
	keyHolder.Keys = []graphhistory.Key{held(kindID, valueV1)}
	for _, step := range []graphhistory.Upsert{
		upsert("", nameW2, "2"), owner(nameW0, "1", w1, w2), keyHolder, owner(nameW3, "2", w0), owner(nameW0, "2", w1, w2),
	} {
		k.give(widgets, []graphhistory.Upsert{step})
		k.settle()
	}
	return []graphhistory.Population{widgets}, w0, from
}

func sentenceChangesTellTheirDistance(t T, harness Harness) {
	k := start(t, harness)
	allow, root, from := k.depthWorld()
	// Each change is as far from the root as its resource is, down for a resource that the root owns and up for one that owns it. A resource that is two
	// relationships away at the start of the window and one away at its end is at one, the nearer of the two, and a relationship is as far as its nearer end.
	want := []string{
		"added w-0 -owns-> w-2 @0", "added w-1 holds kit.id=v1 @1", "modified w-0 @0", "modified w-2 @1", "modified w-3 @-1",
	}
	changes, err := k.b.Changes(k.ctx, graphhistory.ChangesQuery{
		Root: root, Up: twoLevels, Down: twoLevels, Relationships: nil, Links: false, From: from, To: "", Limit: graphhistory.MaxChangeEntries, Cursor: "", Allow: allow,
	})
	k.must("Changes", err)
	wantList(t, "the distances that the changes of a window tell", depthEntries(changes.Nodes, changes.Links, changes.Keys), want)
	diff := k.diff(allow, root, from, "", false)
	wantList(t, "the distances that the entries of a diff tell", depthEntries(diff.Nodes, diff.Links, diff.Keys), want)

	// The changes of a feed have no root, and tell none.
	feed := k.feed(allow, allow, from, "")
	for _, entry := range depthEntries(feed.Nodes, feed.Links, feed.Keys) {
		if entry[len(entry)-len("@0"):] != "@0" {
			t.Errorf("a change of a feed, which has no root, tells a distance: %s", entry)
		}
	}
}
