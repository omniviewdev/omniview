package resource

import (
	"context"
	"fmt"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// agentRead is the context of a read of an agent once the boundary has admitted it, as the principal of a call is known to the pool by the request that the admission makes of it.
func agentRead(t *testing.T, session string) context.Context {
	t.Helper()
	admitted, err := invocation.NewBoundary(invocation.AuthorizeFunc(func(invocation.Principal, string, invocation.Target) error { return nil })).
		Admit(invocation.ForAgent(session).Context(t.Context()), "graph.GetRelated", invocation.Target{})
	require.NoError(t, err)
	return admitted
}

// The reads that no service of the history makes draw on the pool that the services share: a read holds a slot while it runs, under the deadline of a read, and gives it back.
func TestGraphReadPoolHoldsASlotOfTheSharedPoolUnderTheDeadlineOfARead(t *testing.T) {
	fixture := newHistoryFixture(t, fixtureOptions{})
	pool := NewGraphReadPool(fixture.admission)
	ran := false

	err := pool.Run(agentRead(t, "session"), func(ctx context.Context) error {
		ran = true
		assert.Len(t, fixture.admission.slots, 1, "the read holds a slot of the pool that the services share")
		deadline, bounded := ctx.Deadline()
		assert.True(t, bounded, "the read has a deadline")
		assert.LessOrEqual(t, time.Until(deadline), fixture.admission.readTimeout, "which is the deadline of a read")
		return nil
	})

	require.NoError(t, err)
	assert.True(t, ran)
	assert.Empty(t, fixture.admission.slots, "and gives the slot back")
}

// The agents' reads together hold the guests' share of the pool, and no more: a read that finds the share taken waits for one to end for as long as a call of a service does, and is then
// refused, without running. The person's own windows keep the other half.
func TestGraphReadPoolRefusesTheReadThatFindsTheGuestsShareTaken(t *testing.T) {
	fixture := newHistoryFixture(t, fixtureOptions{})
	clock := &ingestFakeClock{}
	fixture.admission.clock = clock
	pool := NewGraphReadPool(fixture.admission)
	entered, release := make(chan struct{}, access.GuestPool), make(chan struct{})
	var running sync.WaitGroup
	for i := range access.GuestPool {
		running.Go(func() {
			assert.NoError(t, pool.Run(agentRead(t, fmt.Sprintf("session-%d", i)), func(context.Context) error {
				entered <- struct{}{}
				<-release
				return nil
			}))
		})
	}
	for range access.GuestPool {
		<-entered
	}

	lateRead := agentRead(t, "late")
	refused := make(chan error, 1)
	go func() {
		refused <- pool.Run(lateRead, func(context.Context) error {
			t.Error("a read that found no slot ran")
			return nil
		})
	}()
	require.Eventually(t, func() bool { return clock.waiting() == 1 }, 10*time.Second, time.Millisecond)
	clock.fire()

	assert.Equal(t, "RESOURCE_LIMIT", codeOf(t, <-refused), "no read of the guests ended in the time it may wait")
	close(release)
	running.Wait()
	assert.Empty(t, fixture.admission.slots, "every slot is given back")
}

// One session of an agent runs no more reads than its kind may at once, whichever principal each read is made as, and a read of another session is not held behind it: the pool counts the places by the
// holder of the call, which is the session for an agent. A read that finds the places of its session taken waits for one to end as long as a call of a service does, and is then refused; the places that
// the reads give back are the session's again.
func TestGraphReadPoolHoldsASessionToTheLimitOfItsKindAndNoOtherSessionBehindIt(t *testing.T) {
	fixture := newHistoryFixture(t, fixtureOptions{})
	clock := &ingestFakeClock{}
	fixture.admission.clock = clock
	pool := NewGraphReadPool(fixture.admission)
	limit := access.CallLimit(invocation.KindAgent)
	entered, release := make(chan struct{}, limit+1), make(chan struct{})
	var running sync.WaitGroup
	hold := func(session string) {
		running.Go(func() {
			assert.NoError(t, pool.Run(agentRead(t, session), func(context.Context) error {
				entered <- struct{}{}
				<-release
				return nil
			}))
		})
	}
	for range limit {
		hold("session-1")
	}
	for range limit {
		<-entered
	}

	lateRead := agentRead(t, "session-1")
	refused := make(chan error, 1)
	go func() {
		refused <- pool.Run(lateRead, func(context.Context) error {
			t.Error("a read of a session that holds all its places ran")
			return nil
		})
	}()
	require.Eventually(t, func() bool { return clock.waiting() == 1 }, 10*time.Second, time.Millisecond)

	hold("session-2")
	<-entered
	clock.fire()

	assert.Equal(t, "RESOURCE_LIMIT", codeOf(t, <-refused), "no place of its session ended in the time the read may wait, though it is a principal that holds none")
	close(release)
	running.Wait()
	assert.Empty(t, fixture.admission.slots, "every slot is given back")
	require.NoError(t, pool.Run(agentRead(t, "session-1"), func(context.Context) error { return nil }), "the places that the reads gave back are the session's again")
}

// The services of the graph embed the admission they share, so that an exported method of it is a method a window could call. The admission has none: what draws on its pool for a caller that is
// no window is a type of its own.
func TestGraphServicesExposeNoMethodOfTheAdmissionTheyShare(t *testing.T) {
	assert.Zero(t, reflect.TypeFor[*GraphHistoryAdmission]().NumMethod())
}
