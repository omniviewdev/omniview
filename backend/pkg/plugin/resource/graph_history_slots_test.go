package resource

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

func holdOneSlot(t *testing.T, fixture historyFixture) (func(), <-chan error, *ingestFakeClock) {
	t.Helper()
	clock := &ingestFakeClock{}
	fixture.service.clock = clock
	fixture.service.slots = make(chan struct{}, 1)
	entered, release := make(chan struct{}), make(chan struct{})
	fixture.backend.history = func(graphhistory.HistoryQuery) (graphhistory.HistoryResult, error) {
		close(entered)
		<-release
		return graphhistory.HistoryResult{}, nil
	}
	finished := make(chan error, 1)
	go func() {
		_, err := fixture.service.History(context.Background(), graphquery.HistoryRequest{Target: historyTarget("web-0")})
		finished <- err
	}()
	<-entered
	return func() { close(release) }, finished, clock
}

func TestGraphHistoryACallPastItsConcurrencyBoundWaitsForASlotBeforeItIsRefused(t *testing.T) {
	fixture := newHistoryFixture(t, fixtureOptions{})
	release, finished, clock := holdOneSlot(t, fixture)

	refused := make(chan error, 1)
	go func() {
		_, err := fixture.service.Catalog(context.Background(), graphquery.CatalogRequest{Target: historyConnection()})
		refused <- err
	}()
	require.Eventually(t, func() bool { return clock.waiting() == 1 }, 10*time.Second, time.Millisecond)
	clock.mu.Lock()
	delays := slices.Clone(clock.delays)
	clock.mu.Unlock()
	assert.Equal(t, []time.Duration{graphHistorySlotWait}, delays, "a call that finds every slot taken waits for one, for the time the host chose")
	select {
	case err := <-refused:
		t.Fatalf("the call was refused before the wait ended: %v", err)
	default:
	}

	clock.fire()
	assert.Equal(t, "RESOURCE_LIMIT", codeOf(t, <-refused), "no slot was let go in that time")
	release()
	require.NoError(t, <-finished)
	_, err := fixture.service.Catalog(context.Background(), graphquery.CatalogRequest{Target: historyConnection()})
	assert.NotEqual(t, "RESOURCE_LIMIT", codeOfOrEmpty(err), "the slot is free again once the call ends")
}

func TestGraphHistoryACallThatWaitsForASlotTakesOneThatIsLetGoInTime(t *testing.T) {
	fixture := newHistoryFixture(t, fixtureOptions{})
	release, finished, clock := holdOneSlot(t, fixture)

	taken := make(chan error, 1)
	go func() {
		_, err := fixture.service.Catalog(context.Background(), graphquery.CatalogRequest{Target: historyConnection()})
		taken <- err
	}()
	require.Eventually(t, func() bool { return clock.waiting() == 1 }, 10*time.Second, time.Millisecond)
	release()
	require.NoError(t, <-finished)
	assert.NotEqual(t, "RESOURCE_LIMIT", codeOfOrEmpty(<-taken), "a slot that was let go within the wait is the waiting call's")
}

func TestGraphHistoryASlotWaitNeverOutlastsTheDeadlineOfTheCall(t *testing.T) {
	fixture := newHistoryFixture(t, fixtureOptions{})
	clock := &ingestFakeClock{}
	fixture.service.clock = clock
	fixture.service.slots = make(chan struct{}, 1)
	fixture.service.slots <- struct{}{}
	caller := invocation.NewScope(invocation.KindWindow).Principal()

	refused := make(chan error, 1)
	go func() {
		_, err := fixture.service.takeSlot(context.Background(), caller, 40*time.Millisecond)
		refused <- err
	}()
	require.Eventually(t, func() bool { return clock.waiting() == 1 }, 10*time.Second, time.Millisecond)
	clock.mu.Lock()
	delays := slices.Clone(clock.delays)
	clock.mu.Unlock()
	assert.Equal(t, []time.Duration{40 * time.Millisecond}, delays)
	clock.fire()
	assert.Equal(t, "RESOURCE_LIMIT", codeOf(t, <-refused))

	leaving, leave := context.WithCancel(context.Background())
	gone := make(chan error, 1)
	go func() {
		_, err := fixture.service.takeSlot(leaving, caller, time.Minute)
		gone <- err
	}()
	require.Eventually(t, func() bool { return clock.waiting() == 1 }, 10*time.Second, time.Millisecond)
	leave()
	assert.ErrorIs(t, <-gone, context.Canceled, "a caller that leaves does not wait on")
}
