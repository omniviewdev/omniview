package links

import (
	"fmt"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphextract"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

// numbered makes n members that each hold a value of their own.
func numbered(from, n int) []graphextract.KeyMember {
	members := make([]graphextract.KeyMember, 0, n)
	for i := from; i < from+n; i++ {
		members = append(members, member(fmt.Sprintf("g-%d", i), holds(kindSerial, fmt.Sprintf("sn-%d", i))))
	}
	return members
}

// bounded returns an index with the limits, which is checked for the agreement of its tables when the test ends.
func bounded(t *testing.T, limits Limits) *Index {
	t.Helper()
	x := New(limits)
	t.Cleanup(func() { checkInvariants(t, x) })
	return x
}

// costOf is what an index is charged for the lists of the connections that it is told of, each of as many members as the count says, each with a key of its own.
func costOf(t *testing.T, sizes ...int) int64 {
	t.Helper()
	x := newOpen(t)
	for i, n := range sizes {
		list(x, from(fmt.Sprintf("c-%d", i), "gadgets", uint64(i+1)), epoch(), numbered(i*1000, n)...)
	}
	return x.total.Load()
}

func TestAConnectionHoldsAtMostItsResourcesAndSaysHowManyItLeftOut(t *testing.T) {
	limits := open()
	limits.ConnectionResources = 3
	x := bounded(t, limits)
	source := from("east", "gadgets", 1)

	list(x, source, epoch(), numbered(1, 5)...)

	state := stateOf(t, x, "east", "gadgets")
	assert.Equal(t, 3, state.Resources, "a connection holds what it has room for")
	assert.Equal(t, 2, state.Dropped, "and counts what it left out: the bound hides nothing")
	assert.Len(t, hits(x, kindSerial, "sn-1"), 1, "what came first is held")
	assert.Empty(t, hits(x, kindSerial, "sn-5"), "and what came after the room was gone is not")
	assert.Equal(t, Indexed, state.Phase)

	// A resource that ends makes room for the next that comes, and the count is of what a list left out, so a later change does not reset it.
	x.Update(source, "", []graphextract.KeyMember{member("g-6", holds(kindSerial, "sn-6"))}, nil)
	assert.Empty(t, hits(x, kindSerial, "sn-6"), "there is no room yet")
	x.Update(source, "", nil, []graphextract.KeyGone{{Scope: "", Name: "g-1"}})
	x.Update(source, "", []graphextract.KeyMember{member("g-6", holds(kindSerial, "sn-6"))}, nil)
	assert.Len(t, hits(x, kindSerial, "sn-6"), 1, "room that is made is used")
	assert.Equal(t, 3, stateOf(t, x, "east", "gadgets").Resources)

	x.Begin(source, "")
	assert.Zero(t, stateOf(t, x, "east", "gadgets").Dropped, "a list that begins counts afresh")
}

func TestAConnectionHoldsAtMostItsBytes(t *testing.T) {
	limits := open()
	limits.ConnectionBytes = costOf(t, 2) + 1
	x := bounded(t, limits)

	list(x, from("east", "gadgets", 1), epoch(), numbered(1, 4)...)

	state := stateOf(t, x, "east", "gadgets")
	assert.Equal(t, 2, state.Resources)
	assert.Equal(t, 2, state.Dropped)
	assert.LessOrEqual(t, x.total.Load(), limits.ConnectionBytes, "what the index is charged never passes what a connection may hold")
}

func TestLinkIndexAdmitsTheInternedTextsOnlyOnceAndWithinBudget(t *testing.T) {
	source := from("east", "gadgets", 1)
	one := scoped("ns=a", "x", holds(kindSerial, "first"))
	both := scoped("ns=a", "x", refers(kindSerial, "first", relUses), refers(kindSerial, "second", relUses))
	full := newOpen(t)
	list(full, source, epoch(), both)
	exact := full.total.Load()

	for _, budget := range []int64{400, exact - 1, exact} {
		limits := open()
		limits.ConnectionBytes, limits.TotalBytes = budget, budget
		x := bounded(t, limits)
		list(x, source, epoch(), one)
		assert.LessOrEqual(t, x.total.Load(), budget)
		if budget == 400 {
			assert.Empty(t, hits(x, kindSerial, "first"))
			assert.Equal(t, 1, stateOf(t, x, "east", "gadgets").Dropped)
		}

		x.Update(source, "", []graphextract.KeyMember{both}, nil)
		assert.LessOrEqual(t, x.total.Load(), budget)
		assert.Equal(t, budget == exact, len(hits(x, kindSerial, "second")) == 1, "the same new kind and relationship each cost one text")
	}
}

func TestLinkIndexReleasesEmptyUnitsAndBoundsOpenOnes(t *testing.T) {
	limits := open()
	limits.ConnectionBytes, limits.ConnectionResources = 512, 0
	x := bounded(t, limits)
	source := from("east", "gadgets", 1)
	x.Follow(source)
	sh := x.find("acme", "east")
	base := sh.used
	for i := range 100 {
		scope := fmt.Sprintf("ns=%d", i)
		x.Begin(source, scope)
		x.Part(source, scope, []graphextract.KeyMember{scoped(scope, "x")})
		x.End(source, scope, true, epoch())
	}
	assert.Empty(t, sh.cells["gadgets"].units)
	assert.Equal(t, base, sh.used)
	assert.Equal(t, Indexed, stateOf(t, x, "east", "gadgets").Phase, "even a list without keys landed")

	for i := range 100 {
		scope := fmt.Sprintf("ns=%d", i)
		x.Begin(source, scope)
		x.Part(source, scope, []graphextract.KeyMember{scoped(scope, "x", holds(kindSerial, "a"))})
	}
	assert.Greater(t, sh.used, base)
	assert.LessOrEqual(t, sh.used, limits.ConnectionBytes)
	assert.Less(t, len(sh.cells["gadgets"].units), 100)
	for i := range 100 {
		x.End(source, fmt.Sprintf("ns=%d", i), true, epoch())
	}
	assert.Empty(t, sh.cells["gadgets"].units)
	assert.Equal(t, base, sh.used)
	state := stateOf(t, x, "east", "gadgets")
	assert.Equal(t, Indexed, state.Phase)
	assert.Equal(t, 100, state.Dropped, "even a scope that could not fit counts its missed resources")
}

func TestLinkIndexFreesTheCapacityOfSparsePostings(t *testing.T) {
	x := newOpen(t)
	source := from("east", "gadgets", 1)
	batch := numbered(0, 512)
	for i := range batch {
		batch[i].Keys = []graphhistory.Key{holds(kindSerial, "shared")}
	}
	list(x, source, epoch(), batch...)
	x.Update(source, "", numbered(1, len(batch)-1), nil)

	assert.Equal(t, []Hit{hit("east", "gadgets", "g-0", "")}, hits(x, kindSerial, "shared"))
	sh := x.find("acme", "east")
	v := sh.byDigest[DigestOf(kindSerial, "shared")]
	assert.LessOrEqual(t, cap(sh.values[v].posts), 4, "one posting must not retain a whole list's storage")
}

func TestEveryConnectionTogetherHoldAtMostTheTotalAndOneThatListsALotDoesNotTakeTheRoomOfTheOthersBack(t *testing.T) {
	limits := open()
	limits.TotalBytes = costOf(t, 2, 1) + 1
	x := bounded(t, limits)
	list(x, from("east", "gadgets", 1), epoch(), numbered(1, 2)...)

	list(x, from("west", "gadgets", 2), epoch(), numbered(10, 3)...)

	assert.Equal(t, 2, stateOf(t, x, "east", "gadgets").Resources, "a connection that listed is not made to give back what it holds")
	west := stateOf(t, x, "west", "gadgets")
	assert.Equal(t, 1, west.Resources, "the room that is left goes to the next, and what does not fit is counted")
	assert.Equal(t, 2, west.Dropped)
	assert.LessOrEqual(t, x.total.Load(), limits.TotalBytes)

	x.Forget(from("east", "gadgets", 1))
	list(x, from("west", "gadgets", 2), epoch(), numbered(10, 3)...)
	assert.Equal(t, 3, stateOf(t, x, "west", "gadgets").Resources, "a connection that ends gives its room back, and the next list of another uses it")
	assert.Zero(t, stateOf(t, x, "west", "gadgets").Dropped)
}

func TestEveryConnectionTogetherHoldAtMostTheTotalResources(t *testing.T) {
	limits := open()
	limits.TotalResources = 4
	x := bounded(t, limits)

	list(x, from("east", "gadgets", 1), epoch(), numbered(1, 3)...)
	list(x, from("west", "gadgets", 2), epoch(), numbered(10, 3)...)

	assert.Equal(t, int64(4), x.resources.Load())
	assert.Equal(t, 1, stateOf(t, x, "west", "gadgets").Resources)
	assert.Equal(t, 2, stateOf(t, x, "west", "gadgets").Dropped)
}

func TestAResourceWhoseKeysGrowPastTheBoundIsLeftOutAndCounted(t *testing.T) {
	limits := open()
	limits.ConnectionBytes = costOf(t, 1) + 5*costKey
	x := bounded(t, limits)
	source := from("east", "gadgets", 1)
	list(x, source, epoch(), numbered(1, 1)...)

	many := make([]graphhistory.Key, 0, 20)
	for i := range 20 {
		many = append(many, holds(kindSerial, fmt.Sprintf("big-%d", i)))
	}
	x.Update(source, "", []graphextract.KeyMember{member("g-1", many...)}, nil)

	state := stateOf(t, x, "east", "gadgets")
	assert.Zero(t, state.Resources, "a resource whose new keys do not fit holds none of its old ones: a key that is not the last the source said is not kept")
	assert.Equal(t, 1, state.Dropped)
	assert.Empty(t, hits(x, kindSerial, "sn-1"))

	x.Update(source, "", []graphextract.KeyMember{member("g-1", holds(kindSerial, "sn-1"))}, nil)
	assert.Len(t, hits(x, kindSerial, "sn-1"), 1, "and it is held again when it fits")
}

func TestTheBoundsHoldWhenConnectionsAreFedAtOnce(t *testing.T) {
	const feeders, each = 8, 400
	limits := open()
	limits.TotalResources = 500
	limits.TotalBytes = 1 << 40
	x := bounded(t, limits)

	var group sync.WaitGroup
	for i := range feeders {
		group.Add(1)
		go func() {
			defer group.Done()
			list(x, from(fmt.Sprintf("c-%d", i), "gadgets", uint64(i+1)), epoch(), numbered(i*each, each)...)
		}()
	}
	group.Wait()

	assert.GreaterOrEqual(t, x.resources.Load(), int64(limits.TotalResources), "the room was used")
	assert.LessOrEqual(t, x.resources.Load(), int64(limits.TotalResources+feeders), "and the bound is passed by no more than what the connections that were fed at once each added")
	var held, dropped int
	for _, state := range x.States(nil) {
		held, dropped = held+state.Resources, dropped+state.Dropped
	}
	assert.Equal(t, feeders*each, held+dropped, "every resource is held or counted as left out")
	require.Equal(t, int64(held), x.resources.Load())
}

func TestWhatTheIndexIsChargedReturnsToNothingWhenEverythingEnds(t *testing.T) {
	x := newOpen(t)
	list(x, from("east", "gadgets", 1), epoch(), numbered(1, 50)...)
	list(x, from("east", "widgets", 2), epoch(), member("w-1", holds(kindSerial, "sn-1"), refers(kindHost, "a.example", relUses), refers(kindHost, "a.example", "mounts")))
	assert.Positive(t, x.total.Load())

	x.Forget(from("east", "gadgets", 1))
	x.Forget(from("east", "widgets", 2))

	assert.Zero(t, x.total.Load(), "a resource, a key, a value and a text are each charged once and given back once")
	assert.Zero(t, x.resources.Load())
}
