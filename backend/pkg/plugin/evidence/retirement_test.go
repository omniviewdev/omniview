package evidence

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	audit "github.com/omniviewdev/plugin-sdk/pkg/audit/v1"
)

func awaitEvidence[T any](t *testing.T, c <-chan T) T {
	t.Helper()
	select {
	case value := <-c:
		return value
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for evidence fixture")
		var zero T
		return zero
	}
}

func TestEvidenceRevokesBlockedReadAndKeepsItsSlotUntilRelease(t *testing.T) {
	started, observedCancellation, nativeReleased := make(chan struct{}), make(chan struct{}), make(chan struct{})
	unblock := make(chan struct{})
	releaseQuery := sync.OnceFunc(func() { close(unblock) })
	t.Cleanup(releaseQuery)
	client := &admissionClient{query: func(ctx context.Context, q *audit.QueryRequest) (*audit.Page, error) {
		if q.GetSnapshotId() != "" {
			close(started)
			<-ctx.Done()
			close(observedCancellation)
			// A canceled native call still occupies the reservation until it
			// returns. Try to disclose a fully valid late page after revocation.
			<-unblock
			page := fixturePage(q, fixtureRow(q, "event-b", q.GetResource()), true)
			page.Continuation = []byte("native-late-position")
			return page, nil
		}
		return fixturePage(q, fixtureRow(q, "event-a", q.GetResource()), true), nil
	}}
	var leftReleases atomic.Int32
	f := newAdmissionFixture(t, client, nil, func(route Route) {
		if route == leftRoute() && leftReleases.Add(1) == 2 {
			close(nativeReleased)
		}
	})
	_, ctx, principal := f.window(1)
	_, other, otherPrincipal := f.window(2)
	b := f.approval(leftRoute())
	retired := make(chan struct{})
	b.ViewID, b.OnRetire = "old-view", func() { close(retired) }
	require.NoError(t, f.service.Bind(principal, b))
	require.NoError(t, f.service.Bind(otherPrincipal, f.approval(rightRoute())))
	request := fixtureRequest(leftRoute())
	request.ViewID = b.ViewID
	first := f.service.Read(ctx, request)
	require.Equal(t, StateOK, first.State)
	require.NotEmpty(t, first.Page.Cursor)
	request.Cursor = first.Page.Cursor

	reply := make(chan Result, 1)
	go func() { reply <- f.service.Read(ctx, request) }()
	awaitEvidence(t, started)
	f.service.RevokeRoute(leftRoute())
	noDisclosure(t, StateRevoked, awaitEvidence(t, reply))
	awaitEvidence(t, observedCancellation)
	awaitEvidence(t, retired)
	noDisclosure(t, StateResetRequired, f.service.Read(ctx, request))

	b.ViewID, b.OnRetire = "new-view", nil
	require.NoError(t, f.service.Bind(principal, b))
	replacement := request
	replacement.ViewID, replacement.Cursor = b.ViewID, ""
	noDisclosure(t, StateResourceLimit, f.service.Read(ctx, replacement))
	require.EqualValues(t, 2, client.queries.Load(), "revoked read must not create an unbounded replacement")

	unrelated := f.service.Read(other, fixtureRequest(rightRoute()))
	require.Equal(t, StateOK, unrelated.State)
	require.Equal(t, "right", unrelated.Page.Rows[0].GetTarget().GetScope())
	releaseQuery()
	awaitEvidence(t, nativeReleased)
}

func TestEvidenceSuppressesChangedProfileAndCallerPolicy(t *testing.T) {
	for _, tc := range []struct {
		name               string
		changeProfile      bool
		queryFailure       bool
		retireProvider     bool
		retireTarget       bool
		replaceObservation bool
	}{
		{name: "profile change hides a page", changeProfile: true},
		{name: "profile change hides a prior rate limit", changeProfile: true, queryFailure: true},
		{name: "current caller policy hides a page"},
		{name: "provider lifecycle hides a page", retireProvider: true},
		{name: "retired current target hides a page", retireTarget: true},
		{name: "reobserved target cannot preserve approval", replaceObservation: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var profileChanged, policyDenied, approvalLost atomic.Bool
			started, proceed := make(chan struct{}), make(chan struct{})
			unblock := sync.OnceFunc(func() { close(proceed) })
			t.Cleanup(unblock)
			client := &admissionClient{
				profile: func(profile *audit.ProfileReceipt) {
					if profileChanged.Load() {
						profile.Revision = "changed-credential-revision"
					}
				},
				query: func(ctx context.Context, q *audit.QueryRequest) (*audit.Page, error) {
					close(started)
					select {
					case <-proceed:
					case <-ctx.Done():
						return nil, ctx.Err()
					}
					if tc.queryFailure {
						return nil, audit.ErrRateLimited
					}
					return fixturePage(q, fixtureRow(q, "retired-event", q.GetResource()), true), nil
				},
			}
			f := newAdmissionFixture(t, client, func(invocation.Principal, string, invocation.Target) error {
				if policyDenied.Load() {
					return errors.New("caller policy retired")
				}
				return nil
			}, nil)
			_, ctx, principal := f.window(1)
			retired := make(chan struct{})
			b := f.approval(leftRoute())
			b.GuardApprovedTarget = func(context.Context) bool { return !approvalLost.Load() }
			b.OnRetire = func() { close(retired) }
			require.NoError(t, f.service.Bind(principal, b))
			request, reply := fixtureRequest(leftRoute()), make(chan Result, 1)
			go func() { reply <- f.service.Read(ctx, request) }()
			awaitEvidence(t, started)
			switch {
			case tc.retireProvider:
				f.cancelProvider()
			case tc.retireTarget:
				f.ownerRefused.Store(true)
			case tc.replaceObservation:
				approvalLost.Store(true)
			case tc.changeProfile:
				profileChanged.Store(true)
			default:
				policyDenied.Store(true)
			}
			unblock()
			noDisclosure(t, StateRevoked, awaitEvidence(t, reply))
			awaitEvidence(t, retired)
			policyDenied.Store(false)
			noDisclosure(t, StateNotConfigured, f.service.Read(ctx, request))
		})
	}
}

func TestEvidenceRetiresIdleFinalPageAndRejectsStaleViewClose(t *testing.T) {
	client := &admissionClient{query: func(_ context.Context, q *audit.QueryRequest) (*audit.Page, error) {
		return fixturePage(q, fixtureRow(q, "terminal-event", q.GetResource()), false), nil
	}}
	f := newAdmissionFixture(t, client, nil, nil)
	window, ctx, principal := f.window(1)
	_, other, otherPrincipal := f.window(2)
	b := f.approval(leftRoute())
	oldRetired, windowRetired, providerRetired := make(chan struct{}), make(chan struct{}), make(chan struct{})
	b.ViewID, b.OnRetire = "old-view", func() { close(oldRetired) }
	oldLife, cancelOld := context.WithCancel(context.Background())
	t.Cleanup(cancelOld)
	b.ViewLife = oldLife
	require.NoError(t, f.service.Bind(principal, b))
	request := fixtureRequest(leftRoute())
	request.ViewID = b.ViewID
	page := f.service.Read(ctx, request)
	require.Equal(t, StateOK, page.State)
	require.Empty(t, page.Page.Cursor)

	b.ViewID, b.OnRetire = "current-view", func() { close(windowRetired) }
	b.ViewLife = nil
	require.NoError(t, f.service.Bind(principal, b))
	awaitEvidence(t, oldRetired)
	cancelOld()
	stale := b
	stale.ViewID, stale.ViewLife = "stale-native-approval", oldLife
	require.ErrorIs(t, f.service.Bind(principal, stale), ErrInvalidBinding)
	f.service.RevokeView(principal, leftRoute(), "old-view")
	noDisclosure(t, StateRevoked, f.service.Read(ctx, request))
	request.ViewID = b.ViewID
	require.Equal(t, StateOK, f.service.Read(ctx, request).State)
	window.onClose(nil)
	awaitEvidence(t, windowRetired)
	noDisclosure(t, StateForbidden, f.service.Read(ctx, request))

	b.OnRetire = func() { close(providerRetired) }
	require.NoError(t, f.service.Bind(otherPrincipal, b))
	page = f.service.Read(other, request)
	require.Equal(t, StateOK, page.State)
	require.Empty(t, page.Page.Cursor)
	f.cancelProvider()
	awaitEvidence(t, providerRetired)
	noDisclosure(t, StateNotConfigured, f.service.Read(other, request))
}

func TestEvidenceRetiresPriorPageAfterObservedSourceDenial(t *testing.T) {
	var denied atomic.Bool
	client := &admissionClient{query: func(_ context.Context, q *audit.QueryRequest) (*audit.Page, error) {
		if denied.Load() {
			return nil, audit.ErrForbidden
		}
		return fixturePage(q, fixtureRow(q, "initial-event", q.GetResource()), true), nil
	}}
	f := newAdmissionFixture(t, client, nil, nil)
	_, ctx, principal := f.window(1)
	b := f.approval(leftRoute())
	retired := make(chan struct{})
	b.OnRetire = func() { close(retired) }
	require.NoError(t, f.service.Bind(principal, b))
	request := fixtureRequest(leftRoute())
	first := f.service.Read(ctx, request)
	require.Equal(t, StateOK, first.State)
	require.NotEmpty(t, first.Page.Cursor)

	denied.Store(true)
	request.Cursor = first.Page.Cursor
	noDisclosure(t, StateForbidden, f.service.Read(ctx, request))
	awaitEvidence(t, retired)
	noDisclosure(t, StateResetRequired, f.service.Read(ctx, request))
	request.Cursor = ""
	noDisclosure(t, StateNotConfigured, f.service.Read(ctx, request))
	require.EqualValues(t, 2, client.queries.Load())
}
