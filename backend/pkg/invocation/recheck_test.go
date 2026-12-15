package invocation

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"
)

func TestRecheckUsesExactTypeTargetAndOriginalPrincipal(t *testing.T) {
	owner := NewScope(KindWindow)
	scope := map[string]string{"query-scope": `[{"dimension":"namespace","match":"oneOf","values":["selected"]}]`}
	target := Target{Provider: "plugin", Connection: "route", ResourceType: "objects", Object: "", Action: "apply", Scope: scope}
	var attempts int
	boundary := NewBoundary(AuthorizeFunc(func(principal Principal, operation string, actual Target) error {
		attempts++
		require.Equal(t, owner.Principal(), principal)
		require.Equal(t, "resource.Action", operation)
		require.Equal(t, target, actual)
		actual.Scope["query-scope"] = "authorizer cannot retarget the request"
		if attempts > 1 {
			return errors.New("selection access revoked")
		}
		return nil
	}))
	ctx, err := boundary.Admit(owner.Context(t.Context()), "resource.Action", target)
	require.NoError(t, err)
	request, ok := FromContext(ctx)
	require.True(t, ok)
	require.Error(t, Recheck(NewScope(KindWindow).Context(ctx)))
	require.Equal(t, 1, attempts)
	require.Error(t, Recheck(ctx))
	require.Equal(t, 2, attempts)
	retained, ok := FromContext(ctx)
	require.True(t, ok)
	require.Equal(t, request.ID(), retained.ID())
	require.Equal(t, target, retained.Target())
}

func TestRecheckRejectsRetiredWindowBeforeRetirementCallbacksFinish(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	closed := make(chan struct{})
	realm := NewWindowRealm(func(string) { close(entered); <-release })
	window := &realmWindow{id: 1}
	boundary := NewBoundary(nil)
	ctx, err := boundary.Admit(realm.Context(realmWindowContext(window)), "resource.Mutate", Target{Object: "object"})
	require.NoError(t, err)
	request, ok := FromContext(ctx)
	require.True(t, ok)
	go func() {
		window.onClose(nil)
		close(closed)
	}()
	defer func() { close(release); <-closed }()
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("window retirement did not start")
	}
	require.ErrorIs(t, request.Principal().WindowLifetime().Err(), context.Canceled)
	require.ErrorIs(t, Recheck(ctx), context.Canceled)
}

type recheckBrowserWindow struct {
	realmWindow
}

func (*recheckBrowserWindow) ClientID() string { return "browser-page" }

func TestRecheckRejectsReplacedBrowserSocketBeforeSweep(t *testing.T) {
	first := &recheckBrowserWindow{realmWindow: realmWindow{id: 1}}
	var current atomic.Pointer[recheckBrowserWindow]
	current.Store(first)
	realm := NewWindowRealm(nil, WithPageSweep(func(string) application.Window { return current.Load() }, time.Hour))
	scope, err := realm.AdmitWindow(first)
	require.NoError(t, err)
	realm.sweeper.Stop()
	ctx, err := NewBoundary(nil).Admit(scope.Context(t.Context()), "resource.Action", Target{Action: "confirm"})
	require.NoError(t, err)
	require.NoError(t, Recheck(ctx))
	current.Store(&recheckBrowserWindow{realmWindow: realmWindow{id: 2}})
	require.ErrorIs(t, Recheck(ctx), context.Canceled)
	realm.sweep()
	require.ErrorIs(t, scope.Principal().WindowLifetime().Err(), context.Canceled)
}
