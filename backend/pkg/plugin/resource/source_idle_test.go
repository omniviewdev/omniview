package resource

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// What the host keeps of a session with no reader (source_idle.go), and its limits on views, as a reader sees them: through the calls that open and close views.

// keepNoneIdle closes every session that has no reader, as the host does when it needs their memory, and keeps none from then on.
func keepNoneIdle(ctrl *controller) {
	sc := ctrl.sources
	sc.mu.Lock()
	sc.maxIdle = 0
	closing := sc.trimIdleLocked()
	sc.mu.Unlock()
	sc.closeSessions(closing)
}

// idleSession opens a view that follows its source, gives the session its snapshot, and closes the view: the session now holds its rows and no reader.
func idleSession(t *testing.T, ctrl *controller, provider *scriptedSourceProvider, target ResolvedTarget) scriptedSourceOpen {
	t.Helper()
	view := sourceTestOpen(t, ctrl, target)
	open := sourceNextOpen(t, provider)
	snapshot(open, "pod-1")
	synctest.Wait()
	require.NoError(t, ctrl.closeView(testInvocationContext(), "p1", view.ViewID))
	synctest.Wait()
	return open
}

func TestASessionThatFollowsItsSourceIsJoinedWarmByAReaderThatReturns(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, events, provider, target := sourceTestFixture(t)
		open := idleSession(t, ctrl, provider, target)
		time.Sleep(24 * time.Hour)
		synctest.Wait()
		require.False(t, streamClosed(open), "the session stays for a reader that returns, however late, while the host has the memory")

		returned := sourceTestOpen(t, ctrl, target)
		synctest.Wait()
		require.Empty(t, provider.opens, "the reader that returned joined the session: the host asked its plugin for no new watch")
		require.Equal(t, 1, sourceViewEventCount(events, returned.ViewID, "snapshotEnd"), "and was given the rows that the session held")
		keepNoneIdle(ctrl)
		synctest.Wait()
		require.False(t, streamClosed(open), "a session that is read is not closed for its memory")

		require.NoError(t, ctrl.closeView(testInvocationContext(), "p1", returned.ViewID))
		synctest.Wait()
		require.True(t, streamClosed(open), "and with no memory to keep it in, it closes with its last reader")
		require.Empty(t, ctrl.sources.sessions)
	})
}

// heavyRow is a row that weighs size and a little more.
func heavyRow(target resourcev2.ReadTarget, id string, size int) resourcev2.SourceObservation {
	record := sourceTestRecord(target, id, "")
	record.Body.Map = map[string]resourcev2.Value{"filler": {Kind: "string", String: strings.Repeat("x", size)}}
	return resourcev2.SourceObservation{Record: resourcev2.CompactSourceRecord(record)}
}

// openedList opens a list of a type, gives it a snapshot of one row of the size, and answers its view and its upstream.
func openedList(ctx context.Context, t *testing.T, rig *audienceRig, typ string, size int) (viewdata.Opened, scriptedSourceOpen) {
	t.Helper()
	target := admittedReadTarget(t, rig.ctrl, "p1", "conn-1", typ)
	opened, err := rig.ctrl.ViewArm().Open(ctx, resourcesBindingOf(target), viewdata.Reader{})
	require.NoError(t, err)
	synctest.Wait()
	opens, _ := rig.provider.drain()
	require.Len(t, opens, 1)
	sourceSend(opens[0].stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{heavyRow(opens[0].request.Target, "row", size)}}})
	sourceSend(opens[0].stream, sourceBoundary(resourcev2.EnumerationExhausted))
	synctest.Wait()
	return opened, opens[0]
}

func TestTheIdleSessionThatWasLeftLongestAgoClosesWhenTheHostNeedsTheMemory(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, manyTypes(4))
		_, ctx := rig.window(t)
		const rows = 512 << 10
		views, upstreams := make([]viewdata.Opened, 4), make([]scriptedSourceOpen, 4)
		for i := range views {
			views[i], upstreams[i] = openedList(ctx, t, rig, typeNumber(i), rows)
		}
		held := rig.sessionOf(views[0]).idleBytes()
		rig.ctrl.sources.maxIdle = 2*held + rows/2 // room for two of them
		closed := func() []bool {
			synctest.Wait()
			answer := make([]bool, len(upstreams))
			for i, upstream := range upstreams {
				answer[i] = streamClosed(upstream)
			}
			return answer
		}
		for _, i := range []int{1, 0} {
			require.NoError(t, rig.ctrl.ViewArm().Close(ctx, views[i].ViewID))
		}
		require.Equal(t, []bool{false, false, false, false}, closed())
		require.NoError(t, rig.ctrl.ViewArm().Close(ctx, views[2].ViewID))
		require.Equal(t, []bool{false, true, false, false}, closed(), "the first that lost its reader goes first, whichever was opened first, and one that is read is not counted")

		// An idle list follows its source, so it can outgrow the memory with nobody leaving.
		upserted(upstreams[2], heavyRow(upstreams[2].request.Target, "another", rows))
		require.Equal(t, []bool{true, true, false, false}, closed())
	})
}

func TestAnIdleSessionThatFailsIsLetGo(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _, provider, target := sourceTestFixture(t)
		open := idleSession(t, ctrl, provider, target)
		sourceSend(open.stream, resourcev2.SourceFrame{Failed: &resourcev2.SourceFailure{Code: "FORBIDDEN", Message: "private"}})
		synctest.Wait()
		ctrl.sources.mu.Lock()
		defer ctrl.sources.mu.Unlock()
		require.Empty(t, ctrl.sources.sessions, "it has nothing to give a reader that returns")
	})
}

// The graph follows many types for as long as a connection is open, and a person opens one list after another. Neither is refused for the other.
func TestASessionThatFailedBeforeItsReaderLeftClosesWithIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _, provider, target := sourceTestFixture(t)
		view := sourceTestOpen(t, ctrl, target)
		open := sourceNextOpen(t, provider)
		snapshot(open, "pod-1")
		sourceSend(open.stream, resourcev2.SourceFrame{Failed: &resourcev2.SourceFailure{Code: "PROVIDER_ERROR", Message: "private"}})
		synctest.Wait()
		require.NoError(t, ctrl.closeView(testInvocationContext(), "p1", view.ViewID))
		synctest.Wait()
		ctrl.sources.mu.Lock()
		defer ctrl.sources.mu.Unlock()
		require.Empty(t, ctrl.sources.sessions)
	})
}

// A read of one object is shared by the windows of its audience, as a list is: a window that closes takes nothing from the next one.
func TestAnObjectSessionOutlivesTheWindowThatOpenedIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _, provider, target, _ := pointWidgetsCatalogFixture(t, true)
		scope, ctx := windowScope(t, ctrl)
		openBinding(ctx, t, ctrl, pointWidgetBinding(target.Target, "w1"))
		open := readPoint(t, provider)
		synctest.Wait()
		ctrl.RetireSourceOwner(scope.Principal().Owner())
		synctest.Wait()
		require.False(t, streamClosed(open))
		_, next := windowScope(t, ctrl)
		opened := openBinding(next, t, ctrl, pointWidgetBinding(target.Target, "w1"))
		noOpens(t, provider, "the next window")
		require.NoError(t, ctrl.ViewArm().Sync(next, opened.ViewID))
		synctest.Wait()
	})
}

func TestAListIsNeverRefusedForWhatTheGraphFollows(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const followed, lists = 48, 40
		rig := newAudienceRig(t, manyTypes(followed+lists))
		_, ctx := rig.window(t)
		for i := range followed {
			target := admittedReadTarget(t, rig.ctrl, "p1", "conn-1", typeNumber(i))
			host, err := rig.ctrl.admit(invocation.HostContext(t.Context()), sourceOpenOperation, readTarget("p1", target.Target))
			require.NoError(t, err)
			interest, err := rig.ctrl.sources.acquire(host, "p1", target.Target, "required")
			require.NoError(t, err)
			t.Cleanup(func() { rig.ctrl.sources.releaseInterest(interest) })
		}
		rig.ctrl.sources.mu.Lock()
		for i := len(rig.ctrl.sources.interests); i < maxSourceViews; i++ {
			id := strconv.Itoa(i)
			rig.ctrl.sources.interests[id] = &sourceInterest{id: id, background: true}
		}
		rig.ctrl.sources.mu.Unlock()
		synctest.Wait()
		rig.provider.drain()
		for i := range lists {
			opened, _ := openedList(ctx, t, rig, typeNumber(followed+i), 0)
			require.NoError(t, rig.ctrl.ViewArm().Close(ctx, opened.ViewID))
		}
		rig.ctrl.sources.mu.Lock()
		defer rig.ctrl.sources.mu.Unlock()
		for id, interest := range rig.ctrl.sources.interests {
			if interest.session == nil {
				delete(rig.ctrl.sources.interests, id)
			}
		}
	})
}

// manyTypes is a catalog of n types that follow their source.
func manyTypes(n int) func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
	return func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		catalog := canonicalTestCatalog("p1", "native::Pod")
		for i := range n {
			catalog.Types = append(catalog.Types, canonicalTestCatalog("p1", typeNumber(i)).Types...)
		}
		for i := range catalog.Types {
			catalog.Types[i].Capabilities = append(catalog.Types[i].Capabilities, resourcev2.Capability{Operation: resourcev2.OperationSourceUpdates, Scope: resourcev2.QueryScope{}, Guarantee: resourcev2.ContinuityBestEffort})
		}
		return catalog, nil
	}
}

func typeNumber(i int) string { return "native::T" + strconv.Itoa(i) }

func TestASessionThatReadsOnceOrHoldsNoSnapshotClosesWithItsLastReader(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _, provider, target := sourceTestFixture(t)
		ctx := testInvocationContext()

		once, err := ctrl.openView(ctx, "p1", HostSourceViewRequest{TargetID: target.TargetID, Target: target.Target, Updates: "none"})
		require.NoError(t, err)
		finite := sourceNextOpen(t, provider)
		snapshot(finite, "pod-1")
		synctest.Wait()
		require.NoError(t, ctrl.closeView(ctx, "p1", once.ViewID))
		synctest.Wait()
		require.True(t, streamClosed(finite), "a session that reads once has no rows worth keeping for a reader that returns")

		opening := sourceTestOpen(t, ctrl, target)
		unfinished := sourceNextOpen(t, provider)
		require.NoError(t, ctrl.closeView(ctx, "p1", opening.ViewID))
		synctest.Wait()
		require.True(t, streamClosed(unfinished), "so does one that has no snapshot to give")
	})
}

func TestSourceBindingRecoveryRetiresAnIdleSession(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _, provider, target := sourceTestFixture(t)
		view := sourceTestOpen(t, ctrl, target)
		open := sourceNextOpen(t, provider)
		snapshot(open, "old")
		synctest.Wait()

		// Recovery collected this candidate while it still had a reader.
		candidate := retryTestSession(ctrl, view.ViewID)
		generation, connection := candidate.pluginGeneration, target.Target.Route.Connection
		ctrl.pluginsMu.Lock()
		if generation.sourceEpoch == nil {
			generation.sourceEpoch = make(map[string]uint64)
		}
		generation.sourceEpoch[connection]++
		epoch := generation.sourceEpoch[connection]
		ctrl.pluginsMu.Unlock()
		require.NoError(t, ctrl.closeView(testInvocationContext(), "p1", view.ViewID))
		synctest.Wait()
		require.False(t, streamClosed(open))

		ctrl.sources.recoverBindingSession(candidate, generation, epoch)
		synctest.Wait()
		require.True(t, streamClosed(open), "recovery must not keep the stale session")
		reopened := sourceTestOpen(t, ctrl, target)
		require.NotEqual(t, open.stream, sourceNextOpen(t, provider).stream)
		require.NoError(t, ctrl.closeView(testInvocationContext(), "p1", reopened.ViewID))
	})
}

func TestAConnectionThatStopsTakesItsIdleSessionsWithIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _, provider, target := sourceTestFixture(t)
		open := idleSession(t, ctrl, provider, target)
		require.False(t, streamClosed(open))

		_, err := ctrl.StopConnection(testInvocationContext(), "p1", target.Target.Route.Connection)
		require.NoError(t, err)
		synctest.Wait()
		require.True(t, streamClosed(open), "a connection that stops leaves no reader to keep its session for")
		ctrl.sources.mu.Lock()
		require.Empty(t, ctrl.sources.sessions)
		ctrl.sources.mu.Unlock()
	})
}

func TestAReaderThatIsRevokedWhileASessionIsIdleIsRefusedAndTheSessionStaysForTheOthers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, events := newTestControllerWithEmitter(t)
		provider := newRequesterProvider("p1")
		registerMockPlugin(ctrl, "p1", provider)
		target := admittedReadTarget(t, ctrl, "p1", "conn-1", "native::Pod")
		request := HostSourceViewRequest{TargetID: target.TargetID, Target: target.Target, Updates: "ifSupported"}
		holder, revoked := invocation.NewScope(invocation.KindWindow), invocation.NewScope(invocation.KindWindow)
		hidden := map[string]string{}
		ctrl.boundary = invocation.NewBoundary(deliveryRules(hidden))
		holderCtx, revokedCtx := holder.Context(t.Context()), revoked.Context(t.Context())

		view, err := ctrl.openView(holderCtx, "p1", request)
		require.NoError(t, err)
		synctest.Wait()
		opens, _ := provider.drain()
		require.Len(t, opens, 1)
		snapshot(opens[0], "pod-1")
		synctest.Wait()
		require.NoError(t, ctrl.closeView(holderCtx, "p1", view.ViewID))
		synctest.Wait()
		require.False(t, streamClosed(opens[0]), "the session stays with the rows it holds")

		hidden[revoked.Principal().Owner()] = "conn-1"
		_, err = ctrl.openView(revokedCtx, "p1", request)
		require.Error(t, err, "a reader that lost the connection while the session was idle is not given its rows: the host asks about it, as it asks about a reader of a session that is read")
		synctest.Wait()
		require.False(t, streamClosed(opens[0]), "a reader that is refused takes nothing from the session, and does not close it")

		returned, err := ctrl.openView(holderCtx, "p1", request)
		require.NoError(t, err)
		require.NoError(t, ctrl.syncView(holderCtx, "p1", returned.ViewID))
		synctest.Wait()
		fresh, _ := provider.drain()
		require.Empty(t, fresh, "a reader that is still admitted joins the session")
		require.Equal(t, []string{"pod-1"}, rowIDs(t, events, returned.ViewID))
		require.NoError(t, ctrl.closeView(holderCtx, "p1", returned.ViewID))
	})
}

// A reader that joins a session while the session is still taking its snapshot is given the snapshot whole and never a tail of it: it is told the rows so far, and what comes after them until
// the end, as rows of a snapshot and not as changes to rows it was not given.
func TestAReaderThatJoinsASessionMidSnapshotIsGivenTheWholeSnapshotAndNeverATail(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, events, provider, target := sourceTestFixture(t)
		ctx := testInvocationContext()
		first := sourceTestOpen(t, ctrl, target)
		open := sourceNextOpen(t, provider)
		sourceSend(open.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: observationsOf(open.request.Target, "pod-1")}})
		synctest.Wait()

		joined := sourceTestOpen(t, ctrl, target)
		synctest.Wait()
		require.Empty(t, provider.opens, "the late reader joined the session that is taking its snapshot")
		require.Equal(t, []string{"pod-1"}, rowIDs(t, events, joined.ViewID), "it is told the rows so far, as rows of a snapshot that is still read")

		sourceSend(open.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: observationsOf(open.request.Target, "pod-2")}})
		sourceSend(open.stream, sourceBoundary(resourcev2.EnumerationExhausted))
		synctest.Wait()
		require.Equal(t, []string{"pod-1", "pod-2"}, rowIDs(t, events, joined.ViewID), "and then it is given every row")
		ended := false
		for _, emitted := range events.EventsWithKey(joined.ViewID) {
			event := requireSourceViewEvent(t, emitted)
			require.NotEqual(t, "changes", event.Kind, "rows it was not given are not changed")
			if event.Kind == "snapshot" {
				require.False(t, ended, "the rows come before the end of the snapshot")
			}
			ended = ended || event.Kind == "snapshotEnd"
		}
		require.True(t, ended)

		require.NoError(t, ctrl.closeView(ctx, "p1", first.ViewID))
		require.NoError(t, ctrl.closeView(ctx, "p1", joined.ViewID))
	})
}

func TestSourceCancellationAfterPublicationReturnsWindowSlot(t *testing.T) {
	ctrl, _, _, target := sourceTestFixture(t)
	window := invocation.NewScope(invocation.KindWindow)
	owner := window.Principal().Owner()
	t.Cleanup(func() { ctrl.RetireSourceOwner(owner) })
	ctx := window.Context(t.Context())
	sc := ctrl.sources
	for range viewdata.MaxWindowViews - 1 {
		require.NoError(t, sc.delivery.TakeView(owner))
	}
	request := HostSourceViewRequest{TargetID: target.TargetID, Target: target.Target, Updates: "ifSupported"}
	opened, err := ctrl.openView(ctx, "p1", request)
	require.NoError(t, err)
	call, cancel := context.WithCancel(ctx)
	cancel()
	lost, err := sc.finishOpen(call, opened)
	require.Error(t, err)
	require.Empty(t, lost.ViewID)
	sc.mu.Lock()
	views, interests := len(sc.views), len(sc.interests)
	sc.mu.Unlock()
	require.Zero(t, views)
	require.Zero(t, interests)
	_, err = ctrl.openView(ctx, "p1", request)
	require.NoError(t, err, "the next open can use the returned slot")
}

func TestTenReloadsOfAWindowLeaveItsViewsAsAtTheStartAndThoseOfAnotherWindowAlone(t *testing.T) {
	ctrl, _, _, target := sourceTestFixture(t)
	request := HostSourceViewRequest{TargetID: target.TargetID, Target: target.Target, Updates: "ifSupported"}
	window, other := invocation.NewScope(invocation.KindWindow), invocation.NewScope(invocation.KindWindow)
	t.Cleanup(func() {
		ctrl.RetireSourceOwner(window.Principal().Owner())
		ctrl.RetireSourceOwner(other.Principal().Owner())
	})
	page := func(scope *invocation.Scope) []string {
		var ids []string
		for range 6 {
			opened, err := ctrl.openView(scope.Context(t.Context()), "p1", request)
			require.NoError(t, err)
			ids = append(ids, opened.ViewID)
		}
		return ids
	}
	held := func() (int, int) {
		ctrl.sources.mu.Lock()
		defer ctrl.sources.mu.Unlock()
		return len(ctrl.sources.views), len(ctrl.sources.interests)
	}
	kept, last := page(other), page(window)
	views, interests := held()
	require.Equal(t, 12, views)

	for range 10 {
		ctrl.EndSourcePage(window.Principal().Owner())
		last = page(window)
	}

	viewsNow, _ := held()
	require.Equal(t, views, viewsNow)
	require.Eventually(t, func() bool { _, now := held(); return now == interests }, 10*time.Second, time.Millisecond, "what held them goes after the answer")
	for _, id := range append(kept, last...) {
		require.Contains(t, ctrl.sources.views, id, "a view of a living page")
	}
	// The window could be loaded again for ever: every place that a page took is given back.
	ctrl.EndSourcePage(window.Principal().Owner())
	for range viewdata.MaxWindowViews {
		require.NoError(t, ctrl.sources.delivery.TakeView(window.Principal().Owner()))
	}
	require.Error(t, ctrl.sources.delivery.TakeView(window.Principal().Owner()))
}

func TestAWindowHoldsAtMostTwoHundredAndFiftySixViewsAndAnotherWindowIsNotRefusedForIt(t *testing.T) {
	ctrl, _, _, target := sourceTestFixture(t)
	request := HostSourceViewRequest{TargetID: target.TargetID, Target: target.Target, Updates: "ifSupported"}
	window := invocation.NewScope(invocation.KindWindow)
	other := invocation.NewScope(invocation.KindWindow)
	t.Cleanup(func() {
		ctrl.RetireSourceOwner(window.Principal().Owner())
		ctrl.RetireSourceOwner(other.Principal().Owner())
	})
	ctx := window.Context(context.Background())
	for range viewdata.MaxWindowViews {
		_, err := ctrl.openView(ctx, "p1", request)
		require.NoError(t, err)
	}
	_, err := ctrl.openView(ctx, "p1", request)
	require.Equal(t, "RESOURCE_LIMIT", resourcev2.ErrorCode(err))

	_, err = ctrl.openView(other.Context(context.Background()), "p1", request)
	require.NoError(t, err, "the limit is the window's own")
}

// openedOne opens the one widget by the object that the binding names, and by a list whose scope names its ID.
func openedOne(ctx context.Context, t *testing.T, ctrl *controller, target ResolvedTarget, byScope bool, id string) viewdata.Opened {
	t.Helper()
	if !byScope {
		return openBinding(ctx, t, ctrl, pointWidgetBinding(target.Target, id))
	}
	narrow := target
	narrow.Target.Scope = pointWidgetScope(id)
	return openBinding(ctx, t, ctrl, resourcesBindingOf(narrow))
}

func TestAnIdleSessionOfOneObjectClosesAfterItsLifetimeAndAListDoesNot(t *testing.T) {
	for name, byScope := range map[string]bool{"object": false, "list of one ID": true} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctrl, _, provider, target, _ := pointWidgetsCatalogFixture(t, true)
				_, ctx := windowScope(t, ctrl)
				read := func(id string) scriptedSourceOpen {
					open := sourceNextOpen(t, provider)
					sourceSend(open.stream, resourcev2.SourceFrame{Begin: &resourcev2.SourceBegin{Mode: open.request.Mode, Point: open.request.Point != nil}})
					sourceSend(open.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: pointWidgetObservations(open.request.Target, "first", id)}})
					sourceSend(open.stream, sourceBoundary(resourcev2.EnumerationExhausted))
					synctest.Wait()
					return open
				}
				leave := func(view viewdata.Opened) {
					require.NoError(t, ctrl.ViewArm().Close(ctx, view.ViewID))
					synctest.Wait()
				}
				view := openedOne(ctx, t, ctrl, target, byScope, "w1")
				one := read("w1")
				leave(view)

				time.Sleep(idleObjectLifetime - time.Second)
				returned := openedOne(ctx, t, ctrl, target, byScope, "w1")
				noOpens(t, provider, "a page that returns in time")
				time.Sleep(2 * idleObjectLifetime)
				synctest.Wait()
				require.False(t, streamClosed(one), "a session that is read is never closed for its age")

				leave(returned)
				time.Sleep(idleObjectLifetime - time.Second)
				synctest.Wait()
				require.False(t, streamClosed(one), "each time that its last reader leaves, its lifetime begins again")
				time.Sleep(time.Second)
				synctest.Wait()
				require.True(t, streamClosed(one))

				list := openBinding(ctx, t, ctrl, resourcesBindingOf(target))
				all := read("w2")
				leave(list)
				time.Sleep(24 * time.Hour)
				synctest.Wait()
				require.False(t, streamClosed(all), "a list stays warm for as long as the host has the memory")
				openBinding(ctx, t, ctrl, resourcesBindingOf(target))
				noOpens(t, provider, "the list, a day later")
			})
		})
	}
}

func TestAnIdleSessionOfOneObjectLeavesNoTimerBehind(t *testing.T) {
	ctrl, _, provider, target, _ := pointWidgetsCatalogFixture(t, true)
	clock := new(lingerClock)
	ctrl.sources.runAfterFunc = clock.afterFunc
	_, ctx := windowScope(t, ctrl)
	view := openBinding(ctx, t, ctrl, pointWidgetBinding(target.Target, "w1"))
	readPoint(t, provider)
	s := viewOf(ctrl, view.ViewID).session
	require.Eventually(t, s.warm.Load, 5*time.Second, time.Millisecond)
	require.NoError(t, ctrl.ViewArm().Close(ctx, view.ViewID))
	require.Equal(t, 1, clock.held())
	returned := openBinding(ctx, t, ctrl, pointWidgetBinding(target.Target, "w1"))
	require.Zero(t, clock.held(), "a reader that returns ends the wait")
	require.NoError(t, ctrl.ViewArm().Close(ctx, returned.ViewID))
	require.Equal(t, 1, clock.held())

	ctrl.sources.closeIdle("p1", "conn-1")
	require.Zero(t, clock.held(), "so does the end of the connection")
}

// A timer that fired while a reader joined and left again is late: the session waits anew, and only the new wait ends it.
func TestALateIdleTimerDoesNotEndTheWaitThatFollowedIt(t *testing.T) {
	ctrl, _, provider, target, _ := pointWidgetsCatalogFixture(t, true)
	var ends []func()
	ctrl.sources.runAfterFunc = func(wait time.Duration, end func()) func() bool {
		if wait == idleObjectLifetime {
			ends = append(ends, end)
		}
		return func() bool { return false } // Too late to stop it.
	}
	_, ctx := windowScope(t, ctrl)
	view := openBinding(ctx, t, ctrl, pointWidgetBinding(target.Target, "w1"))
	open := readPoint(t, provider)
	require.Eventually(t, viewOf(ctrl, view.ViewID).session.warm.Load, 5*time.Second, time.Millisecond)
	require.NoError(t, ctrl.ViewArm().Close(ctx, view.ViewID))
	returned := openBinding(ctx, t, ctrl, pointWidgetBinding(target.Target, "w1"))
	ends[0]()
	require.False(t, streamClosed(open), "a session that is read")
	require.NoError(t, ctrl.ViewArm().Close(ctx, returned.ViewID))
	require.Len(t, ends, 2)
	ends[0]()
	require.False(t, streamClosed(open), "a session that waits anew")
	ends[1]()
	require.True(t, streamClosed(open))
}
