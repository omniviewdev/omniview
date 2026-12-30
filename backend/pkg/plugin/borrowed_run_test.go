package plugin

import (
	"context"
	"encoding/json"
	"net"
	"slices"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/actions"
	hostactivity "github.com/omniviewdev/omniview/backend/pkg/activity"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/connshare"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/lifecycle"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/replylimit"
	hostresource "github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/backend/pkg/writegate/writegatetest"
	"github.com/omniviewdev/omniview/internal/appstate"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	resourceplugin "github.com/omniviewdev/plugin-sdk/pkg/resource/v2/plugin"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
	"github.com/omniviewdev/plugin-sdk/pkg/v1/hostconnections"
)

type borrowedRunWindow struct {
	application.Window
	closing func(*application.WindowEvent)
}

func (*borrowedRunWindow) ID() uint                                    { return 1 }
func (*borrowedRunWindow) DispatchWailsEvent(*application.CustomEvent) {}
func (w *borrowedRunWindow) OnWindowEvent(_ events.WindowEventType, fn func(*application.WindowEvent)) func() {
	w.closing = fn
	return func() {}
}

// borrowedRunApprover says yes.
type borrowedRunApprover struct {
	asked chan access.Confirmation
}

func (a borrowedRunApprover) Approve(_ context.Context, confirmation access.Confirmation) (bool, error) {
	a.asked <- confirmation
	return true, nil
}

// bufconnClient serves register over an in-memory connection and answers a client connection to it.
func bufconnClient(t *testing.T, register func(*grpc.Server), options ...grpc.ServerOption) *grpc.ClientConn {
	t.Helper()
	listener := bufconn.Listen(1 << 20)
	server := grpc.NewServer(options...)
	register(server)
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)
	conn, err := grpc.NewClient("passthrough:///bufnet", grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return listener.Dial() }))
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

// borrowedRun is the host as it composes itself, with two plugins of the SDK behind it: widgets owns a started connection whose
// configuration changed once, so that its epoch is above the borrower's, and gadgets has a connection action on it whose handler
// reads the connection back through the SDK's broker.
type borrowedRun struct {
	ctrl  hostresource.Controller
	read  chan error
	given chan resourcev2.Value
	// sent is what reached the owner's plugin of what was asked through the broker.
	sent      chan string
	asked     chan access.Confirmation
	resources connshare.Resources
	mu        sync.Mutex
	settings  string
	own       string // The settings of the borrower's own connections.
	// closed says that the owner's object holds what the plan writes.
	closed atomic.Bool
	// meanwhile, where there is one, happens once the borrower wrote the owner's object and before it answers.
	meanwhile func()
}

const borrowedRunConnection = "cluster"

// noInput is the input of an action without parameters.
func noInput() resourcev2.Value {
	return resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{}}
}

func newBorrowedRun(t *testing.T) *borrowedRun {
	t.Helper()
	rig := &borrowedRun{
		read: make(chan error, 1), given: make(chan resourcev2.Value, 1), sent: make(chan string, 2), asked: make(chan access.Confirmation, 1), settings: "one", own: "lab",
	}
	pm := newTestManager(t)
	state := appstate.NewTestService(t)
	boundary := invocation.NewBoundary(activityBrokerRegistrar{})
	rig.ctrl = hostresource.NewController(testLogger(t), nil, state.PluginStore, boundary)
	rig.ctrl.Run(t.Context()) // Without an app the controller tells nobody.
	pm.configureConnectionSharing(rig.ctrl, boundary)
	brokered, ok := rig.ctrl.(interface{ SetBroker(*actions.Broker) })
	require.True(t, ok)
	brokered.SetBroker(actions.NewBroker(borrowedRunApprover{asked: rig.asked}))
	activity, err := hostactivity.NewService(state.RootDir(), nil)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, activity.Shutdown()) })
	recorded, ok := rig.ctrl.(interface{ SetRecorder(actions.Recorder) })
	require.True(t, ok)
	recorded.SetRecorder(actions.NewRecorder(activity, nil, nil))

	resources, isShared := rig.ctrl.(connshare.Resources)
	require.True(t, isShared)
	rig.resources = resources
	service := connshare.New("gadgets", resources, boundary)
	t.Cleanup(service.Close)
	pm.sharing.processes["gadgets"] = &sharingProcess{service: service, stop: func() {}}
	binding := &hostconnections.Binding{}
	require.NoError(t, binding.Bind(bufconnClient(t, func(server *grpc.Server) { hostconnections.RegisterServer(server, service) })))
	t.Cleanup(func() { _ = binding.Close() })

	catalog := func(provider string) func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		epoch, err := resourcev2.NewCatalogBindingEpoch()
		require.NoError(t, err)
		return func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
			revision, bindErr := resourcev2.BindCatalogRevision(epoch, "one")
			return resourcev2.Catalog{
				Provider: provider, Revision: revision, Coverage: resourcev2.Coverage{Kind: "complete", Paths: []string{}},
				Types: []resourcev2.ResourceType{{
					Type: "opaque/items", DisplayName: "Items", IdentityDimensions: []resourcev2.Dimension{}, QueryDimensions: []resourcev2.Dimension{},
					Representations: []resourcev2.Representation{{ID: "native", Revision: "one"}}, DefaultRepresentation: "native", ModelRepresentation: "native",
					Capabilities: []resourcev2.Capability{
						{Operation: resourcev2.OperationGet, Scope: resourcev2.QueryScope{}},
						{Operation: resourcev2.OperationEnumerate, Scope: resourcev2.QueryScope{}},
						{Operation: resourcev2.OperationMutationUpdate, Scope: resourcev2.QueryScope{}},
					},
				}},
			}, bindErr
		}
	}
	start := func(id string, meta config.PluginMeta, sdk resourcev2.Config[string], binder resourceplugin.ConnectionBinder) {
		provider, err := resourcev2.NewController(sdk)
		require.NoError(t, err)
		t.Cleanup(func() { require.NoError(t, provider.Close()) })
		plug := &resourceplugin.GRPCPlugin{Impl: provider}
		if binder != nil {
			plug.BindConnections(binder)
		}
		// The host's own client: it announces what the host does, a plan among it.
		client := replylimit.NewClient(bufconnClient(t, func(server *grpc.Server) {
			require.NoError(t, plug.GRPCServer(nil, server))
		}, resourceplugin.ServerOptions()...))
		record := newLoadRecord(id, meta, nil)
		record.Phase, record.StateMachine = lifecycle.PhaseRunning, nil
		pm.records[id] = record
		rig.ctrl.OnPluginInit(id, meta)
		require.NoError(t, rig.ctrl.OnPluginStart(id, meta, plugintypes.NewInProcessBackend(plugintypes.InProcessBackendConfig{
			Providers: map[string]interface{}{"resource": client},
		})))
		t.Cleanup(func() { require.NoError(t, rig.ctrl.OnPluginStop(id, meta)) })
	}

	ownerClient := "client"
	start("widgets", config.PluginMeta{ID: "widgets", Name: "Widgets", Exports: &config.ExportsSpec{Connections: &config.ConnectionExport{
		Operations: []string{"catalog", "get", "enumerate", "update"}, ResourceTypes: []string{"opaque/*"},
	}}}, resourcev2.Config[string]{
		Catalog: catalog("widgets-provider"),
		Registrations: []resourcev2.Registration[string]{{
			Type: "opaque/items", Scope: resourcev2.QueryScope{},
			Get: func(_ context.Context, _ *string, request resourcev2.GetRequest) (resourcev2.Record, error) {
				reference := request.Reference
				reference.Incarnation = new("uid-1")
				var spec, body resourcev2.Value
				spec.Kind, spec.Map = "map", map[string]resourcev2.Value{}
				if rig.closed.Load() {
					var yes resourcev2.Value
					yes.Kind, yes.Bool = "bool", true
					spec.Map["unschedulable"] = yes
				}
				body.Kind, body.Map = "map", map[string]resourcev2.Value{"spec": spec}
				return resourcev2.Record{
					Reference: reference, Body: body, SourceRevision: new("7"),
					Representation: resourcev2.Representation{ID: "native", Revision: "one"}, Coverage: resourcev2.Coverage{Kind: "complete", Paths: []string{}},
				}, nil
			},
			Enumerate: func(context.Context, *string, resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
				rig.sent <- "enumerate"
				return resourcev2.SourcePage{Records: []resourcev2.Record{}, Count: resourcev2.Count{Kind: "unknown"}, Coverage: resourcev2.Coverage{Kind: "complete", Paths: []string{}}, Consistency: "bestEffort"}, nil
			},
			Mutate: func(_ context.Context, _ *string, request resourcev2.MutationRequest) (resourcev2.Record, error) {
				rig.sent <- "update " + request.Reference.Address.ID
				if request.Input.Map["spec"].Map["unschedulable"].Bool {
					rig.closed.Store(true)
					rig.sent <- "closed under " + *request.ExpectedRevision
				}
				return resourcev2.Record{Reference: request.Reference, Body: request.Input, Representation: resourcev2.Representation{ID: "native", Revision: "one"}, Coverage: resourcev2.Coverage{Kind: "complete", Paths: []string{}}}, nil
			},
		}},
		Lifecycle: &resourcev2.Lifecycle[string]{
			LoadConnections: func(context.Context) ([]sdktypes.Connection, error) {
				rig.mu.Lock()
				defer rig.mu.Unlock()
				return []sdktypes.Connection{{ID: borrowedRunConnection, Name: "Production", Data: map[string]any{"server": rig.settings}}}, nil
			},
			CreateClient:  func(context.Context, sdktypes.Connection) (*string, error) { return &ownerClient, nil },
			DestroyClient: func(context.Context, *string) error { return nil },
			CheckConnection: func(_ context.Context, connection sdktypes.Connection, _ *string) (sdktypes.ConnectionStatus, error) {
				return sdktypes.ConnectionStatus{Status: sdktypes.ConnectionStatusConnected, Connection: &connection}, nil
			},
		},
	}, nil)

	start("gadgets", config.PluginMeta{ID: "gadgets", Name: "Gadgets", Requires: &config.RequiresSpec{Connections: []config.ConnectionRequirement{
		{Plugin: "widgets", Operations: []string{"catalog", "get", "enumerate", "update"}, ResourceTypes: []string{"opaque/*"}},
	}}}, resourcev2.Config[string]{
		Catalog: catalog("gadgets-provider"),
		ConnectionActions: &resourcev2.ConnectionActionRegistration[string]{
			Actions: []sdkaction.Descriptor{{
				ID: "peek", Label: "Peek", Description: "Reads the connection.", Scope: sdkaction.ScopeConnection,
				Effect: sdkaction.EffectRead, ConnectionOwner: "widgets", Presentation: &sdkaction.Presentation{Agent: new(true)},
				ParamsSchema: &sdkaction.Schema{
					Properties: map[string]sdkaction.SchemaProperty{
						"node": {Type: sdkaction.SchemaString}, "note": {Type: sdkaction.SchemaString}, "short": {Type: sdkaction.SchemaString, Enum: []string{"abc"}},
					},
					AdditionalProperties: new(false),
				},
			}, {
				ID: "poke", Label: "Poke", Description: "Writes one object of the connection.", Scope: sdkaction.ScopeConnection,
				Effect: sdkaction.EffectWrite, ConnectionOwner: "widgets", Presentation: &sdkaction.Presentation{Agent: new(true)},
				ParamsSchema: &sdkaction.Schema{
					Properties: map[string]sdkaction.SchemaProperty{"node": {Type: sdkaction.SchemaString}}, AdditionalProperties: new(false),
				},
			}, {
				ID: "drain", Label: "Stop new pods here", Description: "Closes the chosen objects.", Scope: sdkaction.ScopeConnection,
				Effect: sdkaction.EffectWrite, ConnectionOwner: "widgets",
				Accepts: &sdkaction.Accepts{Types: []string{"opaque/items"}, Selection: sdkaction.SelectOne},
			}},
			PlanAction: planClose,
			Action: func(ctx context.Context, _ *string, request resourcev2.ActionRequest) (resourcev2.Value, error) {
				if request.Action == "poke" {
					written := writeBorrowed(ctx, request.Route)
					if rig.meanwhile != nil {
						rig.meanwhile()
					}
					rig.read <- written
					return resourcev2.Value{Kind: "null"}, nil
				}
				rig.given <- request.Input
				rig.read <- readBorrowed(ctx, request.Route)
				return resourcev2.Value{Kind: "null"}, nil
			},
		},
		// Connections of its own, one with the ID of the lent one.
		Lifecycle: &resourcev2.Lifecycle[string]{
			LoadConnections: func(context.Context) ([]sdktypes.Connection, error) {
				rig.mu.Lock()
				defer rig.mu.Unlock()
				data := map[string]any{"server": rig.own}
				return []sdktypes.Connection{{ID: borrowedRunConnection, Name: "Lab", Data: data, Target: rig.own}, {ID: "other", Name: "Other", Data: data}}, nil
			},
			CreateClient:  func(context.Context, sdktypes.Connection) (*string, error) { return new("own"), nil },
			DestroyClient: func(context.Context, *string) error { return nil },
			CheckConnection: func(_ context.Context, connection sdktypes.Connection, _ *string) (sdktypes.ConnectionStatus, error) {
				return sdktypes.ConnectionStatus{Status: sdktypes.ConnectionStatusConnected, Connection: &connection}, nil
			},
		},
	}, binding)

	// The configuration of the owner's connection changes once after it is first listed.
	ctx := testBorrowedRunContext(t)
	_, err = rig.ctrl.LoadConnections(ctx, "widgets")
	require.NoError(t, err)
	rig.mu.Lock()
	rig.settings = "two"
	rig.mu.Unlock()
	_, err = rig.ctrl.LoadConnections(ctx, "widgets")
	require.NoError(t, err)
	_, err = rig.ctrl.StartConnection(ctx, "widgets", borrowedRunConnection)
	require.NoError(t, err)
	return rig
}

func testBorrowedRunContext(t *testing.T) context.Context {
	t.Helper()
	return invocation.HostContext(t.Context())
}

// planClose is the consumer's planner: it reads the chosen object through the lent connection, and says what closes it.
func planClose(ctx context.Context, _ *string, request resourcev2.ActionRequest) (resourcev2.ActionPlan, error) {
	var plan resourcev2.ActionPlan
	owner, err := hostconnections.FromContext(ctx)
	if err != nil {
		return plan, err
	}
	for _, chosen := range request.Chosen {
		record, readErr := hostconnections.Chosen(ctx, owner, "widgets", request.Route, chosen)
		if readErr != nil {
			return plan, readErr
		}
		if _, done := hostconnections.Field(record, "spec", "unschedulable"); done {
			continue
		}
		var closed resourcev2.Value
		closed.Kind, closed.Bool = "bool", true
		plan.Targets = append(plan.Targets, resourcev2.PlanTarget{
			Reference: record.Reference, Revision: *record.SourceRevision,
			Changes: []resourcev2.PlanChange{{Path: "/spec/unschedulable", Op: resourcev2.PlanAdd, Value: &closed}},
		})
	}
	return plan, nil
}

// readBorrowed reads the lent connection as a plugin's handler does: its catalog, and a target of one of its types.
func readBorrowed(ctx context.Context, route resourcev2.AccessRoute) error {
	owner, err := hostconnections.FromContext(ctx)
	if err != nil {
		return err
	}
	if _, err = owner.Catalog(ctx, "widgets", resourcev2.CatalogRequest{Route: route}); err != nil {
		return err
	}
	_, err = owner.ResolveTarget(ctx, "widgets", hostconnections.ResolveTargetRequest{Route: route, Type: "opaque/items", Representation: "native"})
	return err
}

// person is the window of a person at the host, with what it offers of gadgets on the lent connection.
func (rig *borrowedRun) person(t *testing.T) (*actions.Service, context.Context, map[string]sdkaction.Descriptor) {
	t.Helper()
	var onCreate func(application.Window)
	realm := invocation.NewWindowRealm(func(string) {}, invocation.WithNativeWindowCreation(func(fn func(application.Window)) { onCreate = fn }))
	windows := invocation.NewAuthenticatedWindows(realm)
	window := &borrowedRunWindow{}
	onCreate(window)
	t.Cleanup(func() { window.closing(nil) })
	owner := invocation.WithNativeWindowID(context.WithValue(t.Context(), application.WindowKey, window), 1)

	service := actions.NewService(rig.ctrl, windows, nil, actions.NewHostCatalog())
	listed, err := service.ListPinned(owner, "gadgets", actions.CatalogRoute{Connection: borrowedRunConnection, Owner: "widgets"}, "")
	require.NoError(t, err)
	var options []struct {
		Descriptor sdkaction.Descriptor `json:"descriptor"`
	}
	require.NoError(t, json.Unmarshal([]byte(listed), &options))
	require.Len(t, options, 3)
	descriptors := map[string]sdkaction.Descriptor{}
	for _, option := range options {
		descriptors[option.Descriptor.ID] = option.Descriptor
	}
	return service, owner, descriptors
}

func peekRequest(descriptor *sdkaction.Descriptor, input resourcev2.Value) resourcev2.ActionRequest {
	return resourcev2.ActionRequest{
		Route: resourcev2.AccessRoute{Connection: borrowedRunConnection}, Action: "peek", ExpectedDescriptor: descriptor, Input: input,
	}
}

func TestAPersonsBorrowedRunReadsTheOwnersConnectionThroughTheBroker(t *testing.T) {
	rig := newBorrowedRun(t)
	service, owner, offered := rig.person(t)
	descriptor := offered["peek"]
	request, err := json.Marshal(peekRequest(&descriptor, noInput()))
	require.NoError(t, err)
	_, err = service.Run(owner, "gadgets", "unary", string(request))
	require.NoError(t, err)
	require.NoError(t, <-rig.read)
}

func TestAnAgentsBorrowedRunReadsTheOwnersConnectionThroughTheBroker(t *testing.T) {
	rig := newBorrowedRun(t)
	hub, ok := rig.ctrl.(interface {
		ObserveAgentActions(context.Context, string, resourcev2.AccessRoute) ([]sdkaction.Descriptor, actions.ActionObservation, error)
		Action(context.Context, string, resourcev2.ActionRequest) (resourcev2.Value, error)
		ObserveCatalog(context.Context, string, resourcev2.AccessRoute) (resourcev2.Catalog, hostresource.Observation, error)
	})
	require.True(t, ok)
	host := testBorrowedRunContext(t)
	route := resourcev2.AccessRoute{Connection: borrowedRunConnection}
	list, observation, err := hub.ObserveAgentActions(host, "gadgets", route)
	require.NoError(t, err)
	require.Len(t, list, 2)
	peek := list[slices.IndexFunc(list, func(d sdkaction.Descriptor) bool { return d.ID == "peek" })]
	_, observed, err := hub.ObserveCatalog(host, "widgets", route)
	require.NoError(t, err)

	// As the relay dispatches a call that the person approved: see mcprelay's dispatchHubAction.
	ctx := invocation.NewScope(invocation.KindAgent).Context(t.Context())
	ctx = connshare.WithOwnerPin(actions.WithActionObservation(ctx, observation), observed)
	_, err = actions.DispatchMCPConnectionAction(ctx, hub, "gadgets", resourcev2.ActionRequest{
		Route: route, Action: "peek", ExpectedDescriptor: &peek, Input: noInput(),
	})
	require.NoError(t, err)
	require.NoError(t, <-rig.read)
}

// writeBorrowed lists and updates through the lent connection as a plugin's handler does.
func writeBorrowed(ctx context.Context, route resourcev2.AccessRoute) error {
	owner, err := hostconnections.FromContext(ctx)
	if err != nil {
		return err
	}
	if _, err = owner.Catalog(ctx, "widgets", resourcev2.CatalogRequest{Route: route}); err != nil {
		return err
	}
	target, err := owner.ResolveTarget(ctx, "widgets", hostconnections.ResolveTargetRequest{Route: route, Type: "opaque/items", Representation: "native"})
	if err != nil {
		return err
	}
	if _, err = owner.Enumerate(ctx, "widgets", target.TargetID, resourcev2.EnumerateRequest{Target: target.Target, PageSize: 1}); err != nil {
		return err
	}
	var body resourcev2.Value
	body.Kind, body.Map = "map", map[string]resourcev2.Value{}
	_, err = owner.Update(ctx, "widgets", target.TargetID, resourcev2.MutationRequest{
		Route: route, Operation: "update", ExpectedRevision: new("one"), Input: body,
		Reference: resourcev2.ResourceReference{
			Address:     resourcev2.ResourceAddress{Provider: "widgets-provider", Authority: target.Target.Authority, Type: "opaque/items", ID: "ip-10-0-1-7"},
			Incarnation: new("uid-1"),
		},
	})
	return err
}

func TestAPersonsBorrowedRunListsAndUpdatesTheOwnersConnectionThroughTheBroker(t *testing.T) {
	rig := newBorrowedRun(t)
	service, owner, offered := rig.person(t)
	descriptor := offered["poke"]
	request, err := json.Marshal(resourcev2.ActionRequest{
		Route: resourcev2.AccessRoute{Connection: borrowedRunConnection}, Action: "poke", ExpectedDescriptor: &descriptor, Input: noInput(),
	})
	require.NoError(t, err)
	_, err = service.Run(owner, "gadgets", "unary", string(request))
	require.NoError(t, err)
	require.NoError(t, <-rig.read)
	require.Equal(t, "enumerate", <-rig.sent)
	require.Equal(t, "update ip-10-0-1-7", <-rig.sent)
	require.Equal(t, []string{"Items"}, (<-rig.asked).Borrowed.Reach)
}

// The borrower may have a connection of its own with the ID of the lent one. What becomes of that one is nothing to a run on the other.
func TestABorrowedRunStandsWhenTheBorrowersOwnConnectionOfTheSameIDChanges(t *testing.T) {
	for name, change := range map[string]func(*borrowedRun, context.Context) error{
		"nothing": func(*borrowedRun, context.Context) error { return nil },
		"another is stopped": func(rig *borrowedRun, ctx context.Context) error {
			_, err := rig.ctrl.StopConnection(ctx, "gadgets", "other")
			return err
		},
		"it is stopped": func(rig *borrowedRun, ctx context.Context) error {
			_, err := rig.ctrl.StopConnection(ctx, "gadgets", borrowedRunConnection)
			return err
		},
		"it reaches another system, and waits for the person": func(rig *borrowedRun, ctx context.Context) error {
			rig.mu.Lock()
			rig.own = "moved"
			rig.mu.Unlock()
			_, err := rig.ctrl.LoadConnections(ctx, "gadgets")
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			rig := newBorrowedRun(t)
			host := testBorrowedRunContext(t)
			_, err := rig.ctrl.LoadConnections(host, "gadgets")
			require.NoError(t, err)
			for _, id := range []string{borrowedRunConnection, "other"} {
				_, err = rig.ctrl.StartConnection(host, "gadgets", id)
				require.NoError(t, err)
			}
			service, owner, offered := rig.person(t)
			descriptor := offered["poke"]
			changed := make(chan error, 2)
			rig.meanwhile = func() { changed <- change(rig, host) }
			request, err := json.Marshal(resourcev2.ActionRequest{
				Route: resourcev2.AccessRoute{Connection: borrowedRunConnection}, Action: "poke", ExpectedDescriptor: &descriptor, Input: noInput(),
			})
			require.NoError(t, err)
			_, err = service.Run(owner, "gadgets", "unary", string(request))
			require.NoError(t, err)
			require.NoError(t, <-rig.read)
			require.NoError(t, <-changed)
			<-rig.sent
			<-rig.sent
			<-rig.asked

			// The next run starts on the lent connection as if there were no other.
			_, err = service.Run(owner, "gadgets", "unary", string(request))
			require.NoError(t, err)
			require.NoError(t, <-rig.read)
		})
	}
}

// What was observed of the owner's connection before its configuration changed is not what a grant is made on.
func TestAnObservationFromBeforeAReconfigureIsReset(t *testing.T) {
	rig := newBorrowedRun(t)
	hub, ok := rig.ctrl.(interface {
		ObserveAgentActions(context.Context, string, resourcev2.AccessRoute) ([]sdkaction.Descriptor, actions.ActionObservation, error)
		Action(context.Context, string, resourcev2.ActionRequest) (resourcev2.Value, error)
		ObserveCatalog(context.Context, string, resourcev2.AccessRoute) (resourcev2.Catalog, hostresource.Observation, error)
	})
	require.True(t, ok)
	host := testBorrowedRunContext(t)
	route := resourcev2.AccessRoute{Connection: borrowedRunConnection}
	list, observation, err := hub.ObserveAgentActions(host, "gadgets", route)
	require.NoError(t, err)
	peek := list[slices.IndexFunc(list, func(d sdkaction.Descriptor) bool { return d.ID == "peek" })]
	_, observed, err := hub.ObserveCatalog(host, "widgets", route)
	require.NoError(t, err)

	rig.mu.Lock()
	rig.settings = "three"
	rig.mu.Unlock()
	_, err = rig.ctrl.LoadConnections(host, "widgets")
	require.NoError(t, err)
	_, err = rig.ctrl.StartConnection(host, "widgets", borrowedRunConnection)
	require.NoError(t, err)

	ctx := invocation.NewScope(invocation.KindAgent).Context(t.Context())
	ctx = connshare.WithOwnerPin(actions.WithActionObservation(ctx, observation), observed)
	_, err = actions.DispatchMCPConnectionAction(ctx, hub, "gadgets", resourcev2.ActionRequest{
		Route: route, Action: "peek", ExpectedDescriptor: &peek, Input: noInput(),
	})
	require.Equal(t, "RESET_REQUIRED", resourcev2.ErrorCode(err), "%v", err)
	require.Empty(t, rig.given, "the plugin is not called")
}

// A plan's whole way through the broker: the plugin reads and plans under a grant that writes nothing, the person is asked
// with the host's own reading, and the host writes the owner's object. A yes that a window sends with the call, of no
// question or of one that was never asked, is none.
func TestAPersonsPlanIsAskedAndWrittenByTheHost(t *testing.T) {
	for name, run := range map[string]func(*actions.Service, context.Context, string) (actions.RunResult, error){
		"a run": func(s *actions.Service, ctx context.Context, request string) (actions.RunResult, error) {
			return s.Run(ctx, "gadgets", "plan", request)
		},
		"with the yes of a form": func(s *actions.Service, ctx context.Context, request string) (actions.RunResult, error) {
			return s.RunApproved(ctx, "gadgets", "plan", request, "")
		},
		"with the yes of a question never asked": func(s *actions.Service, ctx context.Context, request string) (actions.RunResult, error) {
			return s.RunApproved(ctx, "gadgets", "plan", request, "made-up")
		},
	} {
		t.Run(name, func(t *testing.T) { plansAndAsks(t, run) })
	}
}

// planRequest is a run of the planned action on one object of the lent connection.
func (rig *borrowedRun) planRequest(t *testing.T, descriptor *sdkaction.Descriptor) string {
	t.Helper()
	target, err := rig.resources.ResolveTarget(testBorrowedRunContext(t), "widgets", hostresource.ResolveTargetRequest{
		Route: resourcev2.AccessRoute{Connection: borrowedRunConnection}, Type: "opaque/items", Representation: "native",
	})
	require.NoError(t, err)
	request, err := json.Marshal(map[string]any{
		"token": "6f3c1f0e-5d0a-4c0b-9a53-0c5a4f0f7a11",
		"route": resourcev2.AccessRoute{Connection: borrowedRunConnection}, "action": "drain", "expectedDescriptor": descriptor, "input": noInput(),
		"chosen": []resourcev2.ResourceReference{{Address: resourcev2.ResourceAddress{
			Provider: "widgets-provider", Authority: target.Target.Authority, Type: "opaque/items", ID: "ip-10-0-1-7", Scope: []resourcev2.ScopeEntry{},
		}, Incarnation: new("uid-1")}},
	})
	require.NoError(t, err)
	return string(request)
}

// An end of the borrower's own connection with the ID of the lent one is under way: a run on the lent one starts, whatever its lane. Of the lent one itself none does.
func TestABorrowedRunIsHeldByTheEndOfItsOwnersConnectionAlone(t *testing.T) {
	for _, action := range []string{"poke", "drain"} {
		for plugin, refused := range map[string]bool{"gadgets": false, "widgets": true} {
			t.Run(action+" while the one of "+plugin+" ends", func(t *testing.T) {
				rig := newBorrowedRun(t)
				service, owner, offered := rig.person(t)
				descriptor, lane := offered[action], "unary"
				encoded, err := json.Marshal(resourcev2.ActionRequest{
					Route: resourcev2.AccessRoute{Connection: borrowedRunConnection}, Action: action, ExpectedDescriptor: &descriptor, Input: noInput(),
				})
				require.NoError(t, err)
				request := string(encoded)
				if action == "drain" {
					request, lane = rig.planRequest(t, &descriptor), "plan"
				}
				ends, ok := rig.ctrl.(interface {
					Endings(ask actions.EndWindow) *actions.Endings
				})
				require.True(t, ok)
				release, _, err := ends.Endings(nil).PrepareConnection(t.Context(), plugin, borrowedRunConnection, "Disconnect", "disconnect")
				require.NoError(t, err)
				defer release()
				_, err = service.Run(owner, "gadgets", lane, request)
				if refused {
					require.ErrorContains(t, err, "is being stopped")
					require.Empty(t, rig.sent)
					return
				}
				require.NoError(t, err)
				require.NotEmpty(t, rig.sent)
			})
		}
	}
}

func plansAndAsks(t *testing.T, run func(*actions.Service, context.Context, string) (actions.RunResult, error)) {
	t.Helper()
	rig := newBorrowedRun(t)
	service, owner, offered := rig.person(t)
	descriptor := offered["drain"]
	request := rig.planRequest(t, &descriptor)
	result, err := run(service, owner, request)
	require.NoError(t, err)
	require.NotNil(t, result.Record)
	asked := <-rig.asked
	require.Equal(t, "action-plan", asked.Stage)
	require.Equal(t, "gadgets", asked.Borrowed.AsksID)
	require.Equal(t, []access.PlannedTarget{{
		Kind: "Items", ID: "ip-10-0-1-7", Chosen: true,
		Changes: []access.Change{{Path: "/spec/unschedulable", Name: "spec.unschedulable", Op: "add", Before: "", After: "true"}},
	}}, asked.Planned.Targets)
	require.Empty(t, asked.Planned.Dangers)
	require.Equal(t, "update ip-10-0-1-7", <-rig.sent)
	require.Equal(t, "closed under 7", <-rig.sent)
	// The plan of what was left found nothing: one question, one write.
	require.Empty(t, result.Message)
	require.Empty(t, rig.asked)
}

// The write that a borrowing plugin's own code makes through the broker is on the owner's connection, and is held to it: the action passed before it was protected.
func TestABorrowersOwnWriteIsNotSentToAProtectedConnection(t *testing.T) {
	rig := newBorrowedRun(t)
	port := &writegatetest.Port{Owner: "widgets", Connection: borrowedRunConnection, After: 1}
	rig.ctrl.WriteGate().Use(port)
	service, owner, offered := rig.person(t)
	descriptor := offered["poke"]
	request, err := json.Marshal(resourcev2.ActionRequest{
		Route: resourcev2.AccessRoute{Connection: borrowedRunConnection}, Action: "poke", ExpectedDescriptor: &descriptor, Input: noInput(),
	})
	require.NoError(t, err)
	_, _ = service.Run(owner, "gadgets", "unary", string(request)) // Its handler answers nothing of its write.
	refused := <-rig.read
	require.Equal(t, "FORBIDDEN", resourcev2.ErrorCode(refused))
	require.False(t, actions.OutcomeUnknown(refused))
	require.Equal(t, "enumerate", <-rig.sent)
	require.Empty(t, rig.sent, "the owner's plugin was asked to write")
	require.Len(t, port.Asked(), 2)
}
