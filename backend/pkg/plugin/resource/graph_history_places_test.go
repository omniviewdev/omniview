package resource

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

type callerKey struct{}

// callersRealm gives each call the window its context names, so that one admission serves principals of different owners.
type callersRealm map[string]*invocation.Scope

func (r callersRealm) Context(ctx context.Context) context.Context {
	name, _ := ctx.Value(callerKey{}).(string)
	return r[name].Context(ctx)
}

func asCaller(ctx context.Context, name string) context.Context {
	return context.WithValue(ctx, callerKey{}, name)
}

// One principal runs at most the calls its kind may, of the pool of calls that run at once: a caller that loops waits behind its own calls and is refused in the end,
// the pool keeps slots for the others, and the call that waits holds none.
func TestGraphHistoryAPrincipalAtItsLimitWaitsBehindItsOwnCallsAndAnotherIsStillServed(t *testing.T) {
	realm := callersRealm{"looping": invocation.NewScope(invocation.KindWindow), "other": invocation.NewScope(invocation.KindWindow)}
	fixture := newHistoryFixture(t, fixtureOptions{located: []string{"web-0"}, realm: realm})
	clock := &ingestFakeClock{}
	fixture.admission.clock = clock
	limit := graphHistoryCallLimit(invocation.KindWindow)
	require.Less(t, limit, cap(fixture.admission.slots), "a window does not hold the whole pool")
	entered, release := make(chan struct{}, limit), make(chan struct{})
	fixture.backend.history = func(graphhistory.HistoryQuery) (graphhistory.HistoryResult, error) {
		entered <- struct{}{}
		<-release
		return graphhistory.HistoryResult{}, nil
	}
	fixture.backend.catalog = func(graphhistory.CatalogQuery) (graphhistory.CatalogResult, error) {
		return graphhistory.CatalogResult{}, nil
	}
	var running sync.WaitGroup
	for range limit {
		running.Go(func() {
			_, err := fixture.service.History(asCaller(t.Context(), "looping"), graphquery.HistoryRequest{Target: historyTarget("web-0")})
			assert.NoError(t, err)
		})
	}
	for range limit {
		<-entered
	}
	require.Len(t, fixture.admission.slots, limit, "each call that runs holds a slot")

	refused := make(chan error, 1)
	go func() {
		_, err := fixture.service.History(asCaller(t.Context(), "looping"), graphquery.HistoryRequest{Target: historyTarget("web-0")})
		refused <- err
	}()
	require.Eventually(t, func() bool { return clock.waiting() == 1 }, 10*time.Second, time.Millisecond)
	assert.Len(t, fixture.admission.slots, limit, "a call that waits behind the calls of its own principal holds no slot of the pool")

	_, err := fixture.service.Catalog(asCaller(t.Context(), "other"), graphquery.CatalogRequest{Target: historyConnection()})
	require.NoError(t, err, "another principal has places of its own, and the pool has slots left")

	clock.fire()
	assert.Equal(t, "RESOURCE_LIMIT", codeOf(t, <-refused), "no call of the principal ended in the time it may wait")
	close(release)
	running.Wait()
	assert.Empty(t, fixture.admission.slots, "every slot is given back")
	assert.Empty(t, fixture.admission.places.running, "and every place")
}

// A target that the boundary refuses is refused as it is, and takes no slot: the slot is taken for a call that was admitted, so that calls that are refused cannot hold
// the pool.
func TestGraphHistoryATargetThatIsRefusedTakesNoSlot(t *testing.T) {
	fixture := newHistoryFixture(t, fixtureOptions{deny: func(invocation.Target) bool { return true }})
	clock := &ingestFakeClock{}
	fixture.admission.clock = clock
	for range cap(fixture.admission.slots) {
		fixture.admission.slots <- struct{}{}
	}

	_, err := fixture.service.Catalog(t.Context(), graphquery.CatalogRequest{Target: historyConnection()})

	require.Error(t, err)
	assert.NotEqual(t, "RESOURCE_LIMIT", codeOfOrEmpty(err), "the refusal is the boundary's, and the call did not wait for a slot to be refused")
	assert.Zero(t, clock.waiting())
	assert.Len(t, fixture.admission.slots, cap(fixture.admission.slots), "it took no slot, and gave none back")
	assert.Empty(t, fixture.admission.places.running)
}

// The numbers are the access package's: the host holds the pool, a person's windows keep half of it, nobody else holds more than a quarter, and a kind that has no
// limit may run no call.
func TestGraphHistoryEachKindOfPrincipalHasTheCallsOfTheAccessTable(t *testing.T) {
	for kind, limit := range map[invocation.Kind]int{
		invocation.KindHost: 16, invocation.KindWindow: 8, invocation.KindPluginUI: 4, invocation.KindPlugin: 4, invocation.KindAgent: 2, invocation.KindAutomation: 2,
		invocation.Kind(""): 0, invocation.Kind("other"): 0,
	} {
		assert.Equal(t, limit, graphHistoryCallLimit(kind), string(kind))
	}
	assert.Equal(t, 16, maxGraphHistoryCalls)
}
