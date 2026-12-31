package resource

import (
	"context"
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resource "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

func TestUnissuedResourceInvocationCannotObserveOrOpenSource(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	_, err := ctrl.Get(context.Background(), "supplied-actor", HostGetRequest{Request: resource.GetRequest{Route: resource.AccessRoute{Connection: "root"}, Reference: resource.ResourceReference{Address: resource.ResourceAddress{Provider: "supplied-actor", Authority: "unissued", Type: "opaque", ID: "x", Scope: []resource.ScopeEntry{}}}, Representation: "native"}})
	if err == nil {
		t.Fatal("unissued request admitted")
	}
	if opened, openErr := ctrl.openView(context.Background(), "supplied-actor", HostSourceViewRequest{TargetID: "unissued", Target: resource.ReadTarget{Route: resource.AccessRoute{Connection: "root"}, Provider: "supplied-actor", Authority: "unissued", Type: "opaque", Scope: resource.QueryScope{}, Representation: "native"}, Updates: "ifSupported"}); openErr == nil || opened.ViewID != "" {
		t.Fatalf("unissued source view admitted: view=%q err=%v", opened.ViewID, openErr)
	}
}

func TestProviderDenialThroughRealGRPCDoesNotObserveResult(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	provider := &mockProvider{
		CatalogFunc: lifecycleTestCatalog("opaque"),
		GetFunc: func(_ context.Context, request resource.GetRequest) (resource.Record, error) {
			record := canonicalTestRecord(request.Reference.Address.Provider, request.Reference.Address.Authority, request.Reference.Address.Type, request.Reference.Address.ID)
			record.Body = resource.Value{Kind: "map", Map: map[string]resource.Value{"secret": {Kind: "string", String: "denied"}}}
			return record, &resource.ResourceOperationError{Code: "FORBIDDEN", Title: "private-title", Message: "private-body"}
		},
	}
	registerMockPlugin(ctrl, "cloud", setupGRPCProvider(t, provider))
	request := admittedGetRequest(t, ctrl, "cloud", "conn", "opaque", "secret")
	result, err := ctrl.Get(testInvocationContext(), "cloud", request)
	var app *apperror.AppError
	if !errors.As(err, &app) || app.Code != "FORBIDDEN" || app.RequestID == "" {
		t.Fatalf("denial lost through transport: %v", err)
	}
	if result.Key != "" || result.Record.Body.Kind != "" {
		t.Fatal("denial exposed a native row or private body")
	}
}

func TestDeniedNativeReadyOpenCreatesNoHandle(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	provider := startOperationProvider(t, ctrl)
	provider.StreamActionFunc = func(context.Context, resource.ActionRequest, chan<- sdkaction.Event[resource.Value, resource.ResourceOperationError, resource.ActivityPresentation]) error {
		return &resource.ResourceOperationError{Code: "FORBIDDEN", Title: "private", Message: "private"}
	}
	registerMockPlugin(ctrl, "container", setupGRPCProvider(t, provider))
	id, err := ctrl.StreamAction(testInvocationContext(), "container", admittedActionRequest(t, ctrl, "container", "conn", "opaque", "start"))
	if err == nil || id != "" || ctrl.Hub.Runs().Count() != 0 {
		t.Fatalf("denied open left handle: id=%q err=%v count=%d", id, err, ctrl.Hub.Runs().Count())
	}
	if requireAppError(t, err).Code != "FORBIDDEN" {
		t.Fatalf("native denial lost through transport: %v", err)
	}
}

func TestReadyFastTerminalIsReconciledAndForeignOwnerCannotAttach(t *testing.T) {
	ctrl, emitter := newTestControllerWithEmitter(t)
	provider := startOperationProvider(t, ctrl)
	provider.StreamActionFunc = func(ctx context.Context, _ resource.ActionRequest, ch chan<- sdkaction.Event[resource.Value, resource.ResourceOperationError, resource.ActivityPresentation]) error {
		for _, ev := range []sdkaction.Event[resource.Value, resource.ResourceOperationError, resource.ActivityPresentation]{
			{Type: sdkaction.EventReady},
			{Type: sdkaction.EventComplete, Data: &resource.Value{Kind: "map", Map: map[string]resource.Value{"message": {Kind: "string", String: "complete"}}}},
		} {
			select {
			case ch <- ev:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		return nil
	}
	registerMockPlugin(ctrl, "hypervisor", setupGRPCProvider(t, provider))
	owner := invocation.NewScope(invocation.KindWindow)
	ctx := owner.Context(context.Background())
	id, err := ctrl.StreamAction(ctx, "hypervisor", admittedActionRequest(t, ctrl, "hypervisor", "conn", "opaque", "start"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = ctrl.AttachStreamAction(invocation.NewScope(invocation.KindWindow).Context(context.Background()), id); err == nil {
		t.Fatal("foreign owner attached")
	}
	if len(emitter.EventsWithKey("action/stream/"+id)) != 0 {
		t.Fatal("event emitted before attachment")
	}
	deadline := time.After(time.Second)
	for {
		snapshot, err := ctrl.AttachStreamAction(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if snapshot.Terminal {
			if snapshot.Event.Type != sdkaction.EventComplete {
				t.Fatalf("wrong terminal: %+v", snapshot)
			}
			break
		}
		select {
		case <-deadline:
			t.Fatal("terminal outcome was lost")
		default:
			time.Sleep(time.Millisecond)
		}
	}
	if err := ctrl.CancelStreamAction(ctx, id); err != nil {
		t.Fatal(err)
	}
	if ctrl.Hub.Runs().Count() != 0 {
		t.Fatal("owning close leaked handle")
	}
}

func TestRegisteredSDKResourcerPreservesHostCorrelationThroughGRPC(t *testing.T) {
	seen := make(chan resource.Session, 1)
	provider, err := resource.NewController(resource.Config[string]{
		Catalog: lifecycleTestCatalog("cloud::v1::Machine"),
		Lifecycle: &resource.Lifecycle[string]{
			LoadConnections: func(context.Context) ([]types.Connection, error) { return []types.Connection{{ID: "conn-1"}}, nil },
			CreateClient:    func(context.Context, types.Connection) (*string, error) { client := "native"; return &client, nil },
			DestroyClient:   func(context.Context, *string) error { return nil },
		},
		Registrations: []resource.Registration[string]{{Type: "cloud::v1::Machine", Get: func(ctx context.Context, _ *string, _ resource.GetRequest) (resource.Record, error) {
			session, ok := resource.SessionFromContext(ctx)
			if !ok {
				return resource.Record{}, errors.New("missing host session")
			}
			seen <- session
			return resource.Record{}, &resource.ResourceOperationError{Code: "FORBIDDEN", Title: "secret-title", Message: "secret-body"}
		}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer provider.Close()
	if _, err = provider.LoadConnections(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err = provider.StartConnection(context.Background(), "conn-1"); err != nil {
		t.Fatal(err)
	}
	ctrl, _ := newTestControllerWithEmitter(t)
	registerMockPlugin(ctrl, "cloud", setupGRPCProvider(t, provider))
	_, err = ctrl.Get(testInvocationContext(), "cloud", admittedGetRequest(t, ctrl, "cloud", "conn-1", "cloud::v1::Machine", "opaque"))
	app := requireAppError(t, err)
	session := <-seen
	if session.RequestID == "" || session.RequestID != app.RequestID || session.RequesterID != "host" {
		t.Fatalf("actual resourcer correlation lost: session=%+v error=%s", session, app.Error())
	}
	if strings.Contains(app.Error(), "secret") {
		t.Fatal("native denial leaked provider fields")
	}
}

func TestResourceDiscoveryTransportFailureIsNotEmptySuccess(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	provider := &mockProvider{}
	provider.setCatalog(func(context.Context, resource.CatalogRequest) (resource.Catalog, error) {
		return canonicalTestCatalog("proof", "secret"), &resource.ResourceOperationError{Code: "FORBIDDEN", Title: "secret-title", Message: "secret-body"}
	})
	registerMockPlugin(ctrl, "container", setupGRPCProvider(t, provider))
	result, err := ctrl.Catalog(testInvocationContext(), "container", resource.CatalogRequest{Route: resource.AccessRoute{Connection: "route"}})
	if result.Provider != "" || requireAppError(t, err).Code != "FORBIDDEN" {
		t.Fatal("denied discovery became empty/successful inventory")
	}
}

func TestOpenCancellationBeforeReadyLeavesNoHandle(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	started := make(chan struct{})
	provider := startOperationProvider(t, ctrl)
	provider.StreamActionFunc = func(ctx context.Context, _ resource.ActionRequest, _ chan<- sdkaction.Event[resource.Value, resource.ResourceOperationError, resource.ActivityPresentation]) error {
		close(started)
		<-ctx.Done()
		return ctx.Err()
	}
	registerMockPlugin(ctrl, "flat", setupGRPCProvider(t, provider))
	ctx, cancel := context.WithCancel(testInvocationContext())
	result := make(chan error, 1)
	request := admittedActionRequest(t, ctrl, "flat", "route", "opaque", "start")
	go func() {
		_, err := ctrl.StreamAction(ctx, "flat", request)
		result <- err
	}()
	select {
	case <-started:
	case err := <-result:
		cancel()
		t.Fatalf("open returned before reaching native stream: %v", err)
	case <-time.After(time.Second):
		cancel()
		t.Fatal("open did not reach native stream")
	}
	cancel()
	select {
	case err := <-result:
		if requireAppError(t, err).Code != "CANCELLED" {
			t.Fatal("open cancellation became internal failure")
		}
	case <-time.After(time.Second):
		t.Fatal("pending open did not cancel")
	}
	if ctrl.Hub.Runs().Count() != 0 {
		t.Fatal("canceled open left pending or public state")
	}
}

func TestAcceptedProducerSurvivesCompletedOpenRequestCancellation(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	stopped := make(chan struct{})
	provider := startOperationProvider(t, ctrl)
	provider.StreamActionFunc = func(ctx context.Context, _ resource.ActionRequest, events chan<- sdkaction.Event[resource.Value, resource.ResourceOperationError, resource.ActivityPresentation]) error {
		events <- sdkaction.Event[resource.Value, resource.ResourceOperationError, resource.ActivityPresentation]{Type: sdkaction.EventReady}
		<-ctx.Done()
		close(stopped)
		return ctx.Err()
	}
	registerMockPlugin(ctrl, "flat", setupGRPCProvider(t, provider))
	owner := invocation.NewScope(invocation.KindWindow)
	ctx, cancel := context.WithCancel(owner.Context(context.Background()))
	id, err := ctrl.StreamAction(ctx, "flat", admittedActionRequest(t, ctrl, "flat", "route", "opaque", "start"))
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	live := owner.Context(context.Background())
	if _, err = ctrl.AttachStreamAction(live, id); err != nil {
		t.Fatal("completed open cancellation killed accepted stream")
	}
	select {
	case <-stopped:
		t.Fatal("producer inherited completed Wails call lifetime")
	default:
	}
	if err = ctrl.CancelStreamAction(live, id); err != nil {
		t.Fatal(err)
	}
	select {
	case <-stopped:
	case <-time.After(time.Second):
		t.Fatal("owning cancellation did not reach native stream")
	}
}

func startOperationProvider(t *testing.T, ctrl *controller) *mockProvider {
	t.Helper()
	newTestActionRecorder(t, ctrl)
	return &mockProvider{
		CatalogFunc: lifecycleTestCatalog("opaque"),
		GetActionsFunc: advertiseTestActions(sdkaction.Descriptor{
			ID: "start", Label: "Start", Scope: sdkaction.ScopeInstance, Effect: sdkaction.EffectWrite, Streaming: true,
		}),
	}
}

// readinessTestProvider opts individual aggregate fixtures into SDK readiness.
// The shared mock intentionally does not implement this optional trait.
type readinessTestProvider struct {
	*mockProvider
	status     types.ConnectionStatus
	statusFunc func(context.Context, string) (types.ConnectionStatus, error)
}

var _ resource.ConnectionReadinessProvider = (*readinessTestProvider)(nil)

func (p *readinessTestProvider) GetConnectionStatus(ctx context.Context, connection string) (types.ConnectionStatus, error) {
	if p.statusFunc != nil {
		return p.statusFunc(ctx, connection)
	}
	return p.status, nil
}

func TestConnectionStateAggregatePreservesUnstartedNativeConnection(t *testing.T) {
	provider, err := resource.NewController(resource.Config[string]{
		Catalog: func(context.Context, resource.CatalogRequest) (resource.Catalog, error) {
			t.Error("stopped native connection read Catalogue")
			catalog := canonicalTestCatalog("cloud", "cloud::v1::Machine")
			catalog.Types[0].DefaultRepresentation = "native"
			catalog.Types[0].Capabilities = []resource.Capability{{
				Operation: resource.OperationSourceUpdates,
				Scope:     resource.QueryScope{},
				Guarantee: resource.ContinuityBestEffort,
			}}
			return catalog, nil
		},
		Lifecycle: &resource.Lifecycle[string]{
			LoadConnections: func(context.Context) ([]types.Connection, error) { return []types.Connection{{ID: "conn-1"}}, nil },
			CreateClient: func(context.Context, types.Connection) (*string, error) {
				t.Error("aggregate auto-started stopped native connection")
				client := "native"
				return &client, nil
			},
			DestroyClient: func(context.Context, *string) error { return nil },
		},
		Registrations: []resource.Registration[string]{{Type: "cloud::v1::Machine", Source: func(context.Context, *string, resource.SourceRequest, resource.SourceEmitter) error {
			t.Error("unstarted native connection opened an update source")
			return errors.New("unstarted native update source")
		}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer provider.Close()
	ctrl, _ := newTestControllerWithEmitter(t)
	registerMockPlugin(ctrl, "cloud", setupGRPCProvider(t, provider))
	ctx := testInvocationContext()
	connections, err := ctrl.LoadConnections(ctx, "cloud")
	if err != nil || len(connections) == 0 {
		t.Fatalf("native connections unavailable: %v", err)
	}
	states, err := ctrl.GetAllConnectionStates(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(states["cloud"]) != len(connections) {
		t.Fatal("unstarted native connections disappeared")
	}
	for _, state := range states["cloud"] {
		if state.Readiness != types.ConnectionStatusDisconnected || state.ReadinessError != nil || len(state.Resources) != 0 || len(state.ResourceCounts) != 0 {
			t.Fatalf("stopped native connection gained readiness or source state: %+v", state)
		}
	}
}

func TestConnectionStateAggregateKeepsUnsupportedReadinessUnknown(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	unsupported := &mockProvider{
		CatalogFunc: func(context.Context, resource.CatalogRequest) (resource.Catalog, error) {
			t.Error("unknown readiness triggered Catalogue")
			return resource.Catalog{}, errors.New("unexpected Catalogue")
		},
		CheckConnectionFunc: func(context.Context, string) (types.ConnectionStatus, error) {
			t.Error("unknown readiness triggered health probe")
			return types.ConnectionStatus{}, errors.New("unexpected probe")
		},
		StartConnectionFunc: func(context.Context, string) (types.ConnectionStatus, error) {
			t.Error("unknown readiness triggered auto-start")
			return types.ConnectionStatus{}, errors.New("unexpected start")
		},
	}
	registerMockPlugin(ctrl, "unsupported", setupGRPCProvider(t, unsupported))
	connected := &mockProvider{
		CatalogFunc: lifecycleTestCatalog("cloud::v1::Machine"),
	}
	registerMockPlugin(ctrl, "connected", setupGRPCProvider(t, &readinessTestProvider{
		mockProvider: connected,
		status:       types.ConnectionStatus{Status: types.ConnectionStatusConnected, Connection: &types.Connection{ID: "live"}},
	}))
	ctrl.connections["unsupported"] = []types.Connection{{ID: "saved", LastRefresh: time.Now()}}
	ctrl.connections["connected"] = []types.Connection{{ID: "live"}}
	states, err := ctrl.GetAllConnectionStates(testInvocationContext())
	if err != nil {
		t.Fatal(err)
	}
	if len(states["unsupported"]) != 1 || len(states["connected"]) != 1 {
		t.Fatalf("aggregate hid provider members: %+v", states)
	}
	unknown := states["unsupported"][0]
	if unknown.Readiness != "UNKNOWN" || unknown.ReadinessError == nil || unknown.ReadinessError.Code != "UNSUPPORTED" {
		t.Fatalf("unsupported readiness became known: %+v", unknown)
	}
	if unknown.ReadinessError.RequestID == "" || len(unknown.Resources) != 0 || len(unknown.ResourceCounts) != 0 {
		t.Fatalf("unsupported readiness lost safe correlation or gained source state: %+v", unknown)
	}
	live := states["connected"][0]
	if live.Readiness != types.ConnectionStatusConnected || live.ReadinessError != nil || len(live.Resources) != 0 {
		t.Fatalf("unsupported peer prevented connected readiness: %+v", live)
	}
}

func TestConnectionStateAggregateDeadlineAndRetry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _ := newTestControllerWithEmitter(t)
		var deadline time.Time
		ready := types.ConnectionStatus{Status: types.ConnectionStatusDisconnected}
		provider := &readinessTestProvider{mockProvider: &mockProvider{}, status: ready}
		provider.statusFunc = func(ctx context.Context, id string) (types.ConnectionStatus, error) {
			end, ok := ctx.Deadline()
			if !ok {
				t.Fatal("unbounded provider read")
			}
			if id == "first" {
				deadline = end
				time.Sleep(time.Until(end) / 2)
				return ready, nil
			}
			if !end.Equal(deadline) {
				t.Fatal("second connection received a fresh budget")
			}
			<-ctx.Done()
			return types.ConnectionStatus{}, ctx.Err()
		}
		registerMockPlugin(ctrl, "cloud", provider)
		ctrl.connections["cloud"] = []types.Connection{{ID: "first"}, {ID: "second"}}
		takenToRun(ctrl, "cloud", "first", "second")
		ctrl.plugins["cloud"].silenceFollowed.Store(true) // The one read is what this is about, not the ask that follows it.

		states, err := ctrl.GetAllConnectionStates(testInvocationContext())
		if err != nil || len(states["cloud"]) != 2 || !time.Now().Equal(deadline) {
			t.Fatalf("expected an answer at the plugin's deadline, got %v, %v", states, err)
		}
		if first, second := states["cloud"][0], states["cloud"][1]; first.Readiness != types.ConnectionStatusDisconnected ||
			second.Readiness != types.ConnectionStatusFailed || second.ReadinessError.Detail != pluginSilent {
			t.Fatalf("expected the unanswered connection alone to say so: %+v, %+v", first, second)
		}
		provider.statusFunc = nil
		states, err = ctrl.GetAllConnectionStates(testInvocationContext())
		if err != nil || len(states["cloud"]) != 2 {
			t.Fatalf("retry did not return complete inventory: %v, %v", states, err)
		}
	})
}

func TestConnectionStateAggregateCallerCancellation(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	ctx, cancel := context.WithTimeout(testInvocationContext(), time.Second)
	defer cancel()
	want, _ := ctx.Deadline()
	called := false
	registerMockPlugin(ctrl, "cloud", &readinessTestProvider{
		mockProvider: &mockProvider{},
		statusFunc: func(ctx context.Context, _ string) (types.ConnectionStatus, error) {
			called = true
			if got, _ := ctx.Deadline(); !got.Equal(want) {
				t.Fatal("caller deadline not preserved")
			}
			cancel()
			return types.ConnectionStatus{Status: types.ConnectionStatusDisconnected}, nil
		},
	})
	ctrl.connections["cloud"] = []types.Connection{{ID: "late"}}
	if states, err := ctrl.GetAllConnectionStates(ctx); !called || states != nil || err == nil {
		t.Fatalf("expected cancellation to discard late success: %v, %v", states, err)
	}
}

func TestInventoryDiscoveryIsolatesUnavailablePlugins(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	provider := &readinessTestProvider{
		mockProvider: &mockProvider{CatalogFunc: lifecycleTestCatalog("cloud::v1::Machine")},
		status:       types.ConnectionStatus{Status: types.ConnectionStatusConnected},
	}
	registerMockPlugin(ctrl, "healthy", provider)
	ctrl.connections["healthy"] = []types.Connection{{ID: "live"}}
	// A fatal transport retirement leaves the profiles behind without a provider.
	ctrl.connections["retired"] = []types.Connection{{ID: "stale"}}
	registerMockPlugin(ctrl, "refused", &readinessTestProvider{
		mockProvider: &mockProvider{},
		statusFunc: func(_ context.Context, id string) (types.ConnectionStatus, error) {
			if id == "private" {
				return types.ConnectionStatus{}, resource.NewError("FORBIDDEN", "")
			}
			return types.ConnectionStatus{Status: types.ConnectionStatusConnected}, nil
		},
	})
	ctrl.connections["refused"] = []types.Connection{{ID: "first"}, {ID: "private"}}

	for _, want := range []types.ConnectionStatusCode{types.ConnectionStatusConnected, types.ConnectionStatusDisconnected} {
		provider.status.Status = want
		states, err := ctrl.DiscoverConnectionStates(testInvocationContext(), "")
		if err != nil || len(states) != 1 || len(states["healthy"]) != 1 || states["healthy"][0].Readiness != want {
			t.Fatalf("discovery must follow the healthy plugin alone: got %v, %v; want %s", states, err, want)
		}
	}
}

func TestConnectionStateAggregateFailsClosedThroughTransport(t *testing.T) {
	for _, code := range []string{"FORBIDDEN", "UNAUTHORIZED", "CANCELLED", "PARTIAL_RESULT", "PROVIDER_ERROR", "INTERNAL"} {
		t.Run(code, func(t *testing.T) {
			ctrl, _ := newTestControllerWithEmitter(t)
			provider := &mockProvider{CatalogFunc: lifecycleTestCatalog("cloud::v1::Machine")}
			registerMockPlugin(ctrl, "cloud", setupGRPCProvider(t, &readinessTestProvider{
				mockProvider: provider,
				statusFunc: func(context.Context, string) (types.ConnectionStatus, error) {
					return types.ConnectionStatus{}, &resource.ResourceOperationError{Code: code, Title: "private", Message: "private"}
				},
			}))
			ctrl.connections["cloud"] = []types.Connection{{ID: "conn"}}
			states, err := ctrl.GetAllConnectionStates(testInvocationContext())
			if err != nil || len(states["cloud"]) != 1 {
				t.Fatalf("one connection without a state hid the others: %v, %v", states, err)
			}
			state := states["cloud"][0]
			// What a plugin says of a partial result is for a person to read (apperror.ForResource).
			told := code != "PARTIAL_RESULT" && state.ReadinessError != nil && strings.Contains(state.ReadinessError.Error(), "private")
			if state.Readiness != types.ConnectionStatusFailed || state.ReadinessError == nil || state.ReadinessError.Code != code || told {
				t.Fatalf("the connection does not say %s: %+v", code, state)
			}
		})
	}
}

func TestConnectionStateAggregateCancellationStopsNativeRead(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	provider := &mockProvider{CatalogFunc: lifecycleTestCatalog("cloud::v1::Machine")}
	started, stopped := make(chan struct{}), make(chan struct{})
	registerMockPlugin(ctrl, "cloud", setupGRPCProvider(t, &readinessTestProvider{
		mockProvider: provider,
		statusFunc: func(ctx context.Context, _ string) (types.ConnectionStatus, error) {
			close(started)
			<-ctx.Done()
			close(stopped)
			return types.ConnectionStatus{}, ctx.Err()
		},
	}))
	ctrl.connections["cloud"] = []types.Connection{{ID: "conn"}}
	ctx, cancel := context.WithCancel(testInvocationContext())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		states, err := ctrl.GetAllConnectionStates(ctx)
		if states != nil {
			t.Error("cancelled aggregate returned a successful inventory")
		}
		done <- err
	}()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("native readiness read did not start")
	}
	cancel()
	select {
	case err := <-done:
		if requireAppError(t, err).Code != "CANCELLED" {
			t.Fatal("aggregate cancellation lost classification")
		}
	case <-time.After(time.Second):
		t.Fatal("aggregate did not cancel")
	}
	select {
	case <-stopped:
	case <-time.After(time.Second):
		t.Fatal("native readiness read did not cancel")
	}
}

// A row of a plugin that is gone, which a start or a stop answered after it can write, is nobody's: it is not told as a stopped
// connection, and fails no other plugin's read. It is taken from the list, and said once, so that a true fault is found.
func TestConnectionStateAggregateLeavesOutAPluginThatIsGone(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	sink, logger := recordingLogger()
	logTo(ctrl, logger)
	registerMockPlugin(ctrl, "p1", &mockProvider{})
	ctrl.connections["p1"] = []types.Connection{{ID: "conn"}}
	ctrl.connections["missing"] = []types.Connection{{ID: "conn"}}
	states, err := ctrl.GetAllConnectionStates(testInvocationContext())
	if err != nil || len(states["p1"]) != 1 {
		t.Fatalf("the row of a gone plugin failed the read: %v, %v", states, err)
	}
	if _, told := states["missing"]; told {
		t.Fatal("missing provider became a stopped connection")
	}
	if _, err = ctrl.GetAllConnectionStates(testInvocationContext()); err != nil {
		t.Fatal(err)
	}
	var said []map[string]any
	for _, record := range sink.Records() {
		if record.Message == "a connection of a plugin that no longer runs was still listed" {
			said = append(said, record.ToMap())
		}
	}
	if len(said) != 1 || said[0]["pluginID"] != "missing" || said[0]["connection_id"] != "conn" {
		t.Fatalf("expected the row to be said once, got %v", said)
	}
}

func TestConnectionStateAggregateRejectsDeniedMemberBeforeNativeRead(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(func(_ invocation.Principal, operation string, _ invocation.Target) error {
		if operation == "resource.GetConnectionStatus" {
			return errors.New("denied")
		}
		return nil
	}))
	provider := &mockProvider{}
	registerMockPlugin(ctrl, "cloud", setupGRPCProvider(t, &readinessTestProvider{
		mockProvider: provider,
		statusFunc: func(context.Context, string) (types.ConnectionStatus, error) {
			t.Error("denied member reached native readiness read")
			return types.ConnectionStatus{}, errors.New("unexpected native read")
		},
	}))
	ctrl.connections["cloud"] = []types.Connection{{ID: "conn"}}
	states, err := ctrl.GetAllConnectionStates(testInvocationContext())
	if states != nil || requireAppError(t, err).Code != "FORBIDDEN" {
		t.Fatal("denied member became a successful aggregate")
	}
}

func TestConnectionStateAggregateRejectsDeniedReadinessBeforeNativeRead(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(func(_ invocation.Principal, operation string, target invocation.Target) error {
		if operation == "resource.GetConnectionStatus" {
			if target.Provider != "cloud" || target.Connection != "conn" {
				t.Errorf("readiness admission lost member target: %+v", target)
			}
			return errors.New("denied")
		}
		return nil
	}))
	provider := &mockProvider{
		CatalogFunc: func(context.Context, resource.CatalogRequest) (resource.Catalog, error) {
			t.Error("denied readiness reached Catalogue")
			return resource.Catalog{}, errors.New("unexpected Catalogue")
		},
	}
	registerMockPlugin(ctrl, "cloud", setupGRPCProvider(t, &readinessTestProvider{
		mockProvider: provider,
		status:       types.ConnectionStatus{Status: types.ConnectionStatusConnected, Connection: &types.Connection{ID: "conn"}},
	}))
	ctrl.connections["cloud"] = []types.Connection{{ID: "conn"}}
	states, err := ctrl.GetAllConnectionStates(testInvocationContext())
	if states != nil || requireAppError(t, err).Code != "FORBIDDEN" {
		t.Fatal("denied readiness became a successful aggregate")
	}
}

// What a connected connection says of its sources is what the sources say, summed up.
func TestTheStateOfAConnectionCountsItsSources(t *testing.T) {
	ctrl := newJoinedController()
	provider := &readinessTestProvider{mockProvider: &mockProvider{}, status: types.ConnectionStatus{Status: types.ConnectionStatusConnected}}
	registerMockPlugin(ctrl, "p1", provider)
	generation := ctrl.plugins["p1"]
	generation.featuresReady = true
	generation.features = resource.FeatureSet{Traits: []resource.Feature{resource.FeatureConnections, resource.FeatureConnectionReadiness, resource.FeatureSourceSessions}}
	ctrl.sourceStates = func(context.Context, string, resource.AccessRoute) (HostSourceStates, error) {
		return HostSourceStates{Types: map[string]viewdata.HostSourceStatus{
			"pods": {State: "following", Count: exactly(3)}, "jobs": {State: "finished", Count: exactly(1)}, "secrets": {State: "failed", Count: exactly(0)},
		}}, nil
	}
	state := ConnectionState{Connection: types.Connection{ID: "a"}, Resources: map[string]string{}, ResourceCounts: map[string]resource.Count{}}
	require.NoError(t, ctrl.observeConnection(testInvocationContext(), "p1", provider, generation, &state))
	require.Equal(t, map[string]resource.Count{"pods": exactly(3), "jobs": exactly(1), "secrets": exactly(0)}, state.ResourceCounts)
	require.Equal(t, "failed", state.Resources["secrets"])
	require.Equal(t, []int{3, 2, 1}, []int{state.TotalResources, state.SyncedCount, state.ErrorCount})
}
