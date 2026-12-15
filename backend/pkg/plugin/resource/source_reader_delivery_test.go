package resource

import (
	"context"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// Rows reach an owner of a session through one place: the session asks the host about each owner that is given rows, by the owner's own principal, and gives rows to the
// owners it admits. The tests here are the ways a row could reach an owner that the host refuses without passing there: a change batch, the snapshot that the session holds
// and a refresh sends again, an owner that is leaving, and the rows of a linked source that is kept open.

// A reader that the host refuses is not given the rows that arrive after: the change batches of a following session are asked as the snapshots are, and the reader is
// retired alone, with its view, while the session stays for the reader that is admitted.
func TestAReaderRefusedByItsOwnPrincipalIsNotGivenTheChangesThatArriveAfter(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, nil)
		gate := rig.gate()
		_, actx := rig.window(t)
		b, bctx := rig.window(t)
		viewA, viewB := rig.open(actx, t), rig.open(bctx, t)
		synctest.Wait()
		opens, _ := rig.provider.drain()
		require.Len(t, opens, 1)
		snapshot(opens[0], "r1")
		synctest.Wait()
		require.Equal(t, []string{"r1"}, rig.rows(t, viewB))

		gate.refuse(b)
		upserted(opens[0], resourcev2.SourceObservation{Record: resourcev2.CompactSourceRecord(sourceTestRecord(opens[0].request.Target, "r2", ""))})
		synctest.Wait()
		require.Equal(t, []string{"r1", "r2"}, rig.rows(t, viewA))
		require.NotContains(t, rig.delivered(t, viewB), "r2", "the reader that the host refuses is not given the rows that arrive after")
		require.False(t, rig.hasView(viewB), "and its view is retired")
		require.Equal(t, 1, rig.sessions(), "the session stays for the reader that is admitted")
	})
}

// B joins the session that A reads and has not yet synced its view. The host then refuses B, and A refreshes: the snapshot that the session holds, which a refresh sends
// again, is asked for B before it is sent, and B is not given it.
func TestAReaderRefusedByItsOwnPrincipalIsNotGivenTheSnapshotAnotherReaderRefreshSendsAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, nil)
		gate := rig.gate()
		_, actx := rig.window(t)
		b, bctx := rig.window(t)
		viewA := rig.open(actx, t)
		synctest.Wait()
		opens, _ := rig.provider.drain()
		require.Len(t, opens, 1)
		snapshot(opens[0], "r1")
		synctest.Wait()
		viewB, err := rig.ctrl.OpenSourceView(bctx, "p1", rig.request)
		require.NoError(t, err)
		synctest.Wait()

		gate.refuse(b)
		require.NoError(t, rig.ctrl.RefreshSourceView(actx, "p1", viewA.ViewID))
		synctest.Wait()
		require.Empty(t, rig.delivered(t, viewB), "the reader that the host refuses is not given the snapshot that the session holds")
		require.False(t, rig.hasView(viewB))
		require.True(t, rig.hasView(viewA))
	})
}

// B has left the session, and its view is not yet taken out of it: the owner is out of the set, and the view is still the session's. What the session gives to the readers
// it holds is given to the owners of its set, and B, who is not one, is given nothing.
func TestAnOwnerThatLeftIsGivenNothingWhileItsViewsAreStillBeingTakenOut(t *testing.T) {
	rig := newAudienceRig(t, nil)
	_, actx := rig.window(t)
	b, bctx := rig.window(t)
	viewA, viewB := rig.open(actx, t), rig.open(bctx, t)
	first := sourceNextOpen(t, rig.provider.scriptedSourceProvider)
	snapshot(first, "r1")
	rig.awaitRows(t, viewA, "r1")
	rig.awaitRows(t, viewB, "r1")
	owner := b.Principal().Owner()
	session := rig.sessionOf(viewA)

	// The retirement takes the owner out of the set under the coordinator's lock, and waits for the session's lock to take its views out.
	session.mu.Lock()
	retired := make(chan struct{})
	go func() {
		rig.ctrl.RetireSourceOwner(owner)
		close(retired)
	}()
	require.Eventually(t, func() bool { return !session.hasOwner(owner) }, time.Minute, time.Millisecond, "the owner left the set")
	require.NotNil(t, session.views[viewB.ViewID], "and its view is still the session's")
	left := session.views[viewB.ViewID]
	generationOf := func() string {
		left.mu.Lock()
		defer left.mu.Unlock()
		return left.generation
	}
	before := generationOf()
	session.ticket = session.askReaders(session.stampLocked(), true, false)
	session.deliverSnapshotLocked("resync")
	session.ticket = readerTicket{owners: nil, admitted: nil, search: nil, refused: nil}
	after := generationOf()
	session.mu.Unlock()
	<-retired
	require.Equal(t, before, after, "the owner that left is sent no snapshot: its view did not begin a new one")
}

// snapshotLinkedCatalog is the fixture's catalog with the linked types readable as snapshots only: the host reads them again on a timer, while no view reads them.
func snapshotLinkedCatalog(ctx context.Context, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
	catalog, err := visualCatalog(ctx, request)
	for i := range catalog.Types {
		if catalog.Types[i].Type == visualPodType {
			continue
		}
		catalog.Types[i].Capabilities = slices.DeleteFunc(slices.Clone(catalog.Types[i].Capabilities), func(c resourcev2.Capability) bool {
			return c.Operation == resourcev2.OperationSourceUpdates
		})
	}
	return catalog, err
}

// keptOpenFor counts the interests of the owner that keep a source of the type open.
func keptOpenFor(ctrl *controller, scope *invocation.Scope, typ string) int {
	ctrl.sources.mu.Lock()
	defer ctrl.sources.mu.Unlock()
	kept := 0
	for _, interest := range ctrl.sources.interests {
		if interest.demand && interest.owner == scope.Principal().Owner() && interest.session != nil && interest.session.target.Type == typ {
			kept++
		}
	}
	return kept
}

// openLinkedSources opens the view of the pods of the fixture for the window, and answers every source that the pods name: the Deployments and the releases.
func openLinkedSources(t *testing.T, ctrl *controller, provider *scriptedSourceProvider, target ResolvedTarget, scope *invocation.Scope) (scriptedSourceOpen, scriptedSourceOpen) {
	t.Helper()
	var release, owners scriptedSourceOpen
	ctx := scope.Context(t.Context())
	view, err := ctrl.OpenSourceView(ctx, "p1", HostSourceViewRequest{TargetID: target.TargetID, Target: target.Target, Updates: "ifSupported"})
	require.NoError(t, err)
	require.NoError(t, ctrl.SyncSourceView(ctx, "p1", view.ViewID))
	pods := nextOpenOf(t, provider, visualPodType)
	sourceSend(pods.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{
		tiered(target.Target, "web-1", "gold", nil, controllerLink(target.Target, "web", "d1")),
	}}})
	sourceSend(pods.stream, sourceBoundary(resourcev2.EnumerationExhausted))
	for range 2 {
		open := sourceNextOpen(t, provider)
		switch open.request.Target.Type {
		case visualReleaseType:
			release = open
		case visualOwnerType:
			owners = open
		default:
			t.Fatalf("unexpected source of %s", open.request.Target.Type)
		}
		snapshot(open, "linked")
	}
	synctest.Wait()
	return release, owners
}

// The only reader of a linked source is refused it, by its own principal. The source is not read again for it on the timer, and it is closed: a source that no admitted
// owner keeps open is not kept open.
func TestALinkedSourceIsNotReadAgainForTheOnlyOwnerThatTheHostRefusesIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _, provider, target, _, _ := visualFixtureWith(t, snapshotLinkedCatalog)
		gate := newReaderGate()
		ctrl.boundary = invocation.NewBoundary(gate)
		w := invocation.NewScope(invocation.KindWindow)
		t.Cleanup(func() { ctrl.RetireSourceOwner(w.Principal().Owner()) })
		release, _ := openLinkedSources(t, ctrl, provider, target, w)
		require.Equal(t, 1, keptOpenFor(ctrl, w, visualReleaseType))

		gate.refuseType(w, visualReleaseType)
		time.Sleep(visualDemandRefresh + time.Second)
		synctest.Wait()
		for len(provider.opens) != 0 {
			require.NotEqual(t, visualReleaseType, (<-provider.opens).request.Target.Type, "the release is not read again for the owner that is refused it")
		}
		require.Zero(t, keptOpenFor(ctrl, w, visualReleaseType), "and it is not kept open for it")
		require.True(t, streamClosed(release))
	})
}

// A linked source that follows is asked at its frames as a view is: the only owner that keeps it open is refused it, the next batch of changes retires it, and the
// source closes instead of feeding the derived store.
func TestAFollowingLinkedSourceIsClosedWhenTheOnlyOwnerThatKeepsItOpenIsRefusedAtAFrame(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _, provider, target, _, _ := visualFixture(t)
		gate := newReaderGate()
		ctrl.boundary = invocation.NewBoundary(gate)
		w := invocation.NewScope(invocation.KindWindow)
		t.Cleanup(func() { ctrl.RetireSourceOwner(w.Principal().Owner()) })
		release, owners := openLinkedSources(t, ctrl, provider, target, w)
		require.Equal(t, 1, keptOpenFor(ctrl, w, visualReleaseType))

		gate.refuseType(w, visualReleaseType)
		upserted(release, resourcev2.SourceObservation{Record: resourcev2.CompactSourceRecord(sourceTestRecord(release.request.Target, "later", ""))})
		synctest.Wait()
		require.True(t, streamClosed(release), "the source that the owner is refused is closed")
		require.Zero(t, keptOpenFor(ctrl, w, visualReleaseType))
		require.False(t, streamClosed(owners), "the one that it may read stays")
	})
}

// Two windows read one list, so each keeps the linked source open, as itself. The source is one session; it is read again once for each time, and not once for each
// window. The timer stops with the last of them.
func TestOneRefreshTimerServesEveryOwnerOfASnapshotLinkedSource(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _, provider, target, _, _ := visualFixtureWith(t, snapshotLinkedCatalog)
		a, b := invocation.NewScope(invocation.KindWindow), invocation.NewScope(invocation.KindWindow)
		t.Cleanup(func() {
			ctrl.RetireSourceOwner(a.Principal().Owner())
			ctrl.RetireSourceOwner(b.Principal().Owner())
		})
		openLinkedSources(t, ctrl, provider, target, a)
		request := HostSourceViewRequest{TargetID: target.TargetID, Target: target.Target, Updates: "ifSupported"}
		viewB, err := ctrl.OpenSourceView(b.Context(t.Context()), "p1", request)
		require.NoError(t, err)
		require.NoError(t, ctrl.SyncSourceView(b.Context(t.Context()), "p1", viewB.ViewID))
		synctest.Wait()
		require.Equal(t, 1, keptOpenFor(ctrl, a, visualReleaseType))
		require.Equal(t, 1, keptOpenFor(ctrl, b, visualReleaseType))
		for len(provider.opens) != 0 {
			<-provider.opens
		}

		// The refreshes of one source would close each other's reads, so what is counted is the timers, and the owners that each serves.
		refreshers := func() []int {
			ctrl.visualDemand.mu.Lock()
			defer ctrl.visualDemand.mu.Unlock()
			owners := make([]int, 0, len(ctrl.visualDemand.refreshers))
			for _, refresher := range ctrl.visualDemand.refreshers {
				owners = append(owners, refresher.owners)
			}
			return owners
		}
		require.Equal(t, []int{2, 2}, refreshers(), "one timer for each linked source, however many windows keep it open")
		time.Sleep(visualDemandRefresh)
		synctest.Wait()
		ctrl.RetireSourceOwner(a.Principal().Owner())
		synctest.Wait()
		require.Equal(t, []int{1, 1}, refreshers(), "the window that left is no longer counted")
		ctrl.RetireSourceOwner(b.Principal().Owner())
		synctest.Wait()
		require.Empty(t, refreshers(), "and the timers stop with the last")
	})
}

// A frame that gives rows asks the host once for each owner of the session, by the owner's own principal: that is what the admission costs for each frame, since the
// window boundary has no policy revision that an answer could be kept against.
func TestAFrameThatGivesRowsAsksTheHostOnceForEachOwner(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, nil)
		gate := rig.gate()
		a, actx := rig.window(t)
		b, bctx := rig.window(t)
		rig.open(actx, t)
		rig.open(bctx, t)
		synctest.Wait()
		opens, _ := rig.provider.drain()
		require.Len(t, opens, 1)
		snapshot(opens[0], "r1")
		synctest.Wait()
		asked := func(scope *invocation.Scope) int { return len(gate.authoritiesAsked(scope, observedWatchOperation)) }
		beforeA, beforeB := asked(a), asked(b)
		upserted(opens[0], resourcev2.SourceObservation{Record: resourcev2.CompactSourceRecord(sourceTestRecord(opens[0].request.Target, "r2", ""))})
		synctest.Wait()
		require.Equal(t, 1, asked(a)-beforeA)
		require.Equal(t, 1, asked(b)-beforeB)
	})
}

// An answer of the host is for the target, the generation and the epoch the session had when it was asked. B's answer is held while the session is bound again, and the
// host refuses it when it comes: the refusal is about the old binding, and B, who is admitted for the new one, is not retired for it.
func TestARefusalForABindingThatWasReplacedRetiresNoReader(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		catalog := newBumpableCatalog(t)
		rig := newAudienceRig(t, catalog.get)
		gate := rig.gate()
		_, actx := rig.window(t)
		b, bctx := rig.window(t)
		rig.open(actx, t)
		viewB := rig.open(bctx, t)
		synctest.Wait()
		opens, _ := rig.provider.drain()
		require.Len(t, opens, 1)
		snapshot(opens[0], "r1")
		synctest.Wait()

		park := gate.parkNext(b, observedWatchOperation, errReaderRefused)
		upserted(opens[0], resourcev2.SourceObservation{Record: resourcev2.CompactSourceRecord(sourceTestRecord(opens[0].request.Target, "r2", ""))})
		synctest.Wait()
		<-park.reached
		catalog.rebind(t, rig)
		synctest.Wait()
		opens, _ = rig.provider.drain()
		require.Len(t, opens, 1, "the session is bound again")
		snapshot(opens[0], "r3")
		synctest.Wait()

		close(park.release)
		synctest.Wait()
		require.True(t, rig.hasView(viewB), "the refusal was for the binding that was replaced")
		require.Equal(t, []string{"r3"}, rig.rows(t, viewB))
	})
}

// B joined the session that A reads and has not synced. The host refuses B, and a frame that fails the session leaves its view unsynced: the status that the failure
// publishes does not send B the rows the session holds.
func TestAFailureOfTheSessionSendsNoRowsToAReaderThatTheHostRefuses(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, nil)
		gate := rig.gate()
		_, actx := rig.window(t)
		b, bctx := rig.window(t)
		rig.open(actx, t)
		synctest.Wait()
		opens, _ := rig.provider.drain()
		require.Len(t, opens, 1)
		snapshot(opens[0], "r1")
		synctest.Wait()
		viewB, err := rig.ctrl.OpenSourceView(bctx, "p1", rig.request)
		require.NoError(t, err)
		synctest.Wait()

		gate.refuse(b)
		sourceSend(opens[0].stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: observationsOf(opens[0].request.Target, "r9")}})
		synctest.Wait()
		require.Empty(t, rig.delivered(t, viewB), "the failure of the session sends the reader the host refuses nothing")
	})
}

// B may sync a view that it may not open: the host answers the sync, and the session answers for the reader's rights to the rows it holds. B is not sent them.
func TestASyncOfAReaderThatMayNotOpenTheSourceIsSentNoRows(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, nil)
		gate := rig.gate()
		_, actx := rig.window(t)
		b, bctx := rig.window(t)
		rig.open(actx, t)
		synctest.Wait()
		opens, _ := rig.provider.drain()
		require.Len(t, opens, 1)
		snapshot(opens[0], "r1")
		synctest.Wait()
		viewB, err := rig.ctrl.OpenSourceView(bctx, "p1", rig.request)
		require.NoError(t, err)

		gate.refuseOperation(b, observedWatchOperation)
		requireCode(t, "NOT_FOUND", rig.ctrl.SyncSourceView(bctx, "p1", viewB.ViewID))
		synctest.Wait()
		require.Empty(t, rig.delivered(t, viewB))
		require.False(t, rig.hasView(viewB))
	})
}

// B's open waits for the host while A refreshes the session and its new snapshot commits. The host then answers that B may be fed, as it would have a moment before: the
// answer is for the session as it was, B is asked again, and refused, and the search of B is not given rows that it may not read.
func TestAWarmWindowThatWasRefusedWhileItsOpenWaitedIsNotGivenTheRowsTheSessionHolds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, nil)
		gate := rig.gate()
		a, actx := rig.window(t)
		b, bctx := rig.window(t)
		_ = a
		searchB := NewObservedResourceSearch(rig.ctrl, b)
		viewA := rig.open(actx, t)
		synctest.Wait()
		opens, _ := rig.provider.drain()
		require.Len(t, opens, 1)
		snapshot(opens[0], "web-1")
		synctest.Wait()

		park := gate.parkAt(b, observedWatchOperation, 2, nil)
		opened := make(chan error, 1)
		go func() {
			_, err := rig.ctrl.OpenSourceView(bctx, "p1", rig.request)
			opened <- err
		}()
		<-park.reached
		gate.refuseOperation(b, observedWatchOperation)
		require.NoError(t, rig.ctrl.RefreshSourceView(actx, "p1", viewA.ViewID))
		synctest.Wait()
		opens, _ = rig.provider.drain()
		require.Len(t, opens, 1)
		snapshot(opens[0], "web-1", "web-2")
		synctest.Wait()

		close(park.release)
		synctest.Wait()
		require.NoError(t, <-opened)
		gate.restore(b)
		require.Empty(t, searched(t, searchB, "web"), "the window that was refused was not fed")
	})
}

// A view is built from the rows the session holds, or given a batch of changes, only inside a critical section that took the lock with the host's answers, and for an
// owner that they admit: with no answers, the view stays as it was.
func TestAViewIsNotBuiltFromTheRowsTheSessionHoldsWithoutTheAnswersOfTheHost(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, nil)
		_, actx := rig.window(t)
		view := rig.open(actx, t)
		synctest.Wait()
		opens, _ := rig.provider.drain()
		snapshot(opens[0], "r1")
		synctest.Wait()
		session := rig.sessionOf(view)
		session.mu.Lock()
		defer session.mu.Unlock()
		held := session.views[view.ViewID]
		generationOf := func() string {
			held.mu.Lock()
			defer held.mu.Unlock()
			return held.generation
		}
		before := generationOf()
		held.syncLocked("resync")
		require.Equal(t, before, generationOf(), "with no answers of the host the view is not built again")
		session.ticket = session.askReaders(session.stampLocked(), true, false)
		held.syncLocked("resync")
		require.NotEqual(t, before, generationOf(), "with them it is")
		session.ticket = readerTicket{}
		sequence := func() uint64 {
			held.mu.Lock()
			defer held.mu.Unlock()
			return held.sequence
		}
		next := sequence()
		held.changesLocked(nil, []resourcev2.ResourceReference{{}})
		require.Equal(t, next, sequence(), "and a batch of changes is not given to it")
	})
}
