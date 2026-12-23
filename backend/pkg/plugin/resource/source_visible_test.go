package resource

import (
	"maps"
	"slices"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The hidden pause of a view of a source session (viewdata.HiddenPause, visibleView): a panel that stays hidden for the pause has its view closed, and a session whose readers all went
// lingers and closes by its own clock. Every test runs on the clock of a synctest bubble, which is moved by sleeping, and none waits on the machine's.

// rowsHeldBy are the rows that a view holds, as its events say them in order: a reset forgets what came before it.
func rowsHeldBy(t *testing.T, events *recordingEmitter, id string) []string {
	t.Helper()
	held := map[string]bool{}
	for _, emitted := range events.EventsWithKey(id) {
		event := requireSourceViewEvent(t, emitted)
		switch event.Kind {
		case viewdata.KindReset:
			clear(held)
		case "snapshot":
			for _, record := range event.Records {
				held[record.Record.Reference.Address.ID] = true
			}
		case viewdata.KindChanges:
			for _, record := range event.Upserts {
				held[record.Record.Reference.Address.ID] = true
			}
		}
	}
	return slices.Sorted(maps.Keys(held))
}

// hiddenRig is a list that a window reads through the binding arm, with its upstream's first snapshot told.
type hiddenRig struct {
	ctrl     *controller
	events   *recordingEmitter
	provider *scriptedSourceProvider
	target   ResolvedTarget
	arm      *ViewArm
}

func newHiddenRig(t *testing.T) *hiddenRig {
	t.Helper()
	ctrl, events, provider, target := sourceTestFixture(t)
	return &hiddenRig{ctrl: ctrl, events: events, provider: provider, target: target, arm: ctrl.ViewArm()}
}

// changed tells the upstream that a row changed, and waits for the host to be done with it.
func changed(open scriptedSourceOpen, id string) {
	upserted(open, observationsOf(open.request.Target, id)[0])
	synctest.Wait()
}

func TestAPanelHiddenForThePauseHasItsViewClosedAndIsToldNothingMore(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newHiddenRig(t)
		_, ctx := windowScope(t, r.ctrl)
		opened, err := r.arm.Open(ctx, resourcesBindingOf(r.target), viewdata.Reader{})
		require.NoError(t, err)
		require.NoError(t, r.arm.Sync(ctx, opened.ViewID))
		open := sourceNextOpen(t, r.provider)
		snapshot(open, "pod-1")
		synctest.Wait()
		require.Equal(t, 1, sourceViewEventCount(r.events, opened.ViewID, "snapshotEnd"))

		require.NoError(t, r.arm.Visible(ctx, opened.ViewID, false))
		time.Sleep(viewdata.HiddenPause - time.Nanosecond)
		changed(open, "pod-2")
		require.Equal(t, 1, sourceViewEventCount(r.events, opened.ViewID, viewdata.KindChanges), "a panel that has been hidden for less than the pause is told what changes")
		require.NotNil(t, viewOf(r.ctrl, opened.ViewID))

		time.Sleep(time.Nanosecond)
		synctest.Wait()
		require.Nil(t, viewOf(r.ctrl, opened.ViewID), "when the pause ends the host closes the view")
		require.Zero(t, sourceViewEventCount(r.events, opened.ViewID, viewdata.KindReset), "and tells its reader nothing of it: a panel that is hidden is told nothing")
		told := len(r.events.EventsWithKey(opened.ViewID))
		changed(open, "pod-3")
		require.Len(t, r.events.EventsWithKey(opened.ViewID), told, "and tells its reader nothing more: no delta, and no word that it closed")

		for name, call := range map[string]func() error{
			"visible": func() error { return r.arm.Visible(ctx, opened.ViewID, true) },
			"sync":    func() error { return r.arm.Sync(ctx, opened.ViewID) },
			"refresh": func() error { return r.arm.Refresh(ctx, opened.ViewID) },
		} {
			require.Equal(t, "NOT_FOUND", resourcev2.ErrorCode(call()), "a view that is gone answers its reader's %s as any view that is gone does, which tells the reader to ask for a view again", name)
		}
		require.NoError(t, r.arm.Close(ctx, opened.ViewID), "and the reader's own close of it is no error, and closes nothing twice")
		r.ctrl.sources.mu.Lock()
		require.Empty(t, r.ctrl.sources.views)
		require.Empty(t, r.ctrl.sources.viewInterests)
		r.ctrl.sources.mu.Unlock()
	})
}

func TestAPanelThatIsShownAgainWithinThePauseKeepsItsViewAndIsToldWhatChanges(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newHiddenRig(t)
		_, ctx := windowScope(t, r.ctrl)
		opened, err := r.arm.Open(ctx, resourcesBindingOf(r.target), viewdata.Reader{})
		require.NoError(t, err)
		require.NoError(t, r.arm.Sync(ctx, opened.ViewID))
		open := sourceNextOpen(t, r.provider)
		snapshot(open, "pod-1")
		synctest.Wait()

		require.NoError(t, r.arm.Visible(ctx, opened.ViewID, false))
		time.Sleep(viewdata.HiddenPause - time.Nanosecond)
		require.NoError(t, r.arm.Visible(ctx, opened.ViewID, true))
		time.Sleep(10 * viewdata.HiddenPause)
		synctest.Wait()
		require.NotNil(t, viewOf(r.ctrl, opened.ViewID), "the pause that was ended by showing the panel closes nothing, however long the panel is shown after")
		changed(open, "pod-2")
		require.Equal(t, []string{"pod-1", "pod-2"}, rowsHeldBy(t, r.events, opened.ViewID))

		require.NoError(t, r.arm.Visible(ctx, opened.ViewID, false))
		time.Sleep(viewdata.HiddenPause)
		synctest.Wait()
		require.Nil(t, viewOf(r.ctrl, opened.ViewID), "and the next time the panel is hidden the pause runs from the start")
	})
}

func TestASessionWhoseReadersAreAllHiddenIsIdleAfterThePauseAndGoesWhenTheHostNeedsItsMemory(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newHiddenRig(t)
		_, ctx := windowScope(t, r.ctrl)
		opened, err := r.arm.Open(ctx, resourcesBindingOf(r.target), viewdata.Reader{})
		require.NoError(t, err)
		require.NoError(t, r.arm.Sync(ctx, opened.ViewID))
		open := sourceNextOpen(t, r.provider)
		snapshot(open, "pod-1")
		synctest.Wait()

		require.NoError(t, r.arm.Visible(ctx, opened.ViewID, false))
		time.Sleep(viewdata.HiddenPause - time.Nanosecond)
		synctest.Wait()
		require.NotNil(t, viewOf(r.ctrl, opened.ViewID))
		time.Sleep(time.Nanosecond)
		synctest.Wait()
		require.Nil(t, viewOf(r.ctrl, opened.ViewID))
		require.False(t, streamClosed(open), "the upstream is held for a reader that returns")
		keepNoneIdle(r.ctrl)
		synctest.Wait()
		require.True(t, streamClosed(open), "and a forgotten panel holds no memory that the host needs")
		r.ctrl.sources.mu.Lock()
		require.Empty(t, r.ctrl.sources.sessions)
		r.ctrl.sources.mu.Unlock()
	})
}

func TestAReaderThatIsShownAgainAfterThePauseOpensAViewAgainAndIsToldWhatTheSessionHoldsNow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newHiddenRig(t)
		_, ctx := windowScope(t, r.ctrl)
		opened, err := r.arm.Open(ctx, resourcesBindingOf(r.target), viewdata.Reader{})
		require.NoError(t, err)
		require.NoError(t, r.arm.Sync(ctx, opened.ViewID))
		open := sourceNextOpen(t, r.provider)
		snapshot(open, "pod-1")
		synctest.Wait()

		require.NoError(t, r.arm.Visible(ctx, opened.ViewID, false))
		time.Sleep(viewdata.HiddenPause)
		synctest.Wait()
		changed(open, "pod-2")
		require.Equal(t, []string{"pod-1"}, rowsHeldBy(t, r.events, opened.ViewID), "the panel that is hidden holds the rows that it held, and is told nothing of what changed after the pause")

		require.Equal(t, "NOT_FOUND", resourcev2.ErrorCode(r.arm.Visible(ctx, opened.ViewID, true)))
		again, err := r.arm.Open(ctx, resourcesBindingOf(r.target), viewdata.Reader{})
		require.NoError(t, err)
		require.NoError(t, r.arm.Sync(ctx, again.ViewID))
		synctest.Wait()
		require.Empty(t, r.provider.opens, "the reader joined the session that lingers: the host asked its plugin for no new watch")
		require.False(t, streamClosed(open))
		require.Equal(t, []string{"pod-1", "pod-2"}, rowsHeldBy(t, r.events, again.ViewID), "and it is told the rows that the session holds now, which the reader that was hidden missed")
		require.NotEqual(t, opened.ViewID, again.ViewID)
	})
}

func TestAReaderThatIsHiddenAcrossAResetOfItsUpstreamIsToldTheUpstreamsNewRowsWhenItOpensAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newHiddenRig(t)
		_, hiddenCtx := windowScope(t, r.ctrl)
		hidden, err := r.arm.Open(hiddenCtx, resourcesBindingOf(r.target), viewdata.Reader{})
		require.NoError(t, err)
		require.NoError(t, r.arm.Sync(hiddenCtx, hidden.ViewID))
		open := sourceNextOpen(t, r.provider)
		snapshot(open, "pod-1")
		synctest.Wait()
		_, shownCtx := windowScope(t, r.ctrl)
		shown, err := r.arm.Open(shownCtx, resourcesBindingOf(r.target), viewdata.Reader{})
		require.NoError(t, err)
		require.NoError(t, r.arm.Sync(shownCtx, shown.ViewID))
		synctest.Wait()

		require.NoError(t, r.arm.Visible(hiddenCtx, hidden.ViewID, false))
		time.Sleep(viewdata.HiddenPause)
		synctest.Wait()
		// The upstream is read again while one panel is hidden: the reader that is shown is told a reset and the new snapshot.
		resets := sourceViewEventCount(r.events, shown.ViewID, viewdata.KindReset)
		require.NoError(t, r.arm.Refresh(shownCtx, shown.ViewID))
		synctest.Wait()
		reread := sourceNextOpen(t, r.provider)
		snapshot(reread, "pod-1", "pod-9")
		synctest.Wait()
		require.Greater(t, sourceViewEventCount(r.events, shown.ViewID, viewdata.KindReset), resets, "the reader that is shown is told that the upstream was read again")
		require.Equal(t, []string{"pod-1", "pod-9"}, rowsHeldBy(t, r.events, shown.ViewID))
		require.Equal(t, []string{"pod-1"}, rowsHeldBy(t, r.events, hidden.ViewID), "the reader that was hidden is told nothing of it")

		require.Equal(t, "NOT_FOUND", resourcev2.ErrorCode(r.arm.Visible(hiddenCtx, hidden.ViewID, true)))
		again, err := r.arm.Open(hiddenCtx, resourcesBindingOf(r.target), viewdata.Reader{})
		require.NoError(t, err)
		require.NoError(t, r.arm.Sync(hiddenCtx, again.ViewID))
		synctest.Wait()
		require.Equal(t, []string{"pod-1", "pod-9"}, rowsHeldBy(t, r.events, again.ViewID), "and when its panel is shown it is told the snapshot of the upstream as it stands after the reset")
	})
}

func TestAHiddenReaderLeavesTheSessionToTheReadersThatAreShown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newHiddenRig(t)
		_, hiddenCtx := windowScope(t, r.ctrl)
		hidden, err := r.arm.Open(hiddenCtx, resourcesBindingOf(r.target), viewdata.Reader{})
		require.NoError(t, err)
		require.NoError(t, r.arm.Sync(hiddenCtx, hidden.ViewID))
		open := sourceNextOpen(t, r.provider)
		snapshot(open, "pod-1")
		synctest.Wait()
		_, shownCtx := windowScope(t, r.ctrl)
		shown, err := r.arm.Open(shownCtx, resourcesBindingOf(r.target), viewdata.Reader{})
		require.NoError(t, err)
		require.NoError(t, r.arm.Sync(shownCtx, shown.ViewID))
		synctest.Wait()

		require.NoError(t, r.arm.Visible(hiddenCtx, hidden.ViewID, false))
		time.Sleep(viewdata.HiddenPause)
		keepNoneIdle(r.ctrl)
		synctest.Wait()
		require.Nil(t, viewOf(r.ctrl, hidden.ViewID))
		require.NotNil(t, viewOf(r.ctrl, shown.ViewID), "the reader that is shown keeps its view")
		require.False(t, streamClosed(open), "and the session, which a reader still reads, is not closed by the one that left it")
		changed(open, "pod-2")
		require.Equal(t, []string{"pod-1", "pod-2"}, rowsHeldBy(t, r.events, shown.ViewID))
		require.Empty(t, r.provider.opens)
	})
}

func TestTheCloseOfAHiddenPanelGivesTheWindowItsPlaceBackOnceAndNeverTwice(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newHiddenRig(t)
		_, ctx := windowScope(t, r.ctrl)
		binding := resourcesBindingOf(r.target)
		first, err := r.arm.Open(ctx, binding, viewdata.Reader{})
		require.NoError(t, err)
		for range viewdata.MaxWindowViews - 1 {
			_, err = r.arm.Open(ctx, binding, viewdata.Reader{})
			require.NoError(t, err)
		}
		_, err = r.arm.Open(ctx, binding, viewdata.Reader{})
		require.Equal(t, "RESOURCE_LIMIT", resourcev2.ErrorCode(err), "the window holds as many views as it may")

		require.NoError(t, r.arm.Visible(ctx, first.ViewID, false))
		time.Sleep(viewdata.HiddenPause)
		synctest.Wait()
		require.NoError(t, r.arm.Close(ctx, first.ViewID), "the reader's own close of a view that the pause closed closes nothing twice")
		_, err = r.arm.Open(ctx, binding, viewdata.Reader{})
		require.NoError(t, err, "the place of the view that the pause closed is the window's again")
		_, err = r.arm.Open(ctx, binding, viewdata.Reader{})
		require.Equal(t, "RESOURCE_LIMIT", resourcev2.ErrorCode(err), "and it is given back once: a place given back twice would let the window hold more views than it may")
	})
}

func TestNoTimerIsHeldForAPanelThatIsShownAndAnyThatEndsWithItsViewIsStopped(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newHiddenRig(t)
		var armed, live atomic.Int32
		r.ctrl.sources.runAfterFunc = func(wait time.Duration, call func()) func() bool {
			armed.Add(1)
			live.Add(1)
			stop := viewdata.AfterFunc(wait, func() {
				live.Add(-1)
				call()
			})
			return func() bool {
				if stop() {
					live.Add(-1)
					return true
				}
				return false
			}
		}
		_, ctx := windowScope(t, r.ctrl)
		views := make([]viewdata.Opened, 0, 3)
		for range 3 {
			opened, err := r.arm.Open(ctx, resourcesBindingOf(r.target), viewdata.Reader{})
			require.NoError(t, err)
			require.NoError(t, r.arm.Sync(ctx, opened.ViewID))
			views = append(views, opened)
		}
		snapshot(sourceNextOpen(t, r.provider), "pod-1")
		synctest.Wait()
		time.Sleep(time.Hour)
		synctest.Wait()
		require.Zero(t, armed.Load(), "panels that are shown hold no timer, and an hour of nothing arms none")

		require.NoError(t, r.arm.Visible(ctx, views[0].ViewID, false))
		require.NoError(t, r.arm.Visible(ctx, views[0].ViewID, false))
		require.Equal(t, int32(1), live.Load(), "a panel that is hidden holds one timer, however often it says so")
		require.NoError(t, r.arm.Visible(ctx, views[0].ViewID, true))
		require.Zero(t, live.Load(), "the timer stops when the panel is shown")

		require.NoError(t, r.arm.Visible(ctx, views[1].ViewID, false))
		require.Equal(t, int32(1), live.Load())
		require.NoError(t, r.arm.Close(ctx, views[1].ViewID))
		require.Zero(t, live.Load(), "and when the reader closes the view of a hidden panel")

		require.NoError(t, r.arm.Visible(ctx, views[2].ViewID, false))
		require.Equal(t, int32(1), live.Load())
		r.ctrl.RetireSourceOwner(viewOwner(t, r.ctrl, views[2].ViewID))
		synctest.Wait()
		require.Zero(t, live.Load(), "and when its window goes")
	})
}

// viewOwner is the window that holds the view.
func viewOwner(t *testing.T, ctrl *controller, id string) string {
	t.Helper()
	view := viewOf(ctrl, id)
	require.NotNil(t, view)
	return view.owner
}
