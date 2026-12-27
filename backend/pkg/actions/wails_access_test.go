package actions

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// accessController answers a provider access question and counts every path that could change
// something. The embedded interface is nil, so any other method panics.
type accessController struct {
	wailsController
	asks   atomic.Int32
	writes atomic.Int32
	target Target
	ids    []string
	answer []resourcev2.ActionAccess
}

func (c *accessController) Access(_ context.Context, target Target, ids []string) ([]resourcev2.ActionAccess, ActionObservation, error) {
	c.asks.Add(1)
	c.target, c.ids = target, ids
	return c.answer, ActionObservation{}, nil
}

func (c *accessController) Action(context.Context, string, resourcev2.ActionRequest) (resourcev2.Value, error) {
	c.writes.Add(1)
	return resourcev2.Value{}, nil
}

const wailsAccessBody = `{"reference":{"address":{"provider":"native","authority":"bound","type":"widgets","scope":[],"id":"one"}},"actions":["restart","scale"]}`

func TestWailsAccessAnswersAClosedArrayForAWindowAndRunsNothing(t *testing.T) {
	controller := &accessController{answer: []resourcev2.ActionAccess{
		{Action: "restart", State: resourcev2.AccessDenied, Reason: "Your role cannot restart widgets."},
		{Action: "scale", State: resourcev2.AccessAllowed},
	}}
	service, ctx, _ := newWailsLaneFixture(t, controller)
	encoded, err := service.Access(ctx, "p1", "conn-1", wailsAccessBody)
	require.NoError(t, err)
	require.JSONEq(t, `[{"action":"restart","state":"denied","reason":"Your role cannot restart widgets."},{"action":"scale","state":"allowed"}]`, encoded)
	require.Equal(t, "p1", controller.target.PluginID)
	require.Equal(t, "conn-1", controller.target.Route.Connection)
	require.Equal(t, "one", controller.target.Reference.Address.ID)
	require.Equal(t, []string{"restart", "scale"}, controller.ids)
	require.EqualValues(t, 1, controller.asks.Load())
	require.Zero(t, controller.writes.Load())
}

func TestWailsAccessAnswersAnEmptyArrayWhenNoActionDeclaresTheArm(t *testing.T) {
	controller := &accessController{answer: []resourcev2.ActionAccess{}}
	service, ctx, _ := newWailsLaneFixture(t, controller)
	encoded, err := service.Access(ctx, "p1", "conn-1", wailsAccessBody)
	require.NoError(t, err)
	require.Equal(t, `[]`, encoded)
}

func TestWailsAccessRefusesEveryCallerButAnAuthenticatedWindow(t *testing.T) {
	controller := &accessController{}
	service, window, _ := newWailsLaneFixture(t, controller)
	page := window.Value(application.WindowKey)
	for name, ctx := range map[string]context.Context{
		"no caller":  t.Context(),
		"host":       invocation.HostContext(t.Context()),
		"agent":      invocation.ForAgent("session-1").Context(t.Context()),
		"plugin":     invocation.ForPlugin("p1").Context(t.Context()),
		"automation": invocation.ForAutomation(invocation.NewGrantHandle("grant-0001", "p1", "conn-1")).Context(t.Context()),
		"unknown window": invocation.WithNativeWindowID(
			context.WithValue(invocation.HostContext(t.Context()), application.WindowKey, page), 17),
	} {
		t.Run(name, func(t *testing.T) {
			// A refusal comes before the request is read, so malformed text proves the order.
			encoded, err := service.Access(ctx, "p1", "conn-1", `malformed JSON`)
			require.Equal(t, "FORBIDDEN", requireActionBindingFailure(t, err).Code)
			require.Empty(t, encoded)
		})
	}
	require.Zero(t, controller.asks.Load())
}

// Access admits exactly the callers Run admits, through the same gate (Service.admit): a native window, and an
// authenticated server-mode browser page. Run does not require a host-created window, so neither does Access. Every other
// caller, and a page of another document, is refused by both with the same class, before the request is read.
func TestWailsAccessAdmitsExactlyTheCallersRunAdmits(t *testing.T) {
	controller := &accessController{answer: []resourcev2.ActionAccess{}}
	synctest.Test(t, func(t *testing.T) {
		nativeService, native, _ := newWailsLaneFixture(t, controller)
		const sweep = time.Millisecond
		page := &wailsTestPage{id: 1, client: "browser-document"}
		var socket atomic.Pointer[wailsTestPage]
		socket.Store(page)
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
		browserService := NewService(controller, invocation.NewAuthenticatedWindows(realm), nil, NewHostCatalog())
		browser := invocation.WithPage(context.WithValue(t.Context(), application.WindowKey, page), page.client)
		for _, tc := range []struct {
			name     string
			service  *Service
			ctx      context.Context
			admitted bool
		}{
			{"native window", nativeService, native, true},
			{"browser page", browserService, browser, true},
			{"page of another document", browserService, invocation.WithPage(browser, "foreign-document"), false},
			{"no caller", nativeService, t.Context(), false},
			{"host", nativeService, invocation.HostContext(t.Context()), false},
			{"agent", nativeService, invocation.ForAgent("session-1").Context(t.Context()), false},
			{"plugin", nativeService, invocation.ForPlugin("p1").Context(t.Context()), false},
			{"automation", nativeService, invocation.ForAutomation(invocation.NewGrantHandle("grant-0001", "p1", "conn-1")).Context(t.Context()), false},
		} {
			// Malformed text: an admitted caller fails at decoding, a refused one before it.
			_, runErr := tc.service.Run(tc.ctx, "p1", laneUnary, `malformed JSON`)
			_, accessErr := tc.service.Access(tc.ctx, "p1", "conn-1", `malformed JSON`)
			run, access := requireActionBindingFailure(t, runErr), requireActionBindingFailure(t, accessErr)
			require.Equal(t, run.Code, access.Code, tc.name)
			require.Equal(t, !tc.admitted, run.Code == "FORBIDDEN", tc.name)
		}
	})
	require.Zero(t, controller.asks.Load())
}

// The request is read strictly and within the SDK's bound, and what it cannot name is refused before any plugin is asked.
func TestWailsAccessRefusesARequestNoPluginShouldSee(t *testing.T) {
	controller := &accessController{}
	service, ctx, _ := newWailsLaneFixture(t, controller)
	reference := `"reference":{"address":{"provider":"native","authority":"bound","type":"widgets","scope":[],"id":"one"}}`
	for name, tc := range map[string]struct{ connection, body string }{
		"unknown member":   {"conn-1", `{` + reference + `,"actions":["a"],"input":{}}`},
		"a null member":    {"conn-1", `{` + reference + `,"actions":null}`},
		"no actions":       {"conn-1", `{` + reference + `,"actions":[]}`},
		"repeated action":  {"conn-1", `{` + reference + `,"actions":["a","a"]}`},
		"too many actions": {"conn-1", `{` + reference + `,"actions":[` + strings.TrimSuffix(strings.Repeat(`"x",`, 33), ",") + `]}`},
		"duplicate key":    {"conn-1", `{` + reference + `,"actions":["a"],"actions":["b"]}`},
		"no connection":    {"", `{` + reference + `,"actions":["a"]}`},
		"not JSON":         {"conn-1", `nope`},
		"oversize":         {"conn-1", `{` + reference + `,"actions":["` + strings.Repeat("a", resourcev2.MaxActionAccessBytes) + `"]}`},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := service.Access(ctx, "p1", tc.connection, tc.body)
			require.Error(t, err)
			require.NotNil(t, requireActionBindingFailure(t, err))
		})
	}
	require.Zero(t, controller.asks.Load())
}
