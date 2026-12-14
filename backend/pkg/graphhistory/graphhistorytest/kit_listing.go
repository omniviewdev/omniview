package graphhistorytest

import (
	"errors"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

// ignored says that a frame call that takes nothing was answered as the seam answers one: nil, or ErrRelist when the sink says that the
// population is to be listed again. Either way the frame is not recorded, which the sentence reads from the history.
func (k *kit) ignored(what string, err error) {
	k.t.Helper()
	if err != nil && !errors.Is(err, graphhistory.ErrRelist) {
		k.t.Errorf("%s was answered with %v, and not with nil or ErrRelist", what, err)
	}
}

// widgetsNow lists the widgets of a population that exist now, as the matches of a find name them.
func (k *kit) widgetsNow(allow []graphhistory.Population) []string {
	k.t.Helper()
	return matchNames(k.find(allow, findOf(typeWidgets, "")).Matches)
}

func sentenceListingParts(t T, harness Harness) {
	k := start(t, harness)
	a := k.pop(typeWidgets)
	allow := []graphhistory.Population{a}
	k.snapshot(a, nameW0, nameW1, nameW2)
	k.settle()

	// A listing of two parts, and two changes that arrive while it is open. The first part gives w-0 a revision that the first change replaces,
	// and the listing must not give it back: a part is recorded where it came, and not when the listing ends.
	k.must("BeginSnapshot", k.b.BeginSnapshot(a))
	k.must("SnapshotPart", k.b.SnapshotPart(a, []graphhistory.Upsert{upsert("", nameW0, "2")}))
	k.pass()
	k.change(a, nameW0, "3")
	k.pass()
	k.change(a, nameW1, "2")
	k.pass()
	k.must("SnapshotPart", k.b.SnapshotPart(a, []graphhistory.Upsert{upsert("", nameW3, "1")}))
	k.must("EndSnapshot", k.b.EndSnapshot(a, true))
	k.settle()

	wantList(t, "the revisions of a resource that a part and then a change gave", revisions(k.history(allow, a, nameW0).Versions), []string{"3", "2", "1"})
	wantList(t, "the revisions of a resource that only a change named", revisions(k.history(allow, a, nameW1).Versions), []string{"2", "1"})

	// The listing names what its parts name and what the changes that arrived meanwhile name, and the exhaustive end closes the rest.
	wantList(t, "the widgets that a listing and its changes name", k.widgetsNow(allow), []string{matchW0, matchW1, matchW3})
	if gone := k.history(allow, a, nameW2).Versions; len(gone) != 1 || gone[0].EndReason != graphhistory.EndAbsent {
		t.Errorf("a resource that no part and no change of an exhaustive listing named did not end as absent: %v", gone)
	}
}

func sentenceFrameScope(t T, harness Harness) {
	k := start(t, harness)
	a := graphhistory.Population{Environment: k.env, Type: typeWidgets, Scope: scopeOf("a")}
	b := graphhistory.Population{Environment: k.env, Type: typeWidgets, Scope: scopeOf("b")}
	wide := k.pop("gadgets")
	allow := []graphhistory.Population{a, b, wide}
	k.list(a, upsert(a.Scope, nameW0, "1"))
	k.list(b, upsert(b.Scope, nameW1, "1"))
	k.settle()

	// A resource is of the scope of the population that holds it when the population has one: a change, a removal and a part of a listing that name another
	// scope are refused as invalid, and record nothing.
	invalid := func(what string, err error) {
		t.Helper()
		if !errorIs(err, graphhistory.ErrInvalid) {
			t.Errorf("%s was answered with %v, and not refused as invalid", what, err)
		}
	}
	invalid("a change that holds a resource of another scope", k.b.Update(a, []graphhistory.Upsert{upsert(b.Scope, "w-9", "1")}, nil))
	invalid("a change that removes a resource of another scope", k.b.Update(a, nil, []graphhistory.Remove{remove(b.Scope, nameW1)}))
	k.must("BeginSnapshot", k.b.BeginSnapshot(a))
	invalid("a part of a listing that holds a resource of another scope", k.b.SnapshotPart(a, []graphhistory.Upsert{upsert(b.Scope, "w-9", "1")}))
	k.must("SnapshotPart", k.b.SnapshotPart(a, []graphhistory.Upsert{upsert(a.Scope, nameW0, "1")}))
	k.must("EndSnapshot", k.b.EndSnapshot(a, true))
	k.settle()
	wantList(t, "the widgets after frames that held resources of another scope", k.widgetsNow(allow), []string{"namespace=a|w-0", "namespace=b|w-1"})

	// A population that has no scope holds every scope of its type.
	k.give(wide, []graphhistory.Upsert{upsert(a.Scope, nameG0, "1"), upsert(b.Scope, nameG1, "1")})
	k.settle()
	wantList(t, "the gadgets of a population that holds every scope", matchNames(k.find(allow, findOf("gadgets", "")).Matches), []string{"namespace=a|g-0", "namespace=b|g-1"})
}

func sentenceListingNotOpen(t T, harness Harness) {
	k := start(t, harness)
	a := k.pop(typeWidgets)
	allow := []graphhistory.Population{a}
	k.snapshot(a, nameW0, nameW1)
	k.settle()
	both := []string{matchW0, matchW1}

	// An end that no begin opened names nothing, and an exhaustive one would close everything the population holds: it is not an end. A part of
	// no listing is not recorded either.
	k.ignored("the end of a listing that was not begun", k.b.EndSnapshot(a, true))
	k.ignored("a part of a listing that was not begun", k.b.SnapshotPart(a, []graphhistory.Upsert{upsert("", nameW2, "1")}))
	k.settle()
	wantList(t, "the widgets after an end and a part of no listing", k.widgetsNow(allow), both)

	// A reset ends the listing that is open: what its parts gave is recorded, and the end that follows is the end of no listing, which does not
	// close what the listing did not name and does not begin the observation of the population again.
	k.must("BeginSnapshot", k.b.BeginSnapshot(a))
	k.must("SnapshotPart", k.b.SnapshotPart(a, []graphhistory.Upsert{upsert("", nameW0, "2")}))
	k.must("Reset", k.b.Reset(a, graphhistory.ResetStopped))
	k.ignored("the end of a listing that a reset ended", k.b.EndSnapshot(a, true))
	k.settle()
	wantList(t, "the widgets after the end of a listing that a reset ended", k.widgetsNow(allow), both)
	wantList(t, "the revisions of a resource that a part of a listing gave before a reset ended the listing", revisions(k.history(allow, a, nameW0).Versions), []string{"2", "1"})
	if observed := k.coverageOf(allow, unit(typeWidgets)).Populations; len(observed) != 1 || observed[0].ObservedSince != "" {
		t.Errorf("the end of a listing that a reset ended began the observation of the population again: %+v", observed)
	}
}
