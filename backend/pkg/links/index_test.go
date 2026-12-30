package links

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphextract"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

func TestAColdIndexSaysItKnowsNothingAndNeverThatThereAreNoKeys(t *testing.T) {
	x := newOpen(t)
	source := polled("east", "gadgets", 1)

	x.Follow(source, nil)

	state := stateOf(t, x, "east", "gadgets")
	assert.Equal(t, Cold, state.Phase, "a type that is followed and not listed is not known yet")
	assert.True(t, state.ListedAt.IsZero())
	assert.True(t, state.Polled)
	assert.Zero(t, state.Resources)
	assert.Equal(t, []TypeState{state}, x.States(nil), "the type is listed among the types that bear keys, which is how a cold type is told from one that is not followed")
	assert.Empty(t, x.Lookup(DigestOf(kindSerial, "sn-1"), nil))
	_, held := x.Keys(resourceOf("east", "gadgets", "g-1"), nil)
	assert.False(t, held)
	_, known := x.State("acme", "east", "widgets")
	assert.False(t, known, "a type that nothing told the index to follow is not a cold one")
	_, known = x.State("acme", "west", "gadgets")
	assert.False(t, known)
}

func TestAListIsHeldAsItArrivesAndIndexedWhenItEnds(t *testing.T) {
	x := newOpen(t)
	source := from("east", "gadgets", 1)
	x.Follow(source, nil)

	x.Begin(source, "")
	assert.Equal(t, Listing, stateOf(t, x, "east", "gadgets").Phase)
	x.Part(source, "", []graphextract.KeyMember{member("g-1", holds(kindSerial, "sn-1"))})
	assert.Equal(t, []Hit{hit("east", "gadgets", "g-1", "")}, hits(x, kindSerial, "sn-1"), "what a list names is held as it arrives")
	assert.Equal(t, Listing, stateOf(t, x, "east", "gadgets").Phase, "and the type is not indexed until the list ends")

	x.End(source, true, epoch())
	state := stateOf(t, x, "east", "gadgets")
	assert.Equal(t, Indexed, state.Phase)
	assert.Equal(t, epoch(), state.ListedAt)
	assert.True(t, state.Whole)
	assert.Equal(t, 1, state.Resources)
	assert.False(t, state.Polled)
}

func TestAKeyOfAResourceIsFoundByItsValueAndTheResourceByItsName(t *testing.T) {
	x := newOpen(t)
	list(x, from("east", "gadgets", 1), epoch(),
		member("g-1", holds(kindSerial, "sn-1"), refers(kindHost, "web.example", relUses)),
		scoped("ns=a", "g-2", holds(kindSerial, "sn-2")))

	keys, held := keysOf(x, resourceOf("east", "gadgets", "g-1"))
	require.True(t, held)
	assert.Equal(t, sortedKeys(key(kindSerial, "sn-1", ""), key(kindHost, "web.example", relUses)), keys, "the keys of a node it holds, with the relationship of a reference")
	_, held = keysOf(x, resourceOf("east", "gadgets", "g-2"))
	assert.False(t, held, "a resource is named by its scope as well: this one is in another")
	_, held = keysOf(x, Resource{Plugin: "acme", Connection: "east", Type: "gadgets", Scope: "ns=a", Name: "g-2"})
	assert.True(t, held)
	assert.Equal(t, []Hit{hit("east", "gadgets", "g-1", relUses)}, hits(x, kindHost, "web.example"), "a reference is found with its relationship, a hold without one")
	assert.Equal(t, []Hit{hit("east", "gadgets", "g-1", "")}, hits(x, kindSerial, "sn-1"))
	assert.Empty(t, hits(x, kindHost, "sn-1"), "the kind is part of the key: the same value of another kind is another key")
}

func TestAKeyThatOneResourceHoldsAndReferstoIsTwoEntriesOfOneValue(t *testing.T) {
	x := newOpen(t)
	list(x, from("east", "gadgets", 1), epoch(), member("g-1", holds(kindSerial, "sn-1"), refers(kindSerial, "sn-1", relUses), refers(kindSerial, "sn-1", "mounts")))

	assert.Equal(t, []Hit{hit("east", "gadgets", "g-1", ""), hit("east", "gadgets", "g-1", "mounts"), hit("east", "gadgets", "g-1", relUses)}, hits(x, kindSerial, "sn-1"))
	keys, _ := keysOf(x, resourceOf("east", "gadgets", "g-1"))
	assert.Len(t, keys, 3)
}

func TestAKeyThatAMemberNamesTwiceIsOne(t *testing.T) {
	x := newOpen(t)
	list(x, from("east", "gadgets", 1), epoch(), member("g-1", holds(kindSerial, "sn-1"), holds(kindSerial, "sn-1")))

	assert.Equal(t, []Hit{hit("east", "gadgets", "g-1", "")}, hits(x, kindSerial, "sn-1"))
}

func TestTwoConnectionsThatHoldOneValueAreBothFoundAndTheirSourcesAreIndependent(t *testing.T) {
	x := newOpen(t)
	list(x, from("east", "gadgets", 1), epoch(), member("g-1", holds(kindSerial, "sn-1")))
	list(x, from("west", "gadgets", 2), epoch(), member("g-9", refers(kindSerial, "sn-1", relUses)))

	assert.Equal(t, []Hit{hit("east", "gadgets", "g-1", ""), hit("west", "gadgets", "g-9", relUses)}, hits(x, kindSerial, "sn-1"), "the index spans every connection that is open")

	x.Forget(from("east", "gadgets", 1))
	assert.Equal(t, []Hit{hit("west", "gadgets", "g-9", relUses)}, hits(x, kindSerial, "sn-1"), "a connection's keys leave the index when its source ends, and no other connection's do")
	assert.Equal(t, []TypeState{stateOf(t, x, "west", "gadgets")}, x.States(nil))
}

func TestACompleteListLetsGoOfWhatItDidNotNameAndAListThatIsCutDoesNot(t *testing.T) {
	x := newOpen(t)
	source := from("east", "gadgets", 1)
	list(x, source, epoch(), member("g-1", holds(kindSerial, "sn-1")), member("g-2", holds(kindSerial, "sn-2")), member("g-3", holds(kindSerial, "sn-3")))

	// A list that the plugin cut names what it saw, and a member it did not name is not gone: the history closes nothing for it, and neither does the index.
	x.Begin(source, "")
	x.Part(source, "", []graphextract.KeyMember{member("g-1", holds(kindSerial, "sn-1"))})
	x.End(source, false, epoch().Add(time.Minute))
	assert.Len(t, hits(x, kindSerial, "sn-2"), 1)
	state := stateOf(t, x, "east", "gadgets")
	assert.False(t, state.Whole, "the state says the list was not exhaustive")
	assert.Equal(t, epoch().Add(time.Minute), state.ListedAt)

	// A list that was exhaustive closes what it did not name.
	x.Begin(source, "")
	x.Part(source, "", []graphextract.KeyMember{member("g-1", holds(kindSerial, "sn-1")), member("g-3", holds(kindSerial, "sn-3"))})
	x.End(source, true, epoch().Add(2*time.Minute))
	assert.Empty(t, hits(x, kindSerial, "sn-2"), "the resource that no part named is gone")
	assert.Len(t, hits(x, kindSerial, "sn-1"), 1)
	assert.Len(t, hits(x, kindSerial, "sn-3"), 1)
	assert.Equal(t, 2, stateOf(t, x, "east", "gadgets").Resources)
	assert.True(t, stateOf(t, x, "east", "gadgets").Whole)
}

func TestAListerThatChangedTheKeysOfAMemberReplacesThem(t *testing.T) {
	x := newOpen(t)
	source := from("east", "gadgets", 1)
	list(x, source, epoch(), member("g-1", holds(kindSerial, "sn-1"), refers(kindHost, "a.example", relUses)))

	x.Begin(source, "")
	x.Part(source, "", []graphextract.KeyMember{member("g-1", holds(kindSerial, "sn-1"), refers(kindHost, "b.example", relUses))})
	x.End(source, true, epoch().Add(time.Minute))

	assert.Empty(t, hits(x, kindHost, "a.example"), "the key that the member no longer carries ended")
	assert.Len(t, hits(x, kindHost, "b.example"), 1)
	assert.Len(t, hits(x, kindSerial, "sn-1"), 1, "the key it still carries is held once")
}

func TestUpdatesKeepAnIndexedTypeCurrent(t *testing.T) {
	x := newOpen(t)
	source := from("east", "gadgets", 1)
	list(x, source, epoch(), member("g-1", holds(kindSerial, "sn-1")), member("g-2", holds(kindSerial, "sn-2")))

	x.Update(source, "", []graphextract.KeyMember{member("g-3", holds(kindSerial, "sn-3")), member("g-1", holds(kindSerial, "sn-1b"))}, []graphextract.KeyGone{{Scope: "", Name: "g-2"}})

	assert.Empty(t, hits(x, kindSerial, "sn-1"), "a member that changed carries its new keys and none of the old")
	assert.Len(t, hits(x, kindSerial, "sn-1b"), 1)
	assert.Empty(t, hits(x, kindSerial, "sn-2"), "a member that went carries none")
	assert.Len(t, hits(x, kindSerial, "sn-3"), 1)
	state := stateOf(t, x, "east", "gadgets")
	assert.Equal(t, Indexed, state.Phase, "an update source is current as it updates")
	assert.Equal(t, epoch(), state.ListedAt)
	assert.Equal(t, 2, state.Resources)

	// A member that goes that the index never held, and an update of a type that nothing followed, do nothing.
	x.Update(source, "", nil, []graphextract.KeyGone{{Scope: "", Name: "never"}})
	x.Update(from("east", "widgets", 9), "", []graphextract.KeyMember{member("w-1", holds(kindSerial, "sn-9"))}, nil)
	assert.Empty(t, hits(x, kindSerial, "sn-9"))
}

func TestAMemberThatBearsNoKeyIsNoResourceAndEndsTheKeysItHad(t *testing.T) {
	x := newOpen(t)
	source := from("east", "gadgets", 1)
	list(x, source, epoch(), member("g-1", holds(kindSerial, "sn-1")), member("g-2"))

	assert.Equal(t, 1, stateOf(t, x, "east", "gadgets").Resources, "a member that carries no key costs nothing")
	_, held := keysOf(x, resourceOf("east", "gadgets", "g-2"))
	assert.False(t, held)

	x.Update(source, "", []graphextract.KeyMember{member("g-1")}, nil)
	assert.Empty(t, hits(x, kindSerial, "sn-1"), "an update that names no key ends the keys the member had")
	assert.Zero(t, stateOf(t, x, "east", "gadgets").Resources)
}

func TestAListThatFailsKeepsWhatItHadAndSaysFailedUntilAListEnds(t *testing.T) {
	x := newOpen(t)
	source := polled("east", "gadgets", 1)
	list(x, source, epoch(), member("g-1", holds(kindSerial, "sn-1")), member("g-2", holds(kindSerial, "sn-2")))

	x.Begin(source, "")
	x.Part(source, "", []graphextract.KeyMember{member("g-1", holds(kindSerial, "sn-1")), member("g-3", holds(kindSerial, "sn-3"))})
	x.Suspend(source)

	state := stateOf(t, x, "east", "gadgets")
	assert.Equal(t, Failed, state.Phase)
	assert.Equal(t, epoch(), state.ListedAt, "the list that failed did not make the type any newer")
	assert.Len(t, hits(x, kindSerial, "sn-2"), 1, "a resource that is absent from a list that failed is never taken for gone")
	assert.Len(t, hits(x, kindSerial, "sn-3"), 1, "and what the list did name is held")

	list(x, source, epoch().Add(time.Hour), member("g-1", holds(kindSerial, "sn-1")))
	state = stateOf(t, x, "east", "gadgets")
	assert.Equal(t, Indexed, state.Phase, "a list that ends makes the type indexed again")
	assert.Equal(t, epoch().Add(time.Hour), state.ListedAt)
	assert.Empty(t, hits(x, kindSerial, "sn-2"))
}

func TestASourceThatLostItsPlaceHoldsTheLastItSawAndDoesNotVouchForIt(t *testing.T) {
	x := newOpen(t)
	source := from("east", "gadgets", 1)
	x.Follow(source, nil)
	x.Suspend(source)
	assert.Equal(t, Cold, stateOf(t, x, "east", "gadgets").Phase, "a type of updates that nothing was listed of is not known yet, and no list of it failed")
	list(x, source, epoch(), member("g-1", holds(kindSerial, "sn-1")))
	state := stateOf(t, x, "east", "gadgets")
	assert.True(t, state.Shown())
	assert.True(t, state.Complete())

	x.Suspend(source)
	state = stateOf(t, x, "east", "gadgets")
	assert.Equal(t, Failed, state.Phase)
	assert.True(t, state.Shown(), "what was seen may be read")
	assert.False(t, state.Complete(), "and is not said to be all")
	assert.Len(t, hits(x, kindSerial, "sn-1"), 1)

	x.Begin(source, "")
	state = stateOf(t, x, "east", "gadgets")
	assert.Equal(t, Listing, state.Phase)
	assert.True(t, state.Shown(), "also while it is listed again")
}

func complete(t *testing.T, x *Index) bool {
	t.Helper()
	state := stateOf(t, x, "east", "gadgets")
	return state.Complete()
}

func TestAFirstListingShowsNothing(t *testing.T) {
	x := newOpen(t)
	source := from("east", "gadgets", 1)
	x.Follow(source, nil)
	x.Begin(source, "")
	x.Part(source, "", []graphextract.KeyMember{member("g-1", holds(kindSerial, "sn-1"))})

	state := stateOf(t, x, "east", "gadgets")
	assert.Equal(t, Listing, state.Phase)
	assert.False(t, state.Shown())
}

func TestTheUnitsOfAListEndTogether(t *testing.T) {
	x := newOpen(t)
	source := from("east", "gadgets", 1)
	both := func() {
		for _, scope := range []string{"ns=a", "ns=b"} {
			x.Begin(source, scope)
			x.Part(source, scope, []graphextract.KeyMember{scoped(scope, "g-1", holds(kindSerial, "sn-"+scope))})
		}
	}
	x.Follow(source, nil)
	both()
	assert.Equal(t, Listing, stateOf(t, x, "east", "gadgets").Phase)
	x.End(source, true, epoch())
	assert.True(t, complete(t, x))

	x.Begin(source, "ns=a")
	x.End(source, false, epoch().Add(time.Minute))
	assert.Len(t, hits(x, kindSerial, "sn-ns=a"), 1, "a list that was not whole lets go of nothing: not in a unit that it began")
	assert.Len(t, hits(x, kindSerial, "sn-ns=b"), 1, "and not in one that it did not")

	x.Begin(source, "ns=a")
	x.End(source, true, epoch().Add(2*time.Minute))
	assert.Empty(t, hits(x, kindSerial, "sn-ns=a"), "a whole one speaks for the unit that it began and named nothing of")
	assert.Empty(t, hits(x, kindSerial, "sn-ns=b"), "and for the one that it did not begin: it is not there any more")
	assert.Empty(t, x.find("acme", "east").cells["gadgets"].units)
}

func TestSettlingLetsGoOfWhatWasNotSeenAgain(t *testing.T) {
	seen := func(x *Index) []string {
		var held []string
		for _, value := range []string{"sn-1", "sn-2", "sn-3"} {
			if len(hits(x, kindSerial, value)) > 0 {
				held = append(held, value)
			}
		}
		return held
	}
	source := from("east", "gadgets", 1)
	one, two := member("g-1", holds(kindSerial, "sn-1")), member("g-2", holds(kindSerial, "sn-2"))
	for name, tc := range map[string]struct {
		run  func(x *Index)
		want []string
	}{
		"after the source lost its place, all of it": {func(x *Index) { x.Suspend(source) }, nil},
		"after a list that was not whole, what it did not name": {func(x *Index) {
			x.Begin(source, "")
			x.Part(source, "", []graphextract.KeyMember{one})
			x.End(source, false, epoch())
		}, []string{"sn-1"}},
		"an update names a member too": {func(x *Index) {
			x.Suspend(source)
			x.Update(source, "", []graphextract.KeyMember{two}, nil)
		}, []string{"sn-2"}},
		"after a whole list, nothing": {func(x *Index) { list(x, source, epoch(), one, two) }, []string{"sn-1", "sn-2"}},
	} {
		t.Run(name, func(t *testing.T) {
			x := newOpen(t)
			list(x, source, epoch(), one, two)
			tc.run(x)
			require.Equal(t, []string{"sn-1", "sn-2"}, seen(x))
			x.Settle("acme", "east", "gadgets")
			assert.Equal(t, tc.want, seen(x))
		})
	}
	for name, end := range map[string]func(x *Index){
		"ends in part": func(x *Index) { x.End(source, false, epoch()) },
		"fails":        func(x *Index) { x.Suspend(source) },
	} {
		t.Run("while a list is under way that "+name, func(t *testing.T) {
			x := newOpen(t)
			list(x, source, epoch(), one, two)
			x.Suspend(source)
			x.Begin(source, "")
			x.Settle("acme", "east", "gadgets")
			x.Part(source, "", []graphextract.KeyMember{one})
			assert.Equal(t, []string{"sn-1", "sn-2"}, seen(x), "what the list may still name stays until it ends")
			end(x)
			assert.Equal(t, []string{"sn-1"}, seen(x))
		})
	}
}

func TestAListThatFailsAfterItWasDueKeepsNothingOfAUnitThatItDidNotBegin(t *testing.T) {
	x := newOpen(t)
	source := from("east", "gadgets", 1)
	x.Follow(source, nil)
	x.Begin(source, "ns=b")
	x.Part(source, "ns=b", []graphextract.KeyMember{scoped("ns=b", "g-1", holds(kindSerial, "sn-b"))})
	x.End(source, false, epoch())

	x.Begin(source, "ns=a")
	x.Part(source, "ns=a", []graphextract.KeyMember{scoped("ns=a", "g-1", holds(kindSerial, "sn-a"))})
	x.Settle("acme", "east", "gadgets")
	x.Suspend(source)

	assert.Empty(t, hits(x, kindSerial, "sn-b"))
	assert.Len(t, hits(x, kindSerial, "sn-a"), 1, "what the list named before it failed was seen")
}

func TestASourceThatTakesATypeOverKeepsTheScopesThatItListsToo(t *testing.T) {
	x := newOpen(t)
	older, newer := from("east", "gadgets", 1), from("east", "gadgets", 2)
	x.Follow(older, nil)
	x.Begin(older, "")
	x.Part(older, "", []graphextract.KeyMember{scoped("ns=a", "g-1", holds(kindSerial, "sn-a")), scoped("ns=b", "g-1", holds(kindSerial, "sn-b"))})
	x.End(older, true, epoch())

	x.Follow(newer, func(scope string) bool { return scope == "ns=a" })
	assert.Empty(t, hits(x, kindSerial, "sn-b"), "a scope that is not asked for any more goes at once")
	assert.Len(t, hits(x, kindSerial, "sn-a"), 1)
	state := stateOf(t, x, "east", "gadgets")
	assert.Equal(t, Listing, state.Phase, "no list failed: the new source has yet to list the type")
	assert.True(t, state.Shown())
	x.Update(older, "", nil, []graphextract.KeyGone{{Scope: "ns=a", Name: "g-1"}})
	x.Forget(older)
	assert.Len(t, hits(x, kindSerial, "sn-a"), 1, "the older one says nothing of it any more")

	// The new source lists the type by its scopes, where the one before it listed it as one.
	x.Begin(newer, "ns=a")
	x.Part(newer, "ns=a", []graphextract.KeyMember{scoped("ns=a", "g-2", holds(kindSerial, "sn-2"))})
	x.End(newer, true, epoch())
	assert.Empty(t, hits(x, kindSerial, "sn-a"))
	assert.Len(t, hits(x, kindSerial, "sn-2"), 1)
	assert.True(t, complete(t, x))
}

func TestAMemberThatWentAndOneThatCameUnderItsNameInOneUpdateLeaveTheOneThatCame(t *testing.T) {
	x := newOpen(t)
	source := from("east", "gadgets", 1)
	list(x, source, epoch(), member("g-1", holds(kindSerial, "sn-1")))

	x.Update(source, "", []graphextract.KeyMember{member("g-1", holds(kindSerial, "sn-2"))}, []graphextract.KeyGone{{Scope: "", Name: "g-1"}})

	assert.Empty(t, hits(x, kindSerial, "sn-1"))
	assert.Len(t, hits(x, kindSerial, "sn-2"), 1)
}

func TestASourceThatTakesATypeOverLetsGoOfWhatTheOlderOneFedAndTheOlderOnesEndIsIgnored(t *testing.T) {
	x := newOpen(t)
	older, newer := from("east", "gadgets", 1), from("east", "gadgets", 2)
	list(x, older, epoch(), member("g-1", holds(kindSerial, "sn-1")))

	x.Follow(newer, nil)
	assert.Equal(t, Cold, stateOf(t, x, "east", "gadgets").Phase, "the source that replaced it starts again from nothing")
	assert.Empty(t, hits(x, kindSerial, "sn-1"))
	x.Begin(newer, "")
	x.Part(newer, "", []graphextract.KeyMember{member("g-2", holds(kindSerial, "sn-2"))})
	x.End(newer, true, epoch().Add(time.Minute))

	// The end of the older source comes late: it forgets nothing of the newer one, and what it says is ignored.
	x.Forget(older)
	x.Part(older, "", []graphextract.KeyMember{member("g-3", holds(kindSerial, "sn-3"))})
	x.Update(older, "", []graphextract.KeyMember{member("g-4", holds(kindSerial, "sn-4"))}, []graphextract.KeyGone{{Scope: "", Name: "g-2"}})
	x.Suspend(older)
	x.End(older, true, epoch().Add(time.Hour))
	x.Begin(older, "")

	assert.Len(t, hits(x, kindSerial, "sn-2"), 1)
	assert.Empty(t, hits(x, kindSerial, "sn-3"))
	assert.Empty(t, hits(x, kindSerial, "sn-4"))
	state := stateOf(t, x, "east", "gadgets")
	assert.Equal(t, Indexed, state.Phase)
	assert.Equal(t, epoch().Add(time.Minute), state.ListedAt)

	x.Forget(newer)
	_, known := x.State("acme", "east", "gadgets")
	assert.False(t, known, "the source that holds the type forgets it")
}

func TestForgetLetsGoOfOneTypeAndOfTheConnectionWhenItIsTheLast(t *testing.T) {
	x := newOpen(t)
	list(x, from("east", "gadgets", 1), epoch(), member("g-1", holds(kindSerial, "sn-1")))
	list(x, from("east", "widgets", 2), epoch(), member("w-1", holds(kindSerial, "sn-2")))

	x.Forget(from("east", "gadgets", 1))
	assert.Empty(t, hits(x, kindSerial, "sn-1"))
	assert.Len(t, hits(x, kindSerial, "sn-2"), 1, "the other type of the connection stays")
	assert.Len(t, x.States(nil), 1)

	x.Forget(from("east", "widgets", 2))
	assert.Empty(t, x.States(nil))
	assert.Empty(t, *x.list.Load(), "a connection that holds nothing is let go of")
	assert.Zero(t, x.total.Load(), "and so is everything it was charged for")
	assert.Zero(t, x.resources.Load())

	x.Forget(from("east", "widgets", 2))
	x.Forget(from("west", "widgets", 3))
	list(x, from("east", "gadgets", 4), epoch(), member("g-1", holds(kindSerial, "sn-1")))
	assert.Len(t, hits(x, kindSerial, "sn-1"), 1, "a connection that comes back is a connection again")
}

func TestAFrameOfASourceThatNeverBeganMakesNoType(t *testing.T) {
	x := newOpen(t)

	x.Part(from("east", "gadgets", 1), "", []graphextract.KeyMember{member("g-1", holds(kindSerial, "sn-1"))})
	x.End(from("east", "gadgets", 1), true, epoch())
	x.Update(from("east", "gadgets", 1), "", []graphextract.KeyMember{member("g-1", holds(kindSerial, "sn-1"))}, nil)
	x.Suspend(from("east", "gadgets", 1))

	assert.Empty(t, x.States(nil), "what an ended source says late is not a source that follows")
	assert.Empty(t, *x.list.Load())
}

func TestCloseLetsGoOfEverythingAndIgnoresWhatComesAfter(t *testing.T) {
	x := newOpen(t)
	list(x, from("east", "gadgets", 1), epoch(), member("g-1", holds(kindSerial, "sn-1")))
	list(x, from("west", "gadgets", 2), epoch(), member("g-2", holds(kindSerial, "sn-1")))

	x.Close()
	x.Close()

	assert.Empty(t, hits(x, kindSerial, "sn-1"))
	assert.Empty(t, x.States(nil))
	assert.Zero(t, x.total.Load())
	assert.Zero(t, x.resources.Load())
	list(x, from("east", "gadgets", 3), epoch(), member("g-3", holds(kindSerial, "sn-3")))
	x.Follow(from("east", "widgets", 4), nil)
	assert.Empty(t, hits(x, kindSerial, "sn-3"), "a closed index is told nothing")
	assert.Empty(t, x.States(nil))
}

func TestAnAnswerIsACopyOfWhatTheIndexHoldsAndAppendsToWhatItIsGiven(t *testing.T) {
	x := newOpen(t)
	list(x, from("east", "gadgets", 1), epoch(), member("g-1", holds(kindSerial, "sn-1")))

	first := x.Lookup(DigestOf(kindSerial, "sn-1"), []Hit{hit("none", "none", "none", "")})
	require.Len(t, first, 2)
	assert.Equal(t, "none", first[0].Name, "an answer is appended to what the caller gave")
	first[1].Name = "changed"
	assert.Equal(t, "g-1", x.Lookup(DigestOf(kindSerial, "sn-1"), nil)[0].Name, "what a caller does to an answer is not done to the index")
}

// Another object at a name is another entry, though it carries the same keys.
func TestAnEntryCarriesTheIncarnationThatWasListedWithItsKeys(t *testing.T) {
	index := New(DefaultLimits())
	t.Cleanup(index.Close)
	source := graphextract.KeySource{Plugin: "p", Connection: "c", Type: "pods", Session: 1, Polled: false}
	say := func(name, incarnation, value string) {
		index.Update(source, "", []graphextract.KeyMember{{Scope: "", Name: name, Incarnation: incarnation, Keys: []graphhistory.Key{{Kind: "k", Value: value, Relationship: ""}}}}, nil)
	}
	at := func() Entry {
		entry, held := index.Entry(Resource{Plugin: "p", Connection: "c", Type: "pods", Scope: "", Name: "a"}, nil)
		require.True(t, held)
		return entry
	}
	index.Follow(source, nil)
	index.Begin(source, "")
	index.End(source, true, time.Unix(1, 0))

	say("a", "one", "v")
	assert.Equal(t, "one", at().Incarnation)
	say("a", "two", "v")
	assert.Equal(t, "two", at().Incarnation, "another object at the name, with the same keys")
	say("a", "two", "w")
	assert.Equal(t, "two", at().Incarnation, "a value changed")
}
