package resource

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

type callerKey struct{}

// callersRealm gives each call the window its context names, so that one admission serves principals of different owners, and says that the windows it names in hosts are
// the host's own: the others are the pages of a browser, as the realm of a server build would admit them.
type callersRealm struct {
	scopes map[string]*invocation.Scope
	hosts  map[string]bool
}

// newCallersRealm returns a realm of windows of the names, of which those in hosts are the host's own.
func newCallersRealm(names []string, hosts ...string) callersRealm {
	realm := callersRealm{scopes: make(map[string]*invocation.Scope, len(names)), hosts: make(map[string]bool, len(hosts))}
	for _, name := range names {
		realm.scopes[name] = invocation.NewScope(invocation.KindWindow)
	}
	for _, name := range hosts {
		realm.hosts[name] = true
	}
	return realm
}

func (r callersRealm) Context(ctx context.Context) context.Context {
	name, _ := ctx.Value(callerKey{}).(string)
	return r.scopes[name].Context(ctx)
}

func (r callersRealm) HostWindow(principal invocation.Principal) bool {
	for name, scope := range r.scopes {
		if scope.Principal() == principal {
			return r.hosts[name]
		}
	}
	return false
}

func asCaller(ctx context.Context, name string) context.Context {
	return context.WithValue(ctx, callerKey{}, name)
}

// One principal runs at most the calls its kind may, of the pool of calls that run at once: a caller that loops waits behind its own calls and is refused in the end,
// the pool keeps slots for the others, and the call that waits holds none.
func TestGraphHistoryAPrincipalAtItsLimitWaitsBehindItsOwnCallsAndAnotherIsStillServed(t *testing.T) {
	realm := newCallersRealm([]string{"looping", "other"}, "other")
	fixture := newHistoryFixture(t, fixtureOptions{located: []string{"web-0"}, realm: realm})
	clock := &ingestFakeClock{}
	fixture.admission.clock = clock
	limit := access.CallLimit(invocation.KindWindow)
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

	again := make(chan struct{})
	fixture.backend.history = func(graphhistory.HistoryQuery) (graphhistory.HistoryResult, error) {
		entered <- struct{}{}
		<-again
		return graphhistory.HistoryResult{}, nil
	}
	for range limit {
		running.Go(func() {
			_, historyErr := fixture.service.History(asCaller(t.Context(), "looping"), graphquery.HistoryRequest{Target: historyTarget("web-0")})
			assert.NoError(t, historyErr)
		})
	}
	for range limit {
		select {
		case <-entered:
		case <-time.After(10 * time.Second):
			require.FailNow(t, "a place of the principal was not given back")
		}
	}
	close(again)
	running.Wait()
}

// Each page of a browser is a principal of its own, so that two that loop would hold the whole pool, and starve the windows of the host, if a principal's limit were all there is.
// The pages hold half of the pool between them: the one that finds the half taken waits behind the others and holds no slot, and a window of the host runs its own calls in the
// other half whatever the pages do.
func TestGraphHistoryPagesOfABrowserThatLoopHoldHalfThePoolAndAWindowOfTheHostIsStillServed(t *testing.T) {
	realm := newCallersRealm([]string{"page 1", "page 2", "person"}, "person")
	fixture := newHistoryFixture(t, fixtureOptions{located: []string{"web-0"}, realm: realm})
	clock := &ingestFakeClock{}
	fixture.admission.clock = clock
	limit := access.CallLimit(invocation.KindWindow)
	require.Equal(t, access.GuestPool, limit, "one page may hold the whole of the pages' share, which is what makes a second page the one that is refused")
	entered, release := make(chan struct{}, access.CallPool), make(chan struct{})
	fixture.backend.history = func(graphhistory.HistoryQuery) (graphhistory.HistoryResult, error) {
		entered <- struct{}{}
		<-release
		return graphhistory.HistoryResult{}, nil
	}
	var running sync.WaitGroup
	call := func(name string) {
		running.Go(func() {
			_, err := fixture.service.History(asCaller(t.Context(), name), graphquery.HistoryRequest{Target: historyTarget("web-0")})
			assert.NoError(t, err)
		})
	}
	for range limit {
		call("page 1")
	}
	for range limit {
		<-entered
	}
	require.Len(t, fixture.admission.slots, access.GuestPool, "the first page holds the share of the pages")

	refused := make(chan error, 1)
	go func() {
		_, err := fixture.service.History(asCaller(t.Context(), "page 2"), graphquery.HistoryRequest{Target: historyTarget("web-0")})
		refused <- err
	}()
	require.Eventually(t, func() bool { return clock.waiting() == 1 }, 10*time.Second, time.Millisecond)
	assert.Len(t, fixture.admission.slots, access.GuestPool, "a page that finds the share of the pages taken holds no slot of the pool")

	for range access.CallLimit(invocation.KindWindow) {
		call("person")
	}
	for range access.CallLimit(invocation.KindWindow) {
		select {
		case <-entered:
		case <-time.After(10 * time.Second):
			require.FailNow(t, "a window of the host did not reach the half of the pool that is kept for it")
		}
	}
	assert.Len(t, fixture.admission.slots, access.CallPool, "the window of the host runs its calls in the other half, while the pages hold theirs")

	clock.fire()
	assert.Equal(t, "RESOURCE_LIMIT", codeOf(t, <-refused), "no call of the pages ended in the time the second page may wait")
	close(release)
	running.Wait()
	assert.Empty(t, fixture.admission.slots, "every slot is given back")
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
}
