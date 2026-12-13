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
	"github.com/wailsapp/wails/v3/pkg/events"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	sdkactivity "github.com/omniviewdev/plugin-sdk/pkg/activity"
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
		service := NewService(&wailsLaneController{Hub: hub}, invocation.NewAuthenticatedWindows(realm))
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
		for _, lane := range []string{laneUnary, laneBulk, laneRetry, laneDelete, laneCommand} {
			_, err = service.Run(stale, "p1", lane, `{"invalid":"not dispatched"}`)
			requireActionBindingCode(t, err, "UNAVAILABLE")
		}
		_, err = service.Attach(stale, "old-handle")
		requireActionBindingCode(t, err, "UNAVAILABLE")
		requireActionBindingCode(t, service.Cancel(stale, "old-handle"), "UNAVAILABLE")

		selected, err := service.Get(pageCall(second), "p1", route, "opaque", "restart")
		require.NoError(t, err)
		require.Equal(t, encoded, selected)
	})
}

type wailsTestNativePage struct {
	application.Window
}

func (*wailsTestNativePage) ID() uint { return 7 }

func (*wailsTestNativePage) OnWindowEvent(events.WindowEventType, func(*application.WindowEvent)) func() {
	return func() {}
}

type wailsLaneController struct {
	*Hub
	bulk   func(context.Context, string, BulkRequest) (sdkactivity.Record, error)
	retry  func(context.Context, string, RetryRequest) (sdkactivity.Record, error)
	delete func(context.Context, string, DeleteBatchRequest) (DeleteBatchResult, error)
}

func (c *wailsLaneController) RunBulk(ctx context.Context, pluginID string, input BulkRequest) (sdkactivity.Record, error) {
	return c.bulk(ctx, pluginID, input)
}

func (c *wailsLaneController) RetryAction(ctx context.Context, pluginID string, input RetryRequest) (sdkactivity.Record, error) {
	return c.retry(ctx, pluginID, input)
}

func (c *wailsLaneController) RunDeleteBatch(ctx context.Context, pluginID string, input DeleteBatchRequest) (DeleteBatchResult, error) {
	return c.delete(ctx, pluginID, input)
}

func newWailsLaneFixture(t *testing.T, controller *wailsLaneController) (*Service, context.Context, invocation.Principal) {
	t.Helper()
	window := &wailsTestNativePage{Window: nil}
	realm := invocation.NewWindowRealm(nil, invocation.WithNativeWindowCreation(func(register func(application.Window)) {
		register(window)
	}))
	windows := invocation.NewAuthenticatedWindows(realm)
	ctx := invocation.WithNativeWindowID(context.WithValue(t.Context(), application.WindowKey, window), window.ID())
	_, scope, err := windows.AdmitCaller(ctx)
	require.NoError(t, err)
	return NewService(controller, windows), ctx, scope.Principal()
}

func TestWailsRunRejectsUntrustedLaneArguments(t *testing.T) {
	const action = `{"action":"restart","input":{"kind":"null"}}`
	service, ctx, _ := newWailsLaneFixture(t, &wailsLaneController{})
	tests := []struct{ name, lane, encoded string }{
		{"unknown lane", "other", `{}`},
		{"tracked plugin mismatch", laneTracked, `{"pluginID":"other","request":` + action + `,"presentation":{}}`},
		{"tracked parent spoof", laneTracked, `{"pluginID":"p1","request":` + action + `,"presentation":{},"parentId":"someone-else"}`},
		{"tracked parent null", laneTracked, `{"pluginID":"p1","request":` + action + `,"presentation":{},"parentId":null}`},
		{"bulk approval", laneBulk, `{"requests":[` + action + `],"approved":true}`},
		{"bulk caller parent", laneBulk, `{"requests":[` + action + `],"parentId":"spoofed"}`},
		{"bulk duplicate key", laneBulk, `{"requests":[],"requests":[` + action + `]}`},
		{"bulk case alias", laneBulk, `{"requests":[],"Requests":[` + action + `]}`},
		{"bulk nested authority bypass", laneBulk, `{"requests":[{"action":"restart","input":{"kind":"null"},"approver":"spoofed"}]}`},
		{"bulk null", laneBulk, `null`},
		{"bulk trailing value", laneBulk, `{"requests":[` + action + `]} {}`},
		{"retry caller actor", laneRetry, `{"request":` + action + `,"retryOf":"prior","actor":"you"}`},
		{"retry caller parent", laneRetry, `{"request":` + action + `,"retryOf":"prior","parentId":"spoofed"}`},
		{"retry duplicate field", laneRetry, `{"request":` + action + `,"retryOf":"before","retryOf":"after"}`},
		{"retry missing source", laneRetry, `{"request":` + action + `}`},
		{"delete caller approval", laneDelete, `{"route":{"connection":"c"},"targets":[],"approved":true}`},
		{"delete caller options", laneDelete, `{"route":{"connection":"c"},"targets":[],"options":{"force":true}}`},
		{"delete duplicate route", laneDelete, `{"route":{"connection":"c"},"route":{"connection":"other"},"targets":[]}`},
		{"delete missing targets", laneDelete, `{"route":{"connection":"c"}}`},
		{"delete null route", laneDelete, `{"route":null,"targets":[]}`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			result, err := service.Run(ctx, "p1", test.lane, test.encoded)
			requireActionBindingCode(t, err, "INVALID_REQUEST")
			require.Empty(t, result)
		})
	}
}

func TestWailsRunAdmitsCallerBeforeDecodingNewLanes(t *testing.T) {
	service, ctx, _ := newWailsLaneFixture(t, &wailsLaneController{})
	for _, lane := range []string{laneBulk, laneRetry, laneDelete, laneCommand} {
		t.Run(lane, func(t *testing.T) {
			page := ctx.Value(application.WindowKey)
			fallback := context.WithValue(invocation.HostContext(t.Context()), application.WindowKey, page)
			result, err := service.Run(fallback, "p1", lane, `malformed JSON`)
			requireActionBindingCode(t, err, "FORBIDDEN")
			require.Empty(t, result)

			wrong := invocation.WithNativeWindowID(ctx, 17)
			result, err = service.Run(wrong, "p1", lane, `malformed JSON`)
			requireActionBindingCode(t, err, "FORBIDDEN")
			require.Empty(t, result)
		})
	}
}
