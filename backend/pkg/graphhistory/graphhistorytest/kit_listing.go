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
	k.must("SnapshotPart", k.b.SnapshotPart(a, []graphhistory.Upsert{upsert("", nameW0, "1")}))
	k.must("Reset", k.b.Reset(a, graphhistory.ResetStopped))
	k.ignored("the end of a listing that a reset ended", k.b.EndSnapshot(a, true))
	k.settle()
	wantList(t, "the widgets after the end of a listing that a reset ended", k.widgetsNow(allow), both)
	if observed := k.coverageOf(allow, unit(typeWidgets)).Populations; len(observed) != 1 || observed[0].ObservedSince != "" {
		t.Errorf("the end of a listing that a reset ended began the observation of the population again: %+v", observed)
	}
}
