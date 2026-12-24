package graphhistorytest

import (
	"errors"
	"slices"
	"strconv"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

// edgeSenses is two widgets and a relationship from one to the other that is declared in each of the three senses in turn, each given and settled before
// the next: marks[i] is an instant after the i-th declaration and before the next.
type edgeSenses struct {
	k      *kit
	allow  []graphhistory.Population
	w0, w1 graphhistory.Ref
	marks  []graphhistory.Instant
}

func (k *kit) edgeSenses() *edgeSenses {
	widgets := k.pop(typeWidgets)
	world := &edgeSenses{k: k, allow: []graphhistory.Population{widgets}, w0: ref(widgets, nameW0), w1: ref(widgets, nameW1), marks: nil}
	k.list(widgets, linked("", nameW0, "1", edgeTo(world.w1, relOwns, graphhistory.SenseForward)), upsert("", nameW1, "1"))
	world.marks = append(world.marks, k.mark())
	// The same relationship to the same resource, read the other way, is another relationship: the first ends and the second begins.
	for _, sense := range []graphhistory.Sense{graphhistory.SenseInverse, graphhistory.SenseSymmetric} {
		k.give(widgets, []graphhistory.Upsert{linked("", nameW0, "1", edgeTo(world.w1, relOwns, sense))})
		world.marks = append(world.marks, k.mark())
	}
	return world
}

// senses lists the senses of the relationships that a neighbourhood of w-0 holds as of an instant.
func (w *edgeSenses) senses(at graphhistory.Instant) []graphhistory.Sense {
	w.k.t.Helper()
	var senses []graphhistory.Sense
	for _, link := range w.k.neighbourhoodOf(w.allow, w.w0, at, 1, 1, false).Links {
		senses = append(senses, link.Sense)
	}
	return senses
}

// reaches says whether a walk of one level from a root, up or down, holds the other resource as of an instant.
func (w *edgeSenses) reaches(root, other graphhistory.Ref, at graphhistory.Instant, up, down int) bool {
	w.k.t.Helper()
	return slices.ContainsFunc(w.k.neighbourhoodOf(w.allow, root, at, up, down, false).Nodes, func(node graphhistory.Node) bool { return node.Ref == other })
}

func sentenceEdgeSense(t T, harness Harness) {
	w := start(t, harness).edgeSenses()
	forward, inverse, symmetric := w.marks[step0], w.marks[step1], w.marks[step2]
	for at, want := range map[graphhistory.Instant]graphhistory.Sense{
		forward: graphhistory.SenseForward, inverse: graphhistory.SenseInverse, symmetric: graphhistory.SenseSymmetric,
	} {
		if got := w.senses(at); !slices.Equal(got, []graphhistory.Sense{want}) {
			t.Errorf("the relationship that was declared %s is returned with the senses %v, and not as the one that reads that way", want, got)
		}
	}

	w.wantWalks(t, forward, inverse, symmetric)
	w.wantChanges(t, forward, symmetric)
	w.wantPaths(t, inverse, symmetric)
	w.wantNoEdgeOfAnotherSense(t)
}

// wantWalks says that the sense decides which end a walk crosses a relationship from.
func (w *edgeSenses) wantWalks(t T, forward, inverse, symmetric graphhistory.Instant) {
	t.Helper()
	// The sense decides which end a walk crosses it from: down from the end it reads from, up from the other, and from either end both ways when it reads both.
	if !w.reaches(w.w0, w.w1, forward, 0, 1) || w.reaches(w.w0, w.w1, forward, 1, 0) || w.reaches(w.w1, w.w0, forward, 0, 1) || !w.reaches(w.w1, w.w0, forward, 1, 0) {
		t.Errorf("a relationship that reads from the resource that holds it is not crossed down from it and up from its target")
	}
	if w.reaches(w.w0, w.w1, inverse, 0, 1) || !w.reaches(w.w0, w.w1, inverse, 1, 0) || !w.reaches(w.w1, w.w0, inverse, 0, 1) || w.reaches(w.w1, w.w0, inverse, 1, 0) {
		t.Errorf("a relationship that reads from its target is not crossed down from the target and up from the resource that holds it")
	}
	for _, root := range [...][2]graphhistory.Ref{{w.w0, w.w1}, {w.w1, w.w0}} {
		if !w.reaches(root[0], root[1], symmetric, 0, 1) || !w.reaches(root[0], root[1], symmetric, 1, 0) {
			t.Errorf("a relationship that reads both ways is not crossed down and up from %s", root[0].Name)
		}
	}
	// A resource that is reached down and up by one relationship is at the distance down.
	for _, node := range w.k.neighbourhoodOf(w.allow, w.w0, symmetric, 1, 1, false).Nodes {
		if node.Ref == w.w1 && node.Depth != 1 {
			t.Errorf("a resource that a symmetric relationship reaches down and up is at the distance %d, and not down", node.Depth)
		}
	}
}

// wantChanges says that a change of sense is a change of the relationship, in the changes around a resource and in a diff.
func (w *edgeSenses) wantChanges(t T, forward, symmetric graphhistory.Instant) {
	t.Helper()
	// A change of sense is a change of the relationship: one that ended, and one that began.
	wantList(t, "the links that two changes of sense told", linkEntries(w.k.changesAround(w.allow, w.w0, forward, "", false).Links), []string{
		"added w-0 -owns-> w-1 (inverse)", "added w-0 -owns-> w-1 (symmetric)", entryOwnsRemoved, "removed w-0 -owns-> w-1 (inverse)",
	})
	// A diff of the first instant and the last tells the sense that came, and not the one that went.
	wantList(t, "the links that a diff of the senses told", linkEntries(w.k.diff(w.allow, w.w0, forward, symmetric, false).Links), []string{
		"added w-0 -owns-> w-1 (symmetric)", entryOwnsRemoved,
	})
}

// wantPaths says that a path tells the sense of each relationship it crosses, and crosses one that reads both ways in either direction.
func (w *edgeSenses) wantPaths(t T, inverse, symmetric graphhistory.Instant) {
	t.Helper()
	// A path says how each relationship it crosses was stored, and crosses one that reads both ways in either direction.
	route := w.k.path(graphhistory.PathQuery{
		From: w.w0, To: w.w1, Direction: graphhistory.PathAny, At: inverse, MaxHops: 0, Relationships: nil, Links: false, Allow: w.allow,
	})
	if len(route.Links) != 1 || route.Links[0].Sense != graphhistory.SenseInverse || route.Links[0].Label != "" {
		t.Errorf("a path across a relationship that reads the other way says %+v, and not that it does, with no label", route.Links)
	}
	for _, ends := range [...][2]graphhistory.Ref{{w.w0, w.w1}, {w.w1, w.w0}} {
		down := w.k.path(graphhistory.PathQuery{
			From: ends[0], To: ends[1], Direction: graphhistory.PathDown, At: symmetric, MaxHops: 0, Relationships: nil, Links: false, Allow: w.allow,
		})
		if !down.Found || len(down.Links) != 1 || down.Links[0].Sense != graphhistory.SenseSymmetric {
			t.Errorf("a path down from %s across a relationship that reads both ways says %+v", ends[0].Name, down)
		}
	}
}

// wantNoEdgeOfAnotherSense says that an edge whose sense is none of the three is refused, and records nothing.
func (w *edgeSenses) wantNoEdgeOfAnotherSense(t T) {
	t.Helper()
	// A sense that is none of the three is no edge: the frame is not valid, and records nothing.
	widgets := w.k.pop(typeWidgets)
	for _, sense := range []graphhistory.Sense{"", "sideways"} {
		err := w.k.b.Update(widgets, []graphhistory.Upsert{linked("", nameW0, "1", edgeTo(w.w1, relOwns, sense))}, nil)
		if !errors.Is(err, graphhistory.ErrInvalid) {
			t.Errorf("an edge of the sense %q was answered with %v, and not as one that is not valid", sense, err)
		}
	}
	w.k.flush()
	if got := w.senses(""); !slices.Equal(got, []graphhistory.Sense{graphhistory.SenseSymmetric}) {
		t.Errorf("a frame that was not valid changed the relationships that were held: %v", got)
	}
}

func sentenceHistoryHoldsAThousand(t T, harness Harness) {
	k := start(t, harness)
	widgets := k.pop(typeWidgets)
	allow := []graphhistory.Population{widgets}
	const recorded = graphhistory.MaxHistoryVersions + 1
	for i := range recorded {
		k.change(widgets, nameW0, strconv.Itoa(i))
		k.pass()
	}
	k.flush()
	query := graphhistory.HistoryQuery{Node: ref(widgets, nameW0), From: "", To: "", Limit: graphhistory.MaxHistoryVersions, Cursor: "", Allow: allow}
	page, err := k.b.History(k.ctx, query)
	k.must("History", err)
	if len(page.Versions) != graphhistory.MaxHistoryVersions || page.Next == "" {
		t.Fatalf("a page of the most versions that the seam allows holds %d, and says it goes on: %q", len(page.Versions), page.Next)
	}
	if newest, oldest := page.Versions[0].Labels[labelRev], page.Versions[len(page.Versions)-1].Labels[labelRev]; newest != strconv.Itoa(recorded-1) || oldest != "1" {
		t.Errorf("a page of a thousand versions runs from the revision %s to the revision %s, and not from the newest to the one before the oldest", newest, oldest)
	}
	query.Cursor = page.Next
	last, err := k.b.History(k.ctx, query)
	k.must("History", err)
	if len(last.Versions) != 1 || last.Next != "" || last.Versions[0].Labels[labelRev] != "0" {
		t.Errorf("the page after it holds %d versions, and says it goes on: %q", len(last.Versions), last.Next)
	}
	query.Cursor, query.Limit = "", graphhistory.MaxHistoryVersions+1
	if _, err = k.b.History(k.ctx, query); !errors.Is(err, graphhistory.ErrInvalid) {
		t.Errorf("a page of more versions than the seam allows was answered with %v, and not as one that is not valid", err)
	}
}
