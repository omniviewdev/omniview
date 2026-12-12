package actions

import (
	"context"
	"encoding/json"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

type wailsTestPage struct {
	application.Window
	id     uint
	client string
}

func (p *wailsTestPage) ID() uint         { return p.id }
func (p *wailsTestPage) ClientID() string { return p.client }

func requireActionBindingCode(t *testing.T, err error, code string) {
	t.Helper()
	var app *apperror.AppError
	require.ErrorAs(t, err, &app)
	require.Equal(t, code, app.Code)
	require.NotEmpty(t, app.RequestID)
}

func TestWailsActionsFenceBrowserReconnect(t *testing.T) {
	hub := newDiagnosticHub(t, nil)
	synctest.Test(t, func(t *testing.T) {
		const sweep = time.Millisecond
		first := &wailsTestPage{id: 1, client: "browser-document"}
		second := &wailsTestPage{id: 2, client: first.client}
		var socket atomic.Pointer[wailsTestPage]
		socket.Store(first)
		realm := invocation.NewWindowRealm(nil, invocation.WithPageSweep(func(client string) application.Window {
			if current := socket.Load(); current != nil && current.client == client {
				return current
			}
			return nil
		}, sweep))
		defer func() {
			socket.Store(nil)
			time.Sleep(3 * sweep)
			synctest.Wait()
		}()
		service := NewService(hub, invocation.NewAuthenticatedWindows(realm))
		route := resourcev2.AccessRoute{Connection: "conn-1"}
		pageCall := func(page *wailsTestPage) context.Context {
			return invocation.WithPage(context.WithValue(t.Context(), application.WindowKey, page), page.client)
		}
		get := func(ctx context.Context) error {
			_, err := service.Get(ctx, "p1", route, "opaque", "restart")
			return err
		}

		exact := pageCall(first)
		encoded, err := service.Get(exact, "p1", route, "opaque", "restart")
		require.NoError(t, err)
		var descriptor sdkaction.Descriptor
		require.NoError(t, json.Unmarshal([]byte(encoded), &descriptor))
		require.Equal(t, "Restart", descriptor.Label)
		requireActionBindingCode(t, get(invocation.WithPage(exact, "foreign-document")), "FORBIDDEN")

		socket.Store(second)
		// Wails can select the old socket while a browser document is reconnecting.
		stale := invocation.HostContext(exact)
		_, err = service.List(stale, "p1", route, "opaque")
		requireActionBindingCode(t, err, "UNAVAILABLE")
		requireActionBindingCode(t, get(stale), "UNAVAILABLE")
		_, err = service.Run(stale, "p1", laneUnary, `{"invalid":"not dispatched"}`)
		requireActionBindingCode(t, err, "UNAVAILABLE")
		_, err = service.Attach(stale, "old-handle")
		requireActionBindingCode(t, err, "UNAVAILABLE")
		requireActionBindingCode(t, service.Cancel(stale, "old-handle"), "UNAVAILABLE")

		selected, err := service.Get(pageCall(second), "p1", route, "opaque", "restart")
		require.NoError(t, err)
		require.Equal(t, encoded, selected)
	})
}
