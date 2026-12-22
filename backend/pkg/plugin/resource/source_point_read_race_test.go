package resource

import (
	"fmt"
	"sync"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
)

// commitObjectReads commits, in the critical section a catalog commit holds, how widgets read, and nothing else: the window in which a commit has fenced a session
// and its retirement has not run yet (it waits for the session's lock).
func commitObjectReads(ctrl *controller, widgets objectRead) {
	ctrl.pluginsMu.Lock()
	defer ctrl.pluginsMu.Unlock()
	generation := ctrl.plugins["p1"]
	state := generation.catalogBindings["conn-1"]
	state.observeObjectReads(map[string]objectRead{pointWidgetType: widgets})
	generation.catalogBindings["conn-1"] = state
}

// A guarded session whose type was sensitive for a while is not current again once the type is plain, although neither commit's retirement has run yet: it is
// retired for good, and applies nothing. A session that requires nothing is not touched.
func TestAGuardedReadStaysFencedWhenItsTypeIsPlainAgain(t *testing.T) {
	for name, next := range map[string]func(*controller, scriptedSourceOpen){
		"the retirements run": func(ctrl *controller, _ scriptedSourceOpen) { ctrl.sources.retireStaleObjectReads("p1", "conn-1") },
		"a frame arrives first": func(_ *controller, open scriptedSourceOpen) {
			upserted(open, pointWidgetObservations(open.request.Target, "during", "w1")[0])
		},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctrl, events, provider, target, _ := pointWidgetsCatalogFixture(t, true)
				_, ctx := windowScope(t, ctrl)
				guarded := openBinding(ctx, t, ctrl, guardedWidgetBinding(target.Target, "w1"))
				guardedOpen := readPoint(t, provider)
				synctest.Wait()
				plain := openBinding(ctx, t, ctrl, pointWidgetBinding(target.Target, "w1"))
				plainOpen := readPoint(t, provider)
				synctest.Wait()

				commitObjectReads(ctrl, objectRead{selectsID: true, sensitive: true})
				commitObjectReads(ctrl, objectRead{selectsID: true, sensitive: false})
				next(ctrl, guardedOpen)
				synctest.Wait()
				require.False(t, toldValue(t, events, guarded, "during"))
				require.Equal(t, viewdata.PhaseFailed, lastState(t, events, guarded).Phase)
				require.True(t, streamClosed(guardedOpen))
				require.Empty(t, viewRows(t, events, guarded))
				require.Equal(t, viewdata.PhaseReady, lastState(t, events, plain).Phase)
				require.False(t, streamClosed(plainOpen))

				again := openBinding(ctx, t, ctrl, guardedWidgetBinding(target.Target, "w1"))
				readPoint(t, provider)
				synctest.Wait()
				require.Equal(t, []string{"w1"}, viewRows(t, events, again), "a binding opened after the reversal reads")
			})
		})
	}
}

// A guarded read prepared before its type was sensitive for a while registers nothing, although the type is plain again by then.
func TestAGuardedReadPreparedBeforeItsTypeWasSensitiveRegistersNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _, provider, target, catalog := pointWidgetsCatalogFixture(t, true)
		reader, ctx := windowScope(t, ctrl)
		park := newParkSession(reader.Principal().Owner())
		ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(park.authorize))

		park.arm()
		stale := make(chan error, 1)
		go func() {
			_, err := ctrl.ViewArm().Open(ctx, guardedWidgetBinding(target.Target, "w1"), viewdata.Reader{})
			stale <- err
		}()
		<-park.reached
		catalog.setSensitive(true)
		catalog.observe(t, ctrl)
		catalog.setSensitive(false)
		catalog.observe(t, ctrl)
		close(park.release)
		err := <-stale
		require.Error(t, err)
		require.Contains(t, err.Error(), scopeCodeResetRequired)
		synctest.Wait()
		noOpens(t, provider, "a guarded read prepared while the type was plain before")
	})
}

// parkSession holds the first call the host asks of the authorizer for the widget w1 as a principal that is not the reader's (the session's own), until release.
type parkSession struct {
	mu      sync.Mutex
	reader  string
	armed   bool
	reached chan struct{}
	release chan struct{}
}

func newParkSession(reader string) *parkSession {
	return &parkSession{reader: reader, reached: make(chan struct{}), release: make(chan struct{})}
}

func (p *parkSession) arm() {
	p.mu.Lock()
	p.armed = true
	p.mu.Unlock()
}

func (p *parkSession) authorize(principal invocation.Principal, _ string, at invocation.Target) error {
	p.mu.Lock()
	park := p.armed && principal.Owner() != p.reader && at.Object == "w1"
	if park {
		p.armed = false
	}
	p.mu.Unlock()
	if park {
		close(p.reached)
		<-p.release
	}
	return nil
}

// A view of a fenced point read is given nothing, not even the rows it held, while its retirement waits.
func TestAFencedPointReadDeliversNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, events, provider, target, _ := pointWidgetsCatalogFixture(t, true)
		_, ctx := windowScope(t, ctrl)
		opened := openBinding(ctx, t, ctrl, pointWidgetBinding(target.Target, "w1"))
		readPoint(t, provider)
		synctest.Wait()
		require.Equal(t, []string{"w1"}, viewRows(t, events, opened))
		told := len(events.EventsWithKey(opened.ViewID))

		commitObjectReads(ctrl, objectRead{})
		require.NoError(t, ctrl.ViewArm().Sync(ctx, opened.ViewID))
		synctest.Wait()
		for _, emitted := range events.EventsWithKey(opened.ViewID)[told:] {
			event := requireSourceViewEvent(t, emitted)
			require.Empty(t, event.Records, "a fenced session gives its view no row")
			require.Empty(t, event.Upserts)
		}
	})
}

// The last check before a point read asks its plugin is made after its readers and its principal are asked: a commit that lands while the host answers fences the
// open.
func TestAFencedPointReadOpensNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _, provider, target, _ := pointWidgetsCatalogFixture(t, true)
		reader, ctx := windowScope(t, ctrl)
		park := newParkSession(reader.Principal().Owner())
		ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(park.authorize))
		opened := openBinding(ctx, t, ctrl, pointWidgetBinding(target.Target, "w1"))
		readPoint(t, provider)
		synctest.Wait()

		park.arm()
		refreshed := make(chan error, 1)
		go func() { refreshed <- ctrl.ViewArm().Refresh(ctx, opened.ViewID) }()
		<-park.reached
		commitObjectReads(ctrl, objectRead{})
		close(park.release)
		require.NoError(t, <-refreshed, "the refresh is accepted; what it opens is fenced")
		synctest.Wait()
		noOpens(t, provider, "an open fenced while the host answered")
	})
}

// A frame of a fenced point read applies nothing: the check is made where the frame is committed, under the same fence as the plugin's generation.
func TestAFencedPointReadAppliesNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, events, provider, target, _ := pointWidgetsCatalogFixture(t, true)
		_, ctx := windowScope(t, ctrl)
		opened := openBinding(ctx, t, ctrl, pointWidgetBinding(target.Target, "w1"))
		open := readPoint(t, provider)
		synctest.Wait()

		commitObjectReads(ctrl, objectRead{})
		upserted(open, pointWidgetObservations(open.request.Target, "during", "w1")[0])
		synctest.Wait()
		require.False(t, toldValue(t, events, opened, "during"))
		require.Equal(t, viewdata.PhaseFailed, lastState(t, events, opened).Phase)
	})
}

// An object read prepared before a catalog that changed how its type reads registers nothing, even when a later catalog changed the type back before it registered:
// it neither opens a session of its own nor joins one, and a reader that opens the record afterwards reads a session of the current catalog.
func TestAnObjectReadPreparedBeforeACatalogChangeRegistersNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, events, provider, target, catalog := pointWidgetsCatalogFixture(t, true)
		reader, ctx := windowScope(t, ctrl)
		park := newParkSession(reader.Principal().Owner())
		ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(park.authorize))
		binding := pointWidgetBinding(target.Target, "w1")

		park.arm()
		stale := make(chan error, 1)
		go func() {
			_, err := ctrl.ViewArm().Open(ctx, binding, viewdata.Reader{})
			stale <- err
		}()
		<-park.reached
		catalog.declare(t, ctrl, false)
		catalog.declare(t, ctrl, true)
		close(park.release)
		err := <-stale
		require.Error(t, err, "the read prepared before the change registers nothing")
		require.Contains(t, err.Error(), scopeCodeResetRequired)
		synctest.Wait()
		noOpens(t, provider, "an object read prepared before the change")

		fresh := openBinding(ctx, t, ctrl, binding)
		readPoint(t, provider)
		synctest.Wait()
		require.Equal(t, viewdata.PhaseReady, lastState(t, events, fresh).Phase)
	})
}

// What the host keeps of how types read is bounded by the catalog: types that left it are forgotten, however many came and went.
func TestObjectReadsKeepOnlyTheCatalogsTypes(t *testing.T) {
	var state catalogBindingState
	for i := range 1000 {
		state.observeObjectReads(map[string]objectRead{fmt.Sprintf("acme::Widget%d", i): {selectsID: i%2 == 0}, pointWidgetType: {selectsID: i%3 == 0}})
	}
	require.LessOrEqual(t, len(state.objectChangedAt), 2)
	require.Len(t, state.objectTypes, 2)
	require.False(t, state.objectReadCurrent("acme::Widget0", state.objectCounts(), false), "a type that left the catalog is fenced")
}
