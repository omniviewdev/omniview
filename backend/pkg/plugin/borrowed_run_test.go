package plugin

import (
	"context"
	"encoding/json"
	"net"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/connshare"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/lifecycle"
	hostresource "github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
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

type borrowedRunApprover struct{ asked chan access.Confirmation }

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
	ctrl     hostresource.Controller
	read     chan error
	given    chan resourcev2.Value
	asked    chan access.Confirmation
	mu       sync.Mutex
	settings string
}

const borrowedRunConnection = "cluster"

// noInput is the input of an action without parameters.
func noInput() resourcev2.Value {
	return resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{}}
}

func newBorrowedRun(t *testing.T) *borrowedRun {
	t.Helper()
	rig := &borrowedRun{
		read: make(chan error, 1), given: make(chan resourcev2.Value, 1), asked: make(chan access.Confirmation, 1), settings: "one",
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

	resources, isShared := rig.ctrl.(connshare.Resources)
	require.True(t, isShared)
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
					Capabilities: []resourcev2.Capability{{Operation: resourcev2.OperationGet, Scope: resourcev2.QueryScope{}}},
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
		client := resourceplugin.NewClient(bufconnClient(t, func(server *grpc.Server) {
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
		Operations: []string{"catalog", "get"}, ResourceTypes: []string{"opaque/*"},
	}}}, resourcev2.Config[string]{
		Catalog: catalog("widgets-provider"),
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
		{Plugin: "widgets", Operations: []string{"catalog", "get"}, ResourceTypes: []string{"opaque/*"}},
	}}}, resourcev2.Config[string]{
		Catalog: catalog("gadgets-provider"),
		ConnectionActions: &resourcev2.ConnectionActionRegistration[string]{
			Actions: []sdkaction.Descriptor{{
				ID: "peek", Label: "Peek", Description: "Reads the connection.", Scope: sdkaction.ScopeConnection,
				Effect: sdkaction.EffectRead, ConnectionOwner: "widgets", Presentation: &sdkaction.Presentation{Agent: new(true)},
				ParamsSchema: &sdkaction.Schema{
					Properties: map[string]sdkaction.SchemaProperty{"node": {Type: sdkaction.SchemaString}}, AdditionalProperties: new(false),
				},
			}},
			Action: func(ctx context.Context, _ *string, request resourcev2.ActionRequest) (resourcev2.Value, error) {
				rig.given <- request.Input
				rig.read <- readBorrowed(ctx, request.Route)
				return resourcev2.Value{Kind: "null"}, nil
			},
		},
	}, binding)

	// The configuration of the owner's connection changes once after it is first listed.
	ctx := testBorrowedRunContext(t)
	_, err := rig.ctrl.LoadConnections(ctx, "widgets")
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
func (rig *borrowedRun) person(t *testing.T) (*actions.Service, context.Context, sdkaction.Descriptor) {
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
	require.Len(t, options, 1)
	return service, owner, options[0].Descriptor
}

func peekRequest(descriptor *sdkaction.Descriptor, input resourcev2.Value) resourcev2.ActionRequest {
	return resourcev2.ActionRequest{
		Route: resourcev2.AccessRoute{Connection: borrowedRunConnection}, Action: "peek", ExpectedDescriptor: descriptor, Input: input,
	}
}

func TestAPersonsBorrowedRunReadsTheOwnersConnectionThroughTheBroker(t *testing.T) {
	rig := newBorrowedRun(t)
	service, owner, descriptor := rig.person(t)
	request, err := json.Marshal(peekRequest(&descriptor, noInput()))
	require.NoError(t, err)
	_, err = service.Run(owner, "gadgets", "unary", string(request))
	require.NoError(t, err)
	require.NoError(t, <-rig.read)
}

// The window says which object the person chose an item on and which parameter takes which fact of it. The host takes the value
// from the object, says so in its question, and refuses before the question what it cannot say truly.
func TestTheHostFillsAParameterFromTheChosenObject(t *testing.T) {
	rig := newBorrowedRun(t)
	service, owner, descriptor := rig.person(t)
	object := func(typ, id string) resourcev2.ResourceReference {
		return resourcev2.ResourceReference{Address: resourcev2.ResourceAddress{
			Provider: "widgets-provider", Authority: "realm", Type: typ, ID: id,
			Scope: []resourcev2.ScopeEntry{{Dimension: "zone", Value: "west"}},
		}}
	}
	run := func(input resourcev2.Value, reference resourcev2.ResourceReference, fact string) error {
		encoded, err := json.Marshal(map[string]any{
			"request": peekRequest(&descriptor, input),
			"chosen":  actions.Chosen{Reference: reference, Fill: map[string]string{"node": fact}},
		})
		require.NoError(t, err)
		_, err = service.Run(owner, "gadgets", "chosen", string(encoded))
		return err
	}

	for fact, value := range map[string]string{"id": "ip-10-0-1-7", "scope.zone": "west"} {
		require.NoError(t, run(noInput(), object("opaque/items", "ip-10-0-1-7"), fact))
		asked := <-rig.asked
		require.Equal(t, []access.Given{{Name: "node", Value: value, From: "Items"}}, asked.Borrowed.Given)
		given := <-rig.given
		require.Equal(t, value, given.Map["node"].String)
		require.NoError(t, <-rig.read)
	}

	typed := resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{"node": {Kind: "string", String: "another"}}}
	for name, refused := range map[string]error{
		"a value of its own for a parameter the host fills": run(typed, object("opaque/items", "ip-10-0-1-7"), "id"),
		"an object with no such fact":                       run(noInput(), object("opaque/items", "ip-10-0-1-7"), "scope.rack"),
		"an object with no incarnation":                     run(noInput(), object("opaque/items", "ip-10-0-1-7"), "incarnation"),
		"a fact that the host does not know":                run(noInput(), object("opaque/items", "ip-10-0-1-7"), "labels"),
		"an object of a type that is not lent":              run(noInput(), object("secret/items", "token"), "id"),
	} {
		require.Error(t, refused, name)
	}
	require.Empty(t, rig.asked, "nothing is asked of what is refused")
	require.Empty(t, rig.given)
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
	require.Len(t, list, 1)
	_, observed, err := hub.ObserveCatalog(host, "widgets", route)
	require.NoError(t, err)

	// As the relay dispatches a call that the person approved: see mcprelay's dispatchHubAction.
	ctx := invocation.NewScope(invocation.KindAgent).Context(t.Context())
	ctx = connshare.WithOwnerPin(actions.WithActionObservation(ctx, observation), observed)
	_, err = actions.DispatchMCPConnectionAction(ctx, hub, "gadgets", resourcev2.ActionRequest{
		Route: route, Action: "peek", ExpectedDescriptor: &list[0], Input: noInput(),
	})
	require.NoError(t, err)
	require.NoError(t, <-rig.read)
}
