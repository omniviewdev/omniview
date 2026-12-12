package resource

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

type inventoryBindingWindow struct {
	application.Window
	id      uint
	onClose func(*application.WindowEvent)
}

func (w *inventoryBindingWindow) ID() uint { return w.id }
func (w *inventoryBindingWindow) OnWindowEvent(_ events.WindowEventType, callback func(*application.WindowEvent)) func() {
	w.onClose = callback
	return func() {}
}

type inventoryBindingPage struct {
	inventoryBindingWindow
	client string
}

func (p *inventoryBindingPage) ClientID() string { return p.client }
func (*inventoryBindingPage) OnWindowEvent(events.WindowEventType, func(*application.WindowEvent)) func() {
	return func() {}
}

func TestEstateInventoryBindingFencesWindowLifetime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const sweep = time.Millisecond
		var current atomic.Pointer[inventoryBindingPage]
		realm := invocation.NewWindowRealm(nil, invocation.WithPageSweep(func(string) application.Window {
			if page := current.Load(); page != nil {
				return page
			}
			return nil
		}, sweep))
		windows := invocation.NewAuthenticatedWindows(realm)
		boundary := invocation.NewBoundary(nil)
		var activeMu sync.Mutex
		active := make(map[string]context.Context)
		activeContext := func(owner string) context.Context {
			activeMu.Lock()
			defer activeMu.Unlock()
			return active[owner]
		}
		activeCount := func() int {
			activeMu.Lock()
			defer activeMu.Unlock()
			return len(active)
		}
		binding := NewEstateInventoryBinding(windows, func(ctx context.Context) (func(), error) {
			admitted, err := boundary.Admit(ctx, "resource.AttachEstateInventory", invocation.Target{})
			if err != nil {
				return nil, err
			}
			request, _ := invocation.FromContext(admitted)
			owner := request.Principal().Owner()
			activeMu.Lock()
			defer activeMu.Unlock()
			require.NotContains(t, active, owner, "a repeated attach must not restart its scan")
			active[owner] = ctx
			return func() {
				activeMu.Lock()
				delete(active, owner)
				activeMu.Unlock()
			}, nil
		})
		attach := func(ctx context.Context) {
			t.Helper()
			retry, err := binding.AttachEstateInventory(ctx)
			require.NoError(t, err)
			require.False(t, retry)
		}
		window := &inventoryBindingWindow{id: 1}
		fallback := context.WithValue(t.Context(), application.WindowKey, window)
		retry, err := binding.AttachEstateInventory(fallback)
		require.Error(t, err)
		require.False(t, retry, "an unmarked fallback is not an authenticated or pending document")
		retry, err = binding.AttachEstateInventory(invocation.WithPage(fallback, "browser"))
		require.NoError(t, err)
		require.True(t, retry, "a recognized document can retry once its own socket is registered")
		require.Zero(t, activeCount(), "a browser fallback cannot start native inventory")

		nativeCall := invocation.WithNativeWindowID(fallback, window.ID())
		call, finish := context.WithCancel(nativeCall)
		attach(call)
		owner := realm.ScopeForWindow(window).Principal().Owner()
		finish()
		owned := activeContext(owner)
		require.NotNil(t, owned)
		require.NoError(t, owned.Err(), "returning from the binding must not cancel window inventory")
		attach(nativeCall)
		window.onClose(nil)
		require.Zero(t, activeCount(), "native close must detach the window's inventory")

		first := &inventoryBindingPage{inventoryBindingWindow: inventoryBindingWindow{id: 2}, client: "browser"}
		second := &inventoryBindingPage{inventoryBindingWindow: inventoryBindingWindow{id: 3}, client: "browser"}
		pageCall := func(page *inventoryBindingPage) context.Context {
			return invocation.WithPage(context.WithValue(t.Context(), application.WindowKey, page), page.client)
		}
		current.Store(first)
		attach(pageCall(first))
		firstOwner := realm.ScopeForWindow(first).Principal().Owner()
		require.NotNil(t, activeContext(firstOwner))
		current.Store(second)
		attach(pageCall(second))
		secondOwner := realm.ScopeForWindow(second).Principal().Owner()
		require.Nil(t, activeContext(firstOwner), "a reconnected document retires its old research lane")
		retry, err = binding.AttachEstateInventory(pageCall(first))
		require.NoError(t, err)
		require.True(t, retry, "a late call from the old socket cannot replace the new owner")
		require.NotNil(t, activeContext(secondOwner))
		current.Store(nil)
		time.Sleep(3 * sweep)
		synctest.Wait()
		require.Zero(t, activeCount(), "a closed browser page retires without a native closing event")
	})
}

func TestEstateInventoryBindingRetriesOnlyPendingSetup(t *testing.T) {
	realm := invocation.NewWindowRealm(nil)
	windows := invocation.NewAuthenticatedWindows(realm)
	pending := true
	binding := NewEstateInventoryBinding(windows, func(context.Context) (func(), error) {
		if pending {
			return nil, ErrInventorySetupPending
		}
		return nil, ErrInventoryDisabled
	})
	window := &inventoryBindingWindow{id: 1}
	ctx := invocation.WithNativeWindowID(context.WithValue(t.Context(), application.WindowKey, window), window.ID())
	retry, err := binding.AttachEstateInventory(ctx)
	require.NoError(t, err)
	require.True(t, retry, "setup still in flight asks an authenticated window to retry")
	pending = false
	retry, err = binding.AttachEstateInventory(ctx)
	require.NoError(t, err)
	require.False(t, retry, "disabled setup is terminal")
	window.onClose(nil)
}
