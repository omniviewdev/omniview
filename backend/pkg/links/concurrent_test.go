package links

import (
	"fmt"
	"sync"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphextract"
)

// worker feeds one connection the way sources do, one frame after another from one goroutine: a list, a change, and the end of one type.
func worker(x *Index, connection string, rounds int) {
	source := from(connection, "gadgets", 1)
	other := from(connection, "widgets", 2)
	x.Follow(other, nil)
	for round := range rounds {
		members := make([]graphextract.KeyMember, 0, 10)
		for i := range 10 {
			members = append(members, member(fmt.Sprintf("g-%d", i), holds(kindSerial, fmt.Sprintf("sn-%s-%d", connection, i)), refers(kindHost, "shared.example", relUses)))
		}
		list(x, source, epoch().Add(0), members...)
		x.Update(other, "", []graphextract.KeyMember{member(fmt.Sprintf("w-%d", round), holds(kindToken, fmt.Sprintf("tk-%d", round)))}, nil)
		x.Update(other, "", nil, []graphextract.KeyGone{{Scope: "", Name: fmt.Sprintf("w-%d", round)}})
	}
	var gone []graphextract.KeyGone
	for i := range 5 {
		gone = append(gone, graphextract.KeyGone{Scope: "", Name: fmt.Sprintf("g-%d", i)})
	}
	x.Update(source, "", nil, gone)
	x.Forget(other)
}

// reader reads the index the way the hub does, while it is fed.
func reader(x *Index, passes int) {
	var found []Hit
	var states []TypeState
	var keys []Key
	for range passes {
		found = x.Lookup(DigestOf(kindHost, "shared.example"), found[:0])
		states = x.States(states[:0])
		keys, _ = x.Keys(resourceOf("c-0", "gadgets", "g-7"), keys[:0])
		_, _ = x.State("acme", "c-1", "gadgets")
	}
}

func TestSourcesFeedAndTheHubReadsTogetherAndTheIndexIsAsTheFramesSayWhenTheyAreDone(t *testing.T) {
	const workers, rounds, readers = 4, 25, 3
	synctest.Test(t, func(t *testing.T) {
		x := New(open())
		var group sync.WaitGroup
		for i := range workers {
			group.Go(func() { worker(x, fmt.Sprintf("c-%d", i), rounds) })
		}
		for range readers {
			group.Go(func() { reader(x, 300) })
		}
		group.Wait()

		checkInvariants(t, x)
		assert.Len(t, x.Lookup(DigestOf(kindHost, "shared.example"), nil), workers*5, "every connection's resources that refer to the value are found, across connections")
		for i := range workers {
			state := stateOf(t, x, fmt.Sprintf("c-%d", i), "gadgets")
			assert.Equal(t, Indexed, state.Phase)
			assert.Equal(t, 5, state.Resources)
			_, known := x.State("acme", fmt.Sprintf("c-%d", i), "widgets")
			assert.False(t, known, "a type that was forgotten is not followed")
		}
		x.Close()
		assert.Empty(t, x.States(nil))
	})
}

func TestAnIndexThatIsClosedWhileItIsFedAndReadIsEmptyAndNothingOutlivesIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		x := New(open())
		var group sync.WaitGroup
		started := make(chan struct{})
		for i := range 4 {
			group.Go(func() {
				<-started
				worker(x, fmt.Sprintf("c-%d", i), 20)
			})
		}
		group.Go(func() {
			<-started
			reader(x, 300)
		})
		close(started)
		x.Close()
		group.Wait()

		// The index has no goroutine of its own, so the bubble ends when the goroutines of the test do: one that outlived the index would end the test in a deadlock.
		assert.Empty(t, x.States(nil))
		assert.Zero(t, x.total.Load())
		assert.Zero(t, x.resources.Load())
		require.Empty(t, *x.list.Load())
	})
}
