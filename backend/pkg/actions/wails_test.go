package actions

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/uuid"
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
	require.Equal(t, code, requireActionBindingFailure(t, err).Code)
}

func requireActionBindingFailure(t *testing.T, err error) *apperror.AppError {
	t.Helper()
	var app *apperror.AppError
	require.ErrorAs(t, err, &app)
	require.NotEmpty(t, app.RequestID)
	return app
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
		service := NewService(&wailsLaneController{Hub: hub, bulk: nil, retry: nil, delete: nil, withdrawDelete: nil, command: nil}, invocation.NewAuthenticatedWindows(realm), nil, NewHostCatalog())
		route := CatalogRoute{Connection: "conn-1"}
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
		_, err = service.ListPinned(stale, "p1", route, "opaque")
		requireActionBindingCode(t, err, "UNAVAILABLE")
		requireActionBindingCode(t, get(stale), "UNAVAILABLE")
		for _, lane := range []string{laneUnary, laneBulk, laneRetry, laneDelete, laneDeleteWithdraw, laneApply, laneCommand} {
			_, err = service.Run(stale, "p1", lane, `{"invalid":"not dispatched"}`)
			requireActionBindingCode(t, err, "UNAVAILABLE")
		}
		// A start that is not admitted says that nothing was sent: the window takes one without that word for a lost answer.
		for _, lane := range []string{laneTracked, laneBulk, laneRetry} {
			_, err = service.Run(stale, "p1", lane, `{}`)
			require.True(t, requireActionBindingFailure(t, err).NotDispatched, lane)
		}
		_, err = service.Attach(stale, "old-handle")
		requireActionBindingCode(t, err, "UNAVAILABLE")
		requireActionBindingCode(t, service.Cancel(stale, "old-handle"), "UNAVAILABLE")

		selected, err := service.Get(pageCall(second), "p1", route, "opaque", "restart")
		require.NoError(t, err)
		require.Equal(t, encoded, selected)
	})
}

func TestWailsCatalogRouteRejectsAmbiguousJSON(t *testing.T) {
	for _, encoded := range []string{
		`null`,
		`{}`,
		`{"connection":null}`,
		`{"connection":0}`,
		`{"Connection":""}`,
		`{"connection":"","connection":"conn-1"}`,
		`{"connection":"","Connection":"conn-1"}`,
		`{"connection":"","authority":"spoofed"}`,
	} {
		t.Run(encoded, func(t *testing.T) {
			var route CatalogRoute
			require.Error(t, json.Unmarshal([]byte(encoded), &route))
		})
	}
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
	bulk           func(context.Context, string, BulkRequest) (sdkactivity.Record, error)
	retry          func(context.Context, string, RetryRequest) (sdkactivity.Record, error)
	delete         func(context.Context, string, DeleteBatchRequest) (DeleteBatchResult, error)
	apply          func(context.Context, string, ApplyRequest) (sdkactivity.Record, error)
	create         func(context.Context, string, CreateRequest) (CreateAnswer, error)
	withdrawDelete func(context.Context, string, string) (bool, error)
	command        func(context.Context, string, CommandRequest) (bool, error)
}

func (c *wailsLaneController) RunCreate(ctx context.Context, pluginID string, input CreateRequest) (CreateAnswer, error) {
	return c.create(ctx, pluginID, input)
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

func (c *wailsLaneController) RunApply(ctx context.Context, pluginID string, input ApplyRequest) (sdkactivity.Record, error) {
	return c.apply(ctx, pluginID, input)
}

// RunPlanned is not on any lane of these tests; planned_test.go drives the hub's.
func (c *wailsLaneController) PlannedForm(context.Context, string, resourcev2.ActionRequest) (resourcev2.Value, error) {
	return resourcev2.Value{}, nil
}

func (c *wailsLaneController) RunPlanned(context.Context, string, resourcev2.ActionRequest) (PlannedOutcome, error) {
	return PlannedOutcome{}, resourcev2.NewError("UNSUPPORTED", "The fixture plans nothing.")
}

// PreviewApply is not on any lane of these tests; applyCountingController answers it.
func (c *wailsLaneController) PreviewApply(context.Context, string, resourcev2.ActionRequest) (ApplyPreview, error) {
	return ApplyPreview{}, resourcev2.NewError("UNSUPPORTED", "The fixture previews no apply.")
}

func (c *wailsLaneController) WithdrawDelete(ctx context.Context, pluginID, token string) (bool, error) {
	return c.withdrawDelete(ctx, pluginID, token)
}

func (c *wailsLaneController) ConfirmExtensionCommand(ctx context.Context, _ invocation.AuthenticatedWindows, _ CommandResolver, pluginID string, input CommandRequest) (bool, error) {
	return c.command(ctx, pluginID, input)
}

func newWailsLaneFixture(t *testing.T, controller wailsController) (*Service, context.Context, invocation.Principal) {
	t.Helper()
	window := &wailsTestNativePage{Window: nil}
	realm := invocation.NewWindowRealm(nil, invocation.WithNativeWindowCreation(func(register func(application.Window)) {
		register(window)
	}))
	windows := invocation.NewAuthenticatedWindows(realm)
	ctx := invocation.WithNativeWindowID(context.WithValue(t.Context(), application.WindowKey, window), window.ID())
	_, scope, err := windows.AdmitCaller(ctx)
	require.NoError(t, err)
	return NewService(controller, windows, nil, NewHostCatalog()), ctx, scope.Principal()
}

const wailsTestActionJSON = `{"action":"restart","input":{"kind":"int64","value":"9007199254740993"}}`
const wailsTestCommandJSON = `{"point":"owner/point@1","offer":"p1/command","ownerGeneration":"g1","contributorGeneration":"g2","target":{"subject":"deployment","scopeKey":"selected"},"input":{"count":9007199254740993}}`
const wailsTestDeleteReferenceJSON = `{"address":{"provider":"native","authority":"bound","type":"objects","scope":[],"id":"opaque"}}`
const wailsTestApplyJSON = `{"route":{"connection":"conn-1"},"reference":` + wailsTestDeleteReferenceJSON +
	`,"input":{"kind":"map","value":{"object":{"kind":"map","value":{}},"expectedRevision":{"kind":"string","value":"r1"}}}}`

func wailsTestDeleteToken() string {
	return strconv.FormatInt(time.Now().UnixMilli(), 10) + "." + uuid.NewString()
}

// A start is answered before anything is sent, and every failure it returns says so: the window takes one without that word for a lost answer.
func TestAStartThatFailsSaysNothingWasSent(t *testing.T) {
	// A start whose request the host cannot read sent nothing either.
	unread, window, _ := newWailsLaneFixture(t, &wailsLaneController{})
	for _, lane := range []string{laneTracked, laneBulk, laneRetry} {
		_, err := unread.Run(window, "p1", lane, `{"invalid":true}`)
		var problem *apperror.AppError
		require.ErrorAs(t, err, &problem, lane)
		require.True(t, problem.NotDispatched, lane)
	}
	refused := func() error { return resourcev2.NewError("UNAVAILABLE", "not reachable") }
	service, ctx, _ := newWailsLaneFixture(t, &wailsLaneController{
		bulk: func(context.Context, string, BulkRequest) (sdkactivity.Record, error) {
			return sdkactivity.Record{}, refused()
		},
		retry: func(context.Context, string, RetryRequest) (sdkactivity.Record, error) {
			return sdkactivity.Record{}, refused()
		},
	})

	for lane, request := range map[string]string{
		laneBulk:  `{"requests":[` + wailsTestActionJSON + `]}`,
		laneRetry: `{"request":` + wailsTestActionJSON + `,"retryOf":"prior"}`,
	} {
		_, err := service.Run(ctx, "p1", lane, request)
		var problem *apperror.AppError
		require.ErrorAs(t, err, &problem, lane)
		require.True(t, problem.NotDispatched, lane)
	}
}

// A page reads the flag as a refusal before anything was sent, on whichever of its run lanes the call was not admitted.
func TestAPageRunThatIsNotAdmittedSaysNothingWasSent(t *testing.T) {
	service, ctx, _ := newWailsLaneFixture(t, &wailsLaneController{})
	ctx, cancel := context.WithCancel(ctx)
	cancel()
	for _, lane := range []string{laneRun, laneFront} {
		_, err := service.RunAsking(ctx, "p1", lane, wailsTestActionJSON)
		require.True(t, requireActionBindingFailure(t, err).NotDispatched, lane)
	}
}

func TestRunOriginCannotBeSuppliedThroughAnyWindowLane(t *testing.T) {
	service, ctx, _ := newWailsLaneFixture(t, &wailsLaneController{})
	origin, marshalErr := json.Marshal(fixtureOrigin())
	require.NoError(t, marshalErr)
	const unknown = "Unknown resource action field."
	const action = wailsTestActionJSON
	for _, field := range []string{"origin", "context"} {
		inject := func(request string) string {
			return strings.TrimSuffix(request, "}") + `,"` + field + `":` + string(origin) + `}`
		}
		domain := "unknown domain DTO field: " + field
		for _, test := range []struct{ lane, request, message string }{
			{laneUnary, inject(action), domain},
			{laneStream, inject(action), domain},
			{laneTracked, inject(`{"pluginID":"p1","request":` + action + `,"presentation":{"title":"Repair"}}`), unknown},
			{laneBulk, inject(`{"requests":[` + action + `]}`), unknown},
			{laneRetry, inject(`{"request":` + action + `,"retryOf":"prior"}`), unknown},
			{laneDelete, inject(laneRequestJSON(wailsTestDeleteToken())), unknown},
			{laneApply, inject(wailsTestApplyJSON), unknown},
			{laneCommand, inject(wailsTestCommandJSON), unknown},
			{laneTracked, `{"pluginID":"p1","request":` + inject(action) + `,"presentation":{"title":"Repair"}}`, domain},
			{laneBulk, `{"requests":[` + inject(action) + `]}`, domain},
			{laneRetry, `{"request":` + inject(action) + `,"retryOf":"prior"}`, domain},
		} {
			t.Run(test.lane+"/"+field, func(t *testing.T) {
				result, err := service.Run(ctx, "p1", test.lane, test.request)
				app := requireActionBindingFailure(t, err)
				require.Equal(t, "INVALID_REQUEST", app.Code)
				require.Equal(t, test.message, app.Detail)
				require.Equal(t, slices.Contains([]string{laneDelete, laneApply, laneTracked, laneBulk, laneRetry}, test.lane), app.NotDispatched)
				require.Empty(t, result)
			})
		}
	}
}

func TestWailsRunRejectsUntrustedLaneArguments(t *testing.T) {
	const action = wailsTestActionJSON
	token := wailsTestDeleteToken()
	service, ctx, _ := newWailsLaneFixture(t, &wailsLaneController{})
	tests := []struct{ name, lane, encoded string }{
		{"unknown lane", "other", `{}`},
		{"tracked plugin mismatch", laneTracked, `{"pluginID":"other","request":` + action + `,"presentation":{}}`},
		{"tracked parent spoof", laneTracked, `{"pluginID":"p1","request":` + action + `,"presentation":{},"parentId":"someone-else"}`},
		{"tracked parent null", laneTracked, `{"pluginID":"p1","request":` + action + `,"presentation":{},"parentId":null}`},
		{"tracked invalid catalog token", laneTracked, `{"pluginID":"p1","request":` + action + `,"presentation":{},"catalogToken":"invalid"}`},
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
		{"delete malformed JSON", laneDelete, `{"route":`},
		{"delete caller approval", laneDelete, `{"route":{"connection":"c"},"targets":[],"approved":true}`},
		{"delete caller options", laneDelete, `{"route":{"connection":"c"},"targets":[],"options":{"force":true}}`},
		{"delete duplicate route", laneDelete, `{"route":{"connection":"c"},"route":{"connection":"other"},"targets":[]}`},
		{"delete duplicate scope dimension", laneDelete, `{"route":{"connection":"c"},"targets":[{"reference":{"address":{"provider":"native","authority":"bound","type":"objects","scope":[{"dimension":"namespace","value":"a"},{"dimension":"namespace","value":"b"}],"id":"opaque"}}}]}`},
		{"delete missing targets", laneDelete, `{"route":{"connection":"c"}}`},
		{"delete null route", laneDelete, `{"route":null,"targets":[]}`},
		{"delete ambiguous revision", laneDelete, `{"route":{"connection":"conn-1"},"targets":[{"reference":` + wailsTestDeleteReferenceJSON + `,"expectedRevision":"v1","ExpectedRevision":"v2"}]}`},
		{"delete null revision", laneDelete, `{"route":{"connection":"conn-1"},"targets":[{"reference":` + wailsTestDeleteReferenceJSON + `,"expectedRevision":null}]}`},
		{"delete missing token", laneDelete, `{"route":{"connection":"c"},"targets":[]}`},
		{"apply malformed JSON", laneApply, `{"route":`},
		{"apply caller approval", laneApply, wailsTestApplyJSON[:len(wailsTestApplyJSON)-1] + `,"approved":true}`},
		{"apply caller operation id", laneApply, wailsTestApplyJSON[:len(wailsTestApplyJSON)-1] + `,"operationId":"op-1"}`},
		{"apply case alias", laneApply, wailsTestApplyJSON[:len(wailsTestApplyJSON)-1] + `,"Route":{"connection":"other"}}`},
		{"apply duplicate route", laneApply, `{"route":{"connection":"c"},"route":{"connection":"other"},"reference":` + wailsTestDeleteReferenceJSON + `,"input":{"kind":"null"}}`},
		{"apply missing input", laneApply, `{"route":{"connection":"conn-1"},"reference":` + wailsTestDeleteReferenceJSON + `}`},
		{"apply null reference", laneApply, `{"route":{"connection":"conn-1"},"reference":null,"input":{"kind":"null"}}`},
		{"delete withdrawal missing token", laneDeleteWithdraw, `{}`},
		{"delete withdrawal null token", laneDeleteWithdraw, `{"token":null}`},
		{"delete withdrawal case alias", laneDeleteWithdraw, `{"Token":"` + token + `"}`},
		{"delete withdrawal duplicate token", laneDeleteWithdraw, `{"token":"` + token + `","token":"replacement"}`},
		{"delete withdrawal caller owner", laneDeleteWithdraw, `{"token":"` + token + `","ownerId":"other-window"}`},
		{"delete withdrawal caller plugin", laneDeleteWithdraw, `{"token":"` + token + `","pluginID":"other-plugin"}`},
		{"command caller approval", laneCommand, wailsTestCommandJSON[:len(wailsTestCommandJSON)-1] + `,"approved":true}`},
		{"command ambiguous generation", laneCommand, wailsTestCommandJSON[:len(wailsTestCommandJSON)-1] + `,"OwnerGeneration":"g2"}`},
		{"command missing provenance", laneCommand, `{"point":"owner/point@1","offer":"p1/command","target":{"subject":"deployment","scopeKey":"selected"},"input":{}}`},
		{"command target caller permission", laneCommand, `{"point":"owner/point@1","offer":"p1/command","ownerGeneration":"g1","contributorGeneration":"g2","target":{"subject":"deployment","scopeKey":"selected","allowed":true},"input":{}}`},
		{"command null input", laneCommand, `{"point":"owner/point@1","offer":"p1/command","ownerGeneration":"g1","contributorGeneration":"g2","target":{"subject":"deployment","scopeKey":"selected"},"input":null}`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			result, err := service.Run(ctx, "p1", test.lane, test.encoded)
			app := requireActionBindingFailure(t, err)
			require.Equal(t, "INVALID_REQUEST", app.Code)
			switch test.lane {
			case laneDelete, laneApply:
				require.True(t, app.NotDispatched)
			case laneDeleteWithdraw:
				require.False(t, app.NotDispatched, "a malformed control request says nothing about the delete request")
			}
			require.Empty(t, result)
		})
	}
}

func TestWailsRunDispatchesWithWindowPrincipal(t *testing.T) {
	controller := &wailsLaneController{}
	service, ctx, principal := newWailsLaneFixture(t, controller)
	requireCaller := func(ctx context.Context, pluginID string) {
		t.Helper()
		admitted, err := invocation.NewBoundary(nil).Admit(ctx, "test.action", invocation.Target{})
		require.NoError(t, err)
		request, ok := invocation.FromContext(admitted)
		require.True(t, ok)
		require.Equal(t, principal, request.Principal())
		require.Equal(t, "p1", pluginID)
	}
	controller.bulk = func(ctx context.Context, pluginID string, input BulkRequest) (sdkactivity.Record, error) {
		requireCaller(ctx, pluginID)
		require.Len(t, input.Requests, 1)
		require.Equal(t, "9007199254740993", input.Requests[0].Input.Int)
		return sdkactivity.Record{ID: "bulk-parent"}, nil
	}
	controller.retry = func(ctx context.Context, pluginID string, input RetryRequest) (sdkactivity.Record, error) {
		requireCaller(ctx, pluginID)
		require.Equal(t, "prior", input.RetryOf)
		require.Equal(t, "9007199254740993", input.Request.Input.Int)
		return sdkactivity.Record{ID: "retry-attempt"}, nil
	}
	deleteToken := wailsTestDeleteToken()
	controller.delete = func(ctx context.Context, pluginID string, input DeleteBatchRequest) (DeleteBatchResult, error) {
		requireCaller(ctx, pluginID)
		require.Equal(t, "conn-1", input.Route.Connection)
		require.Len(t, input.Targets, 1)
		require.Equal(t, deleteToken, input.Token)
		return DeleteBatchResult{Record: sdkactivity.Record{ID: "delete-parent"}, Outcomes: nil}, nil
	}
	var answer bool
	controller.withdrawDelete = func(ctx context.Context, pluginID, token string) (bool, error) {
		requireCaller(ctx, pluginID)
		require.Equal(t, deleteToken, token)
		return true, nil
	}
	controller.command = func(ctx context.Context, pluginID string, input CommandRequest) (bool, error) {
		requireCaller(ctx, pluginID)
		require.Equal(t, "g2", input.ContributorGeneration)
		require.Equal(t, "selected", input.Target.ScopeKey)
		decoder := json.NewDecoder(bytes.NewReader(input.Input["count"]))
		decoder.UseNumber()
		var count any
		require.NoError(t, decoder.Decode(&count))
		require.Equal(t, json.Number("9007199254740993"), count)
		return answer, nil
	}

	ctx = invocation.HostContext(ctx) // A real window, but an inherited principal must not authorize the call.
	bulk, err := service.Run(ctx, "p1", laneBulk, `{"requests":[`+wailsTestActionJSON+`]}`)
	require.NoError(t, err)
	require.NotNil(t, bulk.Record)
	require.Equal(t, "bulk-parent", bulk.Record.ID)

	retry, err := service.Run(ctx, "p1", laneRetry, `{"request":`+wailsTestActionJSON+`,"retryOf":"prior"}`)
	require.NoError(t, err)
	require.NotNil(t, retry.Record)
	require.Equal(t, "retry-attempt", retry.Record.ID)

	deletion, err := service.Run(ctx, "p1", laneDelete, `{"route":{"connection":"conn-1"},"targets":[{"reference":`+wailsTestDeleteReferenceJSON+`}],"token":"`+deleteToken+`"}`)
	require.NoError(t, err)
	require.NotNil(t, deletion.Delete)
	require.Equal(t, "delete-parent", deletion.Delete.Record.ID)

	withdrawal, err := service.Run(ctx, "p1", laneDeleteWithdraw, `{"token":"`+deleteToken+`"}`)
	require.NoError(t, err)
	encoded, err := json.Marshal(withdrawal)
	require.NoError(t, err)
	require.JSONEq(t, `{"value":{"kind":"bool","value":true}}`, string(encoded))

	for _, test := range []struct {
		answer bool
		wire   string
	}{
		{false, `{"value":{"kind":"bool","value":false}}`},
		{true, `{"value":{"kind":"bool","value":true}}`},
	} {
		answer = test.answer
		commandResult, commandErr := service.Run(ctx, "p1", laneCommand, wailsTestCommandJSON)
		require.NoError(t, commandErr)
		commandWire, marshalErr := json.Marshal(commandResult)
		require.NoError(t, marshalErr)
		require.JSONEq(t, test.wire, string(commandWire))
	}
}

type resetEventWindow struct {
	wailsTestNativePage
	id     uint
	events chan *application.CustomEvent
}

func (w *resetEventWindow) ID() uint { return w.id }

func (w *resetEventWindow) DispatchWailsEvent(event *application.CustomEvent) {
	w.events <- event
}

func TestWailsTrackedStreamRefreshesOnlyIssuingCatalog(t *testing.T) {
	for _, test := range []struct {
		name  string
		ready bool
	}{
		{name: "before ready", ready: false},
		{name: "after ready", ready: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			fixture := newRegistryFixture(t, 1, 1)
			fixture.list[0].Effect, fixture.list[0].Streaming = sdkaction.EffectWrite, true
			hub, provider, _ := newPipelineGuardHub(t, fixture, nil)
			activity := usePipelineGuardRecorder(t, hub)
			unblock := make(chan struct{})
			finish := sync.OnceFunc(func() { close(unblock) })
			defer finish()
			provider.stream = func(out chan<- actionStreamEvent) error {
				if test.ready {
					out <- actionStreamEvent{Type: sdkaction.EventReady}
					<-unblock
				}
				out <- actionStreamEvent{
					Type:  sdkaction.EventError,
					Error: &resourcev2.ResourceOperationError{Code: actionResetRequired, Message: "Declaration changed."},
				}
				return nil
			}

			issuer := &resetEventWindow{wailsTestNativePage: wailsTestNativePage{Window: nil}, id: 1, events: make(chan *application.CustomEvent, 2)}
			other := &resetEventWindow{wailsTestNativePage: wailsTestNativePage{Window: nil}, id: 2, events: make(chan *application.CustomEvent, 2)}
			realm := invocation.NewWindowRealm(nil, invocation.WithNativeWindowCreation(func(register func(application.Window)) {
				register(issuer)
				register(other)
			}))
			controller := &wailsLaneController{Hub: hub, bulk: nil, retry: nil, delete: nil, withdrawDelete: nil, command: nil}
			service := NewService(controller, invocation.NewAuthenticatedWindows(realm), nil, NewHostCatalog())
			ctx := invocation.WithNativeWindowID(context.WithValue(t.Context(), application.WindowKey, issuer), issuer.ID())
			token := uuid.NewString()
			request := pipelineGuardRequest(fixture)
			request.ExpectedDescriptor = &fixture.list[0]
			encoded, err := json.Marshal(map[string]any{
				"pluginID": pipelineGuardPlugin, "request": request,
				"presentation": map[string]string{"title": "Change items"}, actionCatalogTokenField: token,
			})
			require.NoError(t, err)

			result, err := service.Run(ctx, pipelineGuardPlugin, laneTracked, string(encoded))
			// The window is answered at the admission, whatever the plugin says next: the record tells it.
			require.NoError(t, err)
			require.NotNil(t, result.Record)
			if test.ready {
				require.Empty(t, issuer.events)
			}
			finish()
			event := receiveConsentTest(t, issuer.events)
			require.Equal(t, actionCatalogResetEvent, event.Name)
			require.Equal(t, token, event.Data)
			require.Empty(t, other.events)
			require.EqualValues(t, 1, provider.dispatches.Load())
			records := activity.Snapshot().Records
			require.Len(t, records, 1)
			require.Equal(t, string(sdkaction.OutcomeFailed), records[0].Task.State)
		})
	}
}

func TestWailsRunRejectsOversizedCommandBeforeDecoding(t *testing.T) {
	service, ctx, _ := newWailsLaneFixture(t, &wailsLaneController{})
	encoded := `{"input":{"fact":"` + strings.Repeat("x", 128<<10) + `"}}`
	result, err := service.Run(ctx, "p1", laneCommand, encoded)
	requireActionBindingCode(t, err, "RESOURCE_LIMIT")
	require.Empty(t, result)
}

func TestWailsRunRejectsOversizedDeleteWithdrawal(t *testing.T) {
	service, ctx, _ := newWailsLaneFixture(t, &wailsLaneController{})
	result, err := service.Run(ctx, "p1", laneDeleteWithdraw, `{"token":"`+strings.Repeat("x", 512)+`"}`)
	app := requireActionBindingFailure(t, err)
	require.Equal(t, "RESOURCE_LIMIT", app.Code)
	require.False(t, app.NotDispatched)
	require.Empty(t, result)
}

func TestWailsRunReportsNativeFailureWithoutForgingConsent(t *testing.T) {
	controller := &wailsLaneController{
		Hub: nil, bulk: nil, retry: nil, withdrawDelete: nil,
		delete: func(context.Context, string, DeleteBatchRequest) (DeleteBatchResult, error) {
			failure := apperror.ForResource(resourcev2.NewError("CONFLICT", "Delete admission expired."), "native-request")
			failure.NotDispatched = true
			return DeleteBatchResult{}, failure
		},
		command: func(context.Context, string, CommandRequest) (bool, error) {
			return false, context.Canceled
		},
	}
	service, ctx, _ := newWailsLaneFixture(t, controller)
	deleteResult, err := service.Run(ctx, "p1", laneDelete, `{"route":{"connection":"conn-1"},"targets":[{"reference":`+wailsTestDeleteReferenceJSON+`}],"token":"`+wailsTestDeleteToken()+`"}`)
	app := requireActionBindingFailure(t, err)
	require.Equal(t, "CONFLICT", app.Code)
	require.True(t, app.NotDispatched)
	require.Equal(t, "native-request", app.RequestID)
	require.Empty(t, deleteResult)

	approval, err := service.Run(ctx, "p1", laneCommand, wailsTestCommandJSON)
	requireActionBindingCode(t, err, "CANCELLED")
	require.Empty(t, approval)
}

func TestWailsRunCorrelatesEarlyNativeRefusals(t *testing.T) {
	refusal := apperror.ForResource(resourcev2.NewError("INVALID_REQUEST", "Select resources first."), "")
	controller := &wailsLaneController{
		Hub: nil, retry: nil, withdrawDelete: nil, command: nil,
		bulk: func(context.Context, string, BulkRequest) (sdkactivity.Record, error) {
			return sdkactivity.Record{}, refusal
		},
		delete: func(context.Context, string, DeleteBatchRequest) (DeleteBatchResult, error) {
			undispatched := *refusal
			undispatched.NotDispatched = true
			return DeleteBatchResult{}, &undispatched
		},
	}
	service, ctx, _ := newWailsLaneFixture(t, controller)
	_, err := service.Run(ctx, "p1", laneBulk, `{"requests":[]}`)
	bulk := requireActionBindingFailure(t, err)
	require.Equal(t, "INVALID_REQUEST", bulk.Code)

	_, err = service.Run(ctx, "p1", laneDelete, `{"route":{"connection":"conn-1"},"targets":[],"token":"`+wailsTestDeleteToken()+`"}`)
	deletion := requireActionBindingFailure(t, err)
	require.Equal(t, "INVALID_REQUEST", deletion.Code)
	require.True(t, deletion.NotDispatched)
	require.NotEqual(t, bulk.RequestID, deletion.RequestID)
	require.Empty(t, refusal.RequestID, "classification must not mutate native errors")
}

func TestWailsRunAdmitsCallerBeforeDecodingNewLanes(t *testing.T) {
	service, ctx, _ := newWailsLaneFixture(t, &wailsLaneController{})
	for _, lane := range []string{laneBulk, laneRetry, laneDelete, laneDeleteWithdraw, laneCommand} {
		t.Run(lane, func(t *testing.T) {
			page := ctx.Value(application.WindowKey)
			fallback := context.WithValue(invocation.HostContext(t.Context()), application.WindowKey, page)
			for _, caller := range []context.Context{fallback, invocation.WithNativeWindowID(ctx, 17)} {
				result, err := service.Run(caller, "p1", lane, `malformed JSON`)
				app := requireActionBindingFailure(t, err)
				require.Equal(t, "FORBIDDEN", app.Code)
				if lane == laneDelete {
					require.True(t, app.NotDispatched)
				}
				require.Empty(t, result)
			}
		})
	}
}
