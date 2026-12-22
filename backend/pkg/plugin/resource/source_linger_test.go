package resource

import (
	"context"
	"strconv"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The linger of a source session (source_linger.go) and the limits on sessions and views, as a reader sees them: through the calls that open and close views.

// lingeringSession opens a view that follows its source, gives the session its snapshot, and closes the view: the session now holds its rows and no reader.
func lingeringSession(t *testing.T, ctrl *controller, provider *scriptedSourceProvider, target ResolvedTarget) scriptedSourceOpen {
	t.Helper()
	view := sourceTestOpen(t, ctrl, target)
	open := sourceNextOpen(t, provider)
	snapshot(open, "pod-1")
	synctest.Wait()
	require.NoError(t, ctrl.closeView(testInvocationContext(), "p1", view.ViewID))
	synctest.Wait()
	return open
}

func TestASessionThatFollowsItsSourceLingersAndIsJoinedWarmByAReaderThatReturnsInTime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, events, provider, target := sourceTestFixture(t)
		open := lingeringSession(t, ctrl, provider, target)
		require.False(t, streamClosed(open), "the session stays for a reader that returns")

		time.Sleep(sourceSessionLinger - time.Second)
		returned := sourceTestOpen(t, ctrl, target)
		synctest.Wait()
		require.Empty(t, provider.opens, "the reader that returned joined the session: the host asked its plugin for no new watch")
		require.Equal(t, 1, sourceViewEventCount(events, returned.ViewID, "snapshotEnd"), "and was given the rows that the session held")

		time.Sleep(2 * sourceSessionLinger)
		synctest.Wait()
		require.False(t, streamClosed(open), "a session that has a reader again has no linger to run out")
		require.NoError(t, ctrl.closeView(testInvocationContext(), "p1", returned.ViewID))
		synctest.Wait()
		require.False(t, streamClosed(open), "and when its reader leaves it lingers for the whole time again")
		time.Sleep(sourceSessionLinger)
		synctest.Wait()
		require.True(t, streamClosed(open))
	})
}

func TestASessionClosesWhenItsLingerIsOverAndHoldsNothingAfterwards(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _, provider, target := sourceTestFixture(t)
		open := lingeringSession(t, ctrl, provider, target)

		time.Sleep(sourceSessionLinger - time.Nanosecond)
		synctest.Wait()
		require.False(t, streamClosed(open))
		time.Sleep(time.Nanosecond)
		synctest.Wait()
		require.True(t, streamClosed(open), "after 30 s with no reader, the host holds no watch for the list")
		ctrl.sources.mu.Lock()
		require.Empty(t, ctrl.sources.sessions)
		ctrl.sources.mu.Unlock()

		later := sourceTestOpen(t, ctrl, target)
		fresh := sourceNextOpen(t, provider)
		require.False(t, streamClosed(fresh), "a reader that comes later opens a session of its own")
		require.NoError(t, ctrl.closeView(testInvocationContext(), "p1", later.ViewID))
	})
}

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

func TestSourceBindingRecoveryRetiresNewLinger(t *testing.T) {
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
		require.True(t, streamClosed(open), "recovery must not leave the stale session lingering")
		reopened := sourceTestOpen(t, ctrl, target)
		require.NotEqual(t, open.stream, sourceNextOpen(t, provider).stream)
		require.NoError(t, ctrl.closeView(testInvocationContext(), "p1", reopened.ViewID))
	})
}

func TestAConnectionThatStopsTakesItsLingeringSessionsWithIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _, provider, target := sourceTestFixture(t)
		open := lingeringSession(t, ctrl, provider, target)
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

func TestAReaderThatIsRevokedWhileASessionLingersIsRefusedAndTheSessionStaysForTheOthers(t *testing.T) {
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
		require.False(t, streamClosed(opens[0]), "the session lingers with the rows it holds")

		hidden[revoked.Principal().Owner()] = "conn-1"
		_, err = ctrl.openView(revokedCtx, "p1", request)
		require.Error(t, err, "a reader that lost the connection while the session lingered is not given its rows: the host asks about it, as it asks about a reader of a session that is read")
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

// A reader that joins a session while the session is still taking its snapshot is given the snapshot whole, when it is whole, and never a tail of it: nothing of the rows is told to it
// before the end of the snapshot, and what is told then is every row, as a snapshot, and not as changes to rows it was not given.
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
		require.Empty(t, rowIDs(t, events, joined.ViewID), "it is given no row of a snapshot that is not whole")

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

func lingeringSessionOf(connection string, number int, lingerNumber uint64) *sourceSession {
	s := new(sourceSession)
	s.key, s.pluginID, s.target.Route.Connection = connection+"/"+strconv.Itoa(number), "p1", connection
	if lingerNumber != 0 {
		s.lingering = &sourceLinger{stop: make(chan struct{}), seq: lingerNumber}
	}
	return s
}

func TestAConnectionHoldsAtMostSixtyFourSessionsAndTheOneThatHasLingeredLongestMakesRoom(t *testing.T) {
	sc := newSourceCoordinator(&controller{})
	other := lingeringSessionOf("other", 0, 1)
	sc.sessions[other.key] = other
	var oldest *sourceSession
	for i := range maxSourceSessions {
		s := lingeringSessionOf("conn", i, uint64(i+10))
		if i == 7 {
			// The session that began to linger first is not the one that was opened first.
			s.lingering.seq = 2
			oldest = s
		}
		sc.sessions[s.key] = s
	}

	sc.mu.Lock()
	evicted, err := sc.makeRoomLocked("p1", "conn")
	sc.mu.Unlock()
	require.NoError(t, err)
	require.Len(t, evicted, 1)
	require.Same(t, oldest, evicted[0])
	require.NotContains(t, sc.sessions, oldest.key)
	require.Contains(t, sc.sessions, other.key, "the sessions of another connection are not counted, and are not taken")
	require.Len(t, sc.sessions, maxSourceSessions)

	sc.mu.Lock()
	room, err := sc.makeRoomLocked("p1", "conn")
	sc.mu.Unlock()
	require.NoError(t, err)
	require.Empty(t, room, "the connection has a place free now, and nothing is taken for the next session")
}

func TestAConnectionWhoseSessionsAreAllReadRefusesAnotherWithResourceLimit(t *testing.T) {
	sc := newSourceCoordinator(&controller{})
	for i := range maxSourceSessions {
		s := lingeringSessionOf("conn", i, 0)
		sc.sessions[s.key] = s
	}
	sc.mu.Lock()
	evicted, err := sc.makeRoomLocked("p1", "conn")
	sc.mu.Unlock()
	require.Nil(t, evicted)
	require.Equal(t, "RESOURCE_LIMIT", resourcev2.ErrorCode(err), "a session that is read is not closed for a reader that is not yet one")
	require.Len(t, sc.sessions, maxSourceSessions)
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
