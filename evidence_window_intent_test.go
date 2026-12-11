package main

import (
	"context"
	"errors"
	"strconv"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/evidence"
)

func reserveTestEvidenceWindowIntent(ctx context.Context, t *testing.T, r *evidenceWindowIntents, p invocation.Principal, route evidence.Route, token string) *evidenceWindowIntent {
	t.Helper()
	i, err := r.reserve(ctx, p, route, token)
	require.NoError(t, err)
	return i
}

func TestEvidenceWindowIntentCloseBeforeReserve(t *testing.T) {
	var r evidenceWindowIntents
	p := invocation.NewScope(invocation.TrustedUI).Principal()
	route := evidence.Route{PluginID: "ledger", ConnectionID: "north"}
	r.close(p, route, "view")
	_, err := r.reserve(t.Context(), p, route, "view")
	require.ErrorIs(t, err, errEvidenceWindowIntentRetired)

	next := reserveTestEvidenceWindowIntent(t.Context(), t, &r, p, route, "new-view")
	defer next.abort()
	other := reserveTestEvidenceWindowIntent(t.Context(), t, &r, invocation.NewScope(invocation.TrustedUI).Principal(), route, "view")
	defer other.abort()
}

func TestEvidenceWindowIntentCloseWhilePending(t *testing.T) {
	for _, phase := range []string{"before bind", "during bind"} {
		t.Run(phase, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var r evidenceWindowIntents
				p := invocation.NewScope(invocation.TrustedUI).Principal()
				route := evidence.Route{PluginID: "ledger", ConnectionID: "north"}
				i := reserveTestEvidenceWindowIntent(t.Context(), t, &r, p, route, "closed-view")
				defer i.abort()
				entered := make(chan context.Context, 1)
				finish := make(chan struct{})
				result := make(chan error, 1)
				go func() {
					if phase == "before bind" {
						entered <- nil
						<-finish // Simulate a lookup or an Allow that ignores cancellation.
					}
					result <- i.install(func(life context.Context, _ context.CancelFunc) error {
						entered <- life
						<-finish
						return nil
					})
				}()
				life := <-entered
				r.close(p, route, "closed-view")
				require.ErrorIs(t, i.Context().Err(), context.Canceled)
				if life != nil {
					require.ErrorIs(t, life.Err(), context.Canceled, "Close must cancel the permit before Bind can use it")
				}
				close(finish)
				require.ErrorIs(t, <-result, errEvidenceWindowIntentRetired)
				require.Empty(t, entered, "a late Allow must not enter Bind")
			})
		})
	}
}

func TestEvidenceWindowIntentCloseDoesNotCancelReplacement(t *testing.T) {
	var r evidenceWindowIntents
	p := invocation.NewScope(invocation.TrustedUI).Principal()
	route := evidence.Route{PluginID: "ledger", ConnectionID: "north"}
	old := reserveTestEvidenceWindowIntent(t.Context(), t, &r, p, route, "old-view")
	old.abort()

	next := reserveTestEvidenceWindowIntent(t.Context(), t, &r, p, route, "new-view")
	defer next.abort()
	var view context.Context
	var retire context.CancelFunc
	err := next.install(func(life context.Context, stop context.CancelFunc) error {
		// A retirement callback can reenter the registry during Bind.
		r.close(p, route, "old-view")
		r.close(invocation.NewScope(invocation.TrustedUI).Principal(), route, "new-view")
		r.close(p, evidence.Route{PluginID: route.PluginID, ConnectionID: "south"}, "new-view")
		view, retire = life, stop
		return nil
	})
	require.NoError(t, err)
	defer retire()
	require.NoError(t, view.Err())
}

func TestEvidenceWindowIntentBarriersCancelOnlyMatchingPending(t *testing.T) {
	p, q := invocation.NewScope(invocation.TrustedUI).Principal(), invocation.NewScope(invocation.TrustedUI).Principal()
	route := evidence.Route{PluginID: "ledger", ConnectionID: "north"}
	owners := []evidenceWindowIntentOwner{
		{principal: p, route: route},
		{principal: q, route: route},
		{principal: p, route: evidence.Route{PluginID: "ledger", ConnectionID: "south"}},
		{principal: p, route: evidence.Route{PluginID: "other", ConnectionID: "north"}},
		{principal: q, route: evidence.Route{PluginID: "other", ConnectionID: "north"}},
	}
	for _, tc := range []struct {
		name   string
		cancel func(*evidenceWindowIntents)
		stops  [5]bool
	}{
		{name: "route reset", cancel: func(r *evidenceWindowIntents) { r.cancelRoute(route) }, stops: [5]bool{true, true}},
		{name: "provider settings", cancel: func(r *evidenceWindowIntents) { r.cancelProvider(route.PluginID) }, stops: [5]bool{true, true, true}},
		{name: "window retirement", cancel: func(r *evidenceWindowIntents) { r.retirePrincipal(p) }, stops: [5]bool{true, false, true, true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var r evidenceWindowIntents
			var pending [5]*evidenceWindowIntent
			for j, owner := range owners {
				pending[j] = reserveTestEvidenceWindowIntent(t.Context(), t, &r, owner.principal, owner.route, "view")
				defer pending[j].abort()
			}
			tc.cancel(&r)
			for j, i := range pending {
				if tc.stops[j] {
					require.ErrorIs(t, i.Context().Err(), context.Canceled, "intent %d", j)
				} else {
					require.NoError(t, i.Context().Err(), "intent %d", j)
				}
			}
		})
	}
}

func TestEvidenceWindowIntentRetiredProofInterruptsConfirmation(t *testing.T) {
	for retired, name := range []string{"epoch", "provider generation", "owner"} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var r evidenceWindowIntents
				p := invocation.NewScope(invocation.TrustedUI).Principal()
				route := evidence.Route{PluginID: "ledger", ConnectionID: "north"}
				i := reserveTestEvidenceWindowIntent(t.Context(), t, &r, p, route, "view")
				defer i.abort()
				var cancel [3]context.CancelFunc
				for j := range cancel {
					var life context.Context
					life, cancel[j] = context.WithCancel(context.Background())
					defer cancel[j]()
					require.True(t, i.watch(life))
				}
				// The pending confirmation can be interrupted before it returns an answer.
				cancel[retired]()
				<-i.Context().Done()
				require.ErrorIs(t, i.Context().Err(), context.Canceled)
				called := false
				err := i.install(func(context.Context, context.CancelFunc) error { called = true; return nil })
				require.ErrorIs(t, err, errEvidenceWindowIntentRetired)
				require.False(t, called)
			})
		})
	}
}

func TestEvidenceWindowIntentCloseFenceCapacity(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var r evidenceWindowIntents
		p := invocation.NewScope(invocation.TrustedUI).Principal()
		route := evidence.Route{PluginID: "ledger", ConnectionID: "north"}
		for j := range maxEvidenceWindowCloseFences {
			r.close(p, route, strconv.Itoa(j))
		}
		r.close(p, route, "late-close")
		_, err := r.reserve(t.Context(), p, route, "0")
		require.ErrorIs(t, err, errEvidenceWindowIntentRetired, "old fence was evicted")
		_, err = r.reserve(t.Context(), p, route, "late-close")
		require.ErrorIs(t, err, errEvidenceWindowIntentBusy, "overflow must fail closed")

		time.Sleep(evidenceWindowPendingTTL)
		i := reserveTestEvidenceWindowIntent(t.Context(), t, &r, p, route, "new-view")
		defer i.abort()
	})
}

func TestEvidenceWindowIntentCanceledAttemptStillUsesItsSlot(t *testing.T) {
	var r evidenceWindowIntents
	p := invocation.NewScope(invocation.TrustedUI).Principal()
	var pending [maxEvidenceWindowIntents]*evidenceWindowIntent
	for j := range pending {
		pending[j] = reserveTestEvidenceWindowIntent(t.Context(), t, &r, p, evidence.Route{PluginID: "ledger", ConnectionID: strconv.Itoa(j)}, "view")
	}
	defer func() {
		for _, i := range pending[1:] {
			i.abort()
		}
	}()
	first := pending[0]
	r.close(p, first.key.owner.route, first.key.token)
	_, err := r.reserve(t.Context(), p, evidence.Route{PluginID: "ledger", ConnectionID: "extra"}, "new-view")
	require.ErrorIs(t, err, errEvidenceWindowIntentBusy, "canceled lookup can still be running")
	first.abort()
	i := reserveTestEvidenceWindowIntent(t.Context(), t, &r, p, first.key.owner.route, "new-view")
	defer i.abort()
}

func TestEvidenceWindowIntentInstalledViewHasIndependentHardTTL(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var r evidenceWindowIntents
		p := invocation.NewScope(invocation.TrustedUI).Principal()
		route := evidence.Route{PluginID: "ledger", ConnectionID: "north"}
		caller, stopCaller := context.WithCancel(t.Context())
		defer stopCaller()
		i := reserveTestEvidenceWindowIntent(caller, t, &r, p, route, "view")
		time.Sleep(evidenceWindowPendingTTL / 2)
		var view context.Context
		var retire context.CancelFunc
		err := i.install(func(life context.Context, stop context.CancelFunc) error {
			view, retire = life, stop
			return nil
		})
		require.NoError(t, err)
		defer retire()
		i.abort()
		stopCaller()
		time.Sleep(evidenceWindowApprovalTTL - time.Nanosecond)
		require.NoError(t, view.Err(), "pending or caller deadline leaked into the installed view")
		time.Sleep(time.Nanosecond)
		<-view.Done()
		require.ErrorIs(t, view.Err(), context.DeadlineExceeded)
	})
}

func TestEvidenceWindowIntentFailedInstallCancelsPermit(t *testing.T) {
	var r evidenceWindowIntents
	p := invocation.NewScope(invocation.TrustedUI).Principal()
	route := evidence.Route{PluginID: "ledger", ConnectionID: "north"}
	i := reserveTestEvidenceWindowIntent(t.Context(), t, &r, p, route, "view")
	defer i.abort()
	var view context.Context
	bindError := errors.New("binding unavailable")
	err := i.install(func(life context.Context, _ context.CancelFunc) error {
		view = life
		return bindError
	})
	require.ErrorIs(t, err, bindError)
	require.ErrorIs(t, view.Err(), context.Canceled)
}
