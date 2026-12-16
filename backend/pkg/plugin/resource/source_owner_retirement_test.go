package resource

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func TestSourceOwnerRetirementReleasesOnlyOwnedInterests(t *testing.T) {
	ctrl, events, provider, target := sourceTestFixture(t)
	owner := invocation.NewScope(invocation.KindWindow)
	other := invocation.NewScope(invocation.KindWindow)
	ctx, cancel := context.WithCancel(owner.Context(context.Background()))
	defer cancel()
	otherCtx := other.Context(context.Background())
	request := HostSourceViewRequest{TargetID: target.TargetID, Target: target.Target, Updates: "ifSupported"}
	view, err := ctrl.OpenSourceView(ctx, "p1", request)
	require.NoError(t, err)
	require.NoError(t, ctrl.SyncSourceView(ctx, "p1", view.ViewID))
	open := sourceNextOpen(t, provider)
	// The other window is of the same audience: it reads the session this window opened, and no second source opens.
	otherView, err := ctrl.OpenSourceView(otherCtx, "p1", request)
	require.NoError(t, err)
	// Independent interests share this owner and must retire with its views.
	interestCtx, err := ctrl.admit(ctx, "resource.OpenSourceView", readTarget("p1", target.Target))
	require.NoError(t, err)
	_, err = ctrl.sources.acquire(interestCtx, "p1", target.Target, "ifSupported")
	require.NoError(t, err)
	require.NoError(t, ctrl.SyncSourceView(otherCtx, "p1", otherView.ViewID))
	ctrl.sources.mu.Lock()
	require.Len(t, ctrl.sources.sessions, 1)
	ctrl.sources.mu.Unlock()

	record := sourceTestRecord(target.Target, "owned", "")
	otherRecord := sourceTestRecord(target.Target, "other", "")
	sourceSend(open.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{
		{Record: resourcev2.CompactSourceRecord(record)}, {Record: resourcev2.CompactSourceRecord(otherRecord)},
	}}})
	sourceSend(open.stream, sourceBoundary(resourcev2.EnumerationExhausted))
	for _, opened := range []HostSourceViewOpened{view, otherView} {
		waitSourceView(t, events, opened.ViewID, func(e viewdata.Event) bool {
			return e.Kind == "snapshotEnd" && e.Status != nil && e.Status.State == "following"
		})
	}
	// Request completion must not substitute for native window retirement.
	cancel()
	ctrl.sources.mu.Lock()
	session := ctrl.sources.views[view.ViewID].session
	ctrl.sources.mu.Unlock()
	require.NoError(t, session.ctx.Err())
	// A browser owner cannot close another owner's view.
	require.NoError(t, ctrl.CloseSourceView(otherCtx, "p1", view.ViewID))
	ctrl.sources.mu.Lock()
	require.Contains(t, ctrl.sources.views, view.ViewID, "one owner does not close the view of another")
	ctrl.sources.mu.Unlock()
	ctrl.RetireSourceOwner("")
	ctrl.RetireSourceOwner("unknown-owner")
	ctrl.RetireSourceOwner(owner.Principal().Owner())
	ctrl.RetireSourceOwner(owner.Principal().Owner())
	// The owner leaves with its views and interests. The session stays: another owner of the audience reads it.
	select {
	case <-open.stream.closed:
		t.Fatal("retirement closed the stream that another owner reads")
	default:
	}
	ctrl.sources.mu.Lock()
	require.NotContains(t, ctrl.sources.views, view.ViewID)
	require.Contains(t, ctrl.sources.views, otherView.ViewID)
	require.Len(t, ctrl.sources.sessions, 1)
	require.Len(t, ctrl.sources.interests, 1)
	ctrl.sources.mu.Unlock()
	session.mu.Lock()
	require.False(t, session.closed)
	require.Len(t, session.views, 1)
	require.Contains(t, session.views, otherView.ViewID)
	require.Len(t, session.members, 2, "the session keeps the rows of the owner that still reads it")
	session.mu.Unlock()
	require.False(t, session.hasOwner(owner.Principal().Owner()))
	require.True(t, session.hasOwner(other.Principal().Owner()))
	_, err = ctrl.OpenSourceView(owner.Context(context.Background()), "p1", request)
	require.Equal(t, "NOT_FOUND", resourcev2.ErrorCode(err))
	require.NoError(t, ctrl.SyncSourceView(otherCtx, "p1", otherView.ViewID))
	sourceSend(open.stream, resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{Changes: []resourcev2.SourceChange{{
		Kind: resourcev2.SourceChangeUpsert, Observation: &resourcev2.SourceObservation{Record: resourcev2.CompactSourceRecord(otherRecord)},
	}}}})
	waitSourceView(t, events, otherView.ViewID, func(e viewdata.Event) bool {
		return e.Kind == "changes" && len(e.Upserts) == 1
	})
	// The last owner takes the session with it.
	ctrl.RetireSourceOwner(other.Principal().Owner())
	endLingers(ctrl)
	select {
	case <-open.stream.closed:
	case <-time.After(time.Second):
		t.Fatal("the last owner's retirement left the stream open")
	}
	ctrl.sources.mu.Lock()
	require.Empty(t, ctrl.sources.sessions)
	ctrl.sources.mu.Unlock()
	session.mu.Lock()
	require.True(t, session.closed)
	require.Empty(t, session.views)
	require.Empty(t, session.members)
	require.Empty(t, session.staging)
	require.Zero(t, session.memberBytes)
	require.Zero(t, session.stagingBytes)
	session.mu.Unlock()
	// Retained source blobs include any in-flight view snapshot references.
	require.Eventually(t, func() bool {
		session.memberLedger.mu.Lock()
		defer session.memberLedger.mu.Unlock()
		return session.memberLedger.used == 0
	}, time.Second, time.Millisecond)
}

func TestSourceOwnerRetirementReclaimsBoundedViewSlots(t *testing.T) {
	ctrl, _, provider, target := sourceTestFixture(t)
	request := HostSourceViewRequest{TargetID: target.TargetID, Target: target.Target, Updates: "ifSupported"}
	// A window holds at most viewdata.MaxWindowViews: the views that fill the host are those of as many windows as it takes.
	var windows []string
	for range maxSourceViews / viewdata.MaxWindowViews {
		owner := invocation.NewScope(invocation.KindWindow)
		windows = append(windows, owner.Principal().Owner())
		ctx := owner.Context(context.Background())
		for range viewdata.MaxWindowViews {
			_, err := ctrl.OpenSourceView(ctx, "p1", request)
			require.NoError(t, err)
		}
	}
	open := sourceNextOpen(t, provider)
	_, err := ctrl.OpenSourceView(invocation.NewScope(invocation.KindWindow).Context(context.Background()), "p1", request)
	require.Equal(t, "RESOURCE_LIMIT", resourcev2.ErrorCode(err))
	for _, window := range windows {
		ctrl.RetireSourceOwner(window)
	}
	ctrl.sources.mu.Lock()
	require.Empty(t, ctrl.sources.views)
	require.Empty(t, ctrl.sources.sessions)
	ctrl.sources.mu.Unlock()
	select {
	case <-open.stream.closed:
	case <-time.After(time.Second):
		t.Fatal("retired owner stream still open")
	}
	other := invocation.NewScope(invocation.KindWindow)
	_, err = ctrl.OpenSourceView(other.Context(context.Background()), "p1", request)
	require.NoError(t, err, "native retirement must reclaim slots without browser cleanup")
	_ = sourceNextOpen(t, provider)
	ctrl.RetireSourceOwner(other.Principal().Owner())
}

func TestSourceOwnerRetirementFencesReservedSession(t *testing.T) {
	ctrl, _, provider, target := sourceTestFixture(t)
	owner := invocation.NewScope(invocation.KindWindow)
	ctx, err := ctrl.admit(owner.Context(context.Background()), "resource.OpenSourceView", readTarget("p1", target.Target))
	require.NoError(t, err)
	interest, err := ctrl.sources.acquire(ctx, "p1", target.Target, "ifSupported")
	require.NoError(t, err)
	_ = sourceNextOpen(t, provider)
	ctrl.RetireSourceOwner(owner.Principal().Owner())
	require.Error(t, interest.session.ctx.Err())
	_, err = ctrl.sources.acquire(ctx, "p1", target.Target, "ifSupported")
	require.Equal(t, "NOT_FOUND", resourcev2.ErrorCode(err))
	ctrl.sources.mu.Lock()
	require.Empty(t, ctrl.sources.sessions)
	require.Empty(t, ctrl.sources.views)
	ctrl.sources.mu.Unlock()
}
