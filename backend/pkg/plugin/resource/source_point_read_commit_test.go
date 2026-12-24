package resource

import (
	"slices"
	"sync"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata/viewdatatest"
)

// holdSearchRefresh makes the route's catalog search refresh look busy, so that a revision only queues one (and a later revision replaces it) until the function it
// returns runs the worker. It is the coalescing window of the refresh, held open.
func holdSearchRefresh(ctrl *controller) func() {
	ctrl.pluginsMu.Lock()
	generation := ctrl.plugins["p1"]
	state := generation.catalogBindings["conn-1"]
	state.refreshRunning = true
	generation.catalogBindings["conn-1"] = state
	ctrl.pluginsMu.Unlock()
	return func() { ctrl.runCatalogSearchRefresh("p1", generation, "conn-1") }
}

// toldValue says whether any event of the view carried the record with that value.
func toldValue(t *testing.T, events *recordingEmitter, view viewdata.Opened, value string) bool {
	t.Helper()
	for _, emitted := range events.EventsWithKey(view.ViewID) {
		event := requireSourceViewEvent(t, emitted)
		for _, record := range slices.Concat(event.Records, event.Upserts) {
			if viewdatatest.Exact(record.Record).Map["value"].String == value {
				return true
			}
		}
	}
	return false
}

// A revision that stops reading the object as its session does retires the session when the host commits it, whatever the search refresh does later: a revision that
// removes the dimension that selects the ID and one that restores it, both inside one coalescing window of the refresh, retire it, and nothing the plugin sends after
// the first commit reaches the record's readers.
func TestAPointReadIsRetiredWhenTheCatalogIsCommittedNotWhenItsSearchIsRefreshed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, events, provider, target, catalog := pointWidgetsCatalogFixture(t, true)
		_, ctx := windowScope(t, ctrl)
		opened := openBinding(ctx, t, ctrl, pointWidgetBinding(target.Target, "w1"))
		open := readPoint(t, provider)
		synctest.Wait()
		require.Equal(t, viewdata.PhaseReady, lastState(t, events, opened).Phase)
		release := holdSearchRefresh(ctrl)

		catalog.declare(t, ctrl, false)
		upserted(open, pointWidgetObservations(open.request.Target, "during", "w1")[0])
		synctest.Wait()
		catalog.declare(t, ctrl, true)
		synctest.Wait()
		require.False(t, toldValue(t, events, opened, "during"), "nothing the plugin sends after the commit reaches the reader")
		require.Equal(t, viewdata.PhaseFailed, lastState(t, events, opened).Phase, "the session is retired at the commit")
		require.True(t, streamClosed(open))

		release()
		synctest.Wait()
		noOpens(t, provider, "the coalesced refresh")
		require.Equal(t, viewdata.PhaseFailed, lastState(t, events, opened).Phase)
	})
}

// parkFirst holds the first call the host asks of the authorizer after arm, until release: a step of a recovery that runs under no lock of the session.
type parkFirst struct {
	mu      sync.Mutex
	armed   bool
	reached chan struct{}
	release chan struct{}
}

func (p *parkFirst) authorize(invocation.Principal, string, invocation.Target) error {
	p.mu.Lock()
	armed := p.armed
	p.armed = false
	p.mu.Unlock()
	if armed {
		close(p.reached)
		<-p.release
	}
	return nil
}

// A recovery that asks the plugin and the host under no lock of the session finds a session that was retired meanwhile retired, and does not bind it again.
func TestARecoveryDoesNotBindAgainAnObjectSessionRetiredWhileItRan(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, events, provider, target, _ := pointWidgetsCatalogFixture(t, true)
		park := &parkFirst{reached: make(chan struct{}), release: make(chan struct{})}
		ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(park.authorize))
		_, ctx := windowScope(t, ctrl)
		opened := openBinding(ctx, t, ctrl, pointWidgetBinding(target.Target, "w1"))
		readPoint(t, provider)
		synctest.Wait()
		session := viewOf(ctrl, opened.ViewID).session

		park.mu.Lock()
		park.armed = true
		park.mu.Unlock()
		recovered := make(chan struct{})
		go func() {
			defer close(recovered)
			recoverRoute(ctrl)
		}()
		<-park.reached
		session.retireObjectRead("")
		close(park.release)
		<-recovered
		synctest.Wait()
		noOpens(t, provider, "a recovery of a session retired while it ran")
		require.Equal(t, viewdata.PhaseFailed, lastState(t, events, opened).Phase)
	})
}

// Retirement happens once: later revisions that change how the type reads again do not retire the retired session again, rename it again or tell its readers again.
func TestAnObjectSessionIsRetiredOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, events, provider, target, catalog := pointWidgetsCatalogFixture(t, true)
		_, ctx := windowScope(t, ctrl)
		opened := openBinding(ctx, t, ctrl, pointWidgetBinding(target.Target, "w1"))
		readPoint(t, provider)
		synctest.Wait()
		session := viewOf(ctrl, opened.ViewID).session

		catalog.declare(t, ctrl, false)
		synctest.Wait()
		require.Equal(t, viewdata.PhaseFailed, lastState(t, events, opened).Phase)
		ctrl.sources.mu.Lock()
		key := session.key
		ctrl.sources.mu.Unlock()
		told := len(events.EventsWithKey(opened.ViewID))

		catalog.declare(t, ctrl, true)
		synctest.Wait()
		catalog.declare(t, ctrl, false)
		synctest.Wait()
		ctrl.sources.mu.Lock()
		later := session.key
		ctrl.sources.mu.Unlock()
		require.Equal(t, key, later, "the retired session keeps the key it was retired under")
		require.Len(t, events.EventsWithKey(opened.ViewID), told, "and its readers are told nothing more")
	})
}
