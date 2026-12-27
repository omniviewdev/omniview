package plugin

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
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
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/derived"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/connshare"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/lifecycle"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/replylimit"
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

// borrowedRunApprover says yes. meanwhile is what happens while the person reads the question.
type borrowedRunApprover struct {
	asked     chan access.Confirmation
	meanwhile *func()
}

func (a borrowedRunApprover) Approve(_ context.Context, confirmation access.Confirmation) (bool, error) {
	a.asked <- confirmation
	if *a.meanwhile != nil {
		(*a.meanwhile)()
	}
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
	sent  chan string
	asked chan access.Confirmation
	// meanwhile runs before the person answers.
	meanwhile func()
	// holder is what the host holds objects through, as an open list of the owner's page does.
	holder    *derived.Holder
	resources connshare.Resources
	mu        sync.Mutex
	settings  string
	// closed says that the owner's object holds what the plan writes.
	closed atomic.Bool
}

const borrowedRunConnection = "cluster"

// noInput is the input of an action without parameters.
func noInput() resourcev2.Value {
	return resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{}}
}

func newBorrowedRun(t *testing.T) *borrowedRun {
	t.Helper()
	rig := &borrowedRun{
		read: make(chan error, 1), given: make(chan resourcev2.Value, 1), sent: make(chan string, 2), asked: make(chan access.Confirmation, 1), settings: "one",
	}
	pm := newTestManager(t)
	state := appstate.NewTestService(t)
	boundary := invocation.NewBoundary(activityBrokerRegistrar{})
	rig.ctrl = hostresource.NewController(testLogger(t), nil, state.PluginStore, boundary)
	rig.ctrl.Run(t.Context()) // Without an app the controller tells nobody.
	engine := derived.NewEngine(derived.Options{})
	engine.Start()
	rig.ctrl.SetDerived(engine)
	t.Cleanup(engine.Stop)
	rig.holder = engine.NewHolder()
	pm.configureConnectionSharing(rig.ctrl, boundary)
	brokered, ok := rig.ctrl.(interface{ SetBroker(*actions.Broker) })
	require.True(t, ok)
	brokered.SetBroker(actions.NewBroker(borrowedRunApprover{asked: rig.asked, meanwhile: &rig.meanwhile}))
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
					rig.read <- writeBorrowed(ctx, request.Route)
					return resourcev2.Value{Kind: "null"}, nil
				}
				rig.given <- request.Input
				rig.read <- readBorrowed(ctx, request.Route)
				return resourcev2.Value{Kind: "null"}, nil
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

// holds makes the host hold an object of the owner's connection, the only one of its type and id from then on.
func (rig *borrowedRun) holds(t *testing.T, typ, id, incarnation string) resourcev2.ResourceReference {
	t.Helper()
	target, err := rig.resources.ResolveTarget(testBorrowedRunContext(t), "widgets", hostresource.ResolveTargetRequest{
		Route: resourcev2.AccessRoute{Connection: borrowedRunConnection}, Type: "opaque/items", Representation: "native",
	})
	require.NoError(t, err)
	reference := resourcev2.ResourceReference{
		Address: resourcev2.ResourceAddress{
			Provider: "widgets-provider", Authority: target.Target.Authority, Type: typ, ID: id,
			Scope: []resourcev2.ScopeEntry{{Dimension: "zone", Value: "west"}},
		},
		Incarnation: &incarnation,
	}
	key, err := resourcev2.AddressKey(reference.Address)
	require.NoError(t, err)
	tx := rig.holder.Begin()
	tx.Upsert(derived.Observed{Key: key, Reference: &reference, Name: id, Version: "native"})
	tx.Commit()
	return reference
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

// runChosen is the window's run of an item with `fill`: the object it shows, and which parameter takes which fact of it.
func runChosen(
	owner context.Context, t *testing.T, service *actions.Service, descriptor *sdkaction.Descriptor,
	input resourcev2.Value, reference resourcev2.ResourceReference, fill map[string]string,
) error {
	t.Helper()
	encoded, err := json.Marshal(map[string]any{
		"request": peekRequest(descriptor, input),
		"chosen":  actions.Chosen{Reference: reference, Fill: fill},
	})
	require.NoError(t, err)
	_, err = service.Run(owner, "gadgets", "chosen", string(encoded))
	return err
}

// The window says which object the person chose an item on and which parameter takes which fact of it. The host takes the value
// from its own reading of that object, says so in its question, and refuses before the question what it cannot say truly.
func TestTheHostFillsAParameterFromTheChosenObject(t *testing.T) {
	rig := newBorrowedRun(t)
	service, owner, offered := rig.person(t)
	descriptor := offered["peek"]
	node := rig.holds(t, "opaque/items", "ip-10-0-1-7", "uid-1")
	run := func(input resourcev2.Value, reference resourcev2.ResourceReference, fact string) error {
		return runChosen(owner, t, service, &descriptor, input, reference, map[string]string{"node": fact})
	}

	// What the action declares and nothing is sent for is named too: the plugin picks it.
	note, short := access.Given{Name: "note", Unset: true}, access.Given{Name: "short", Unset: true}

	// The question names the object whichever fact of it is filled: an incarnation alone would say nothing to a person.
	object := &access.BorrowedObject{Kind: "Items", ID: "ip-10-0-1-7", Scope: []string{"zone=west"}}
	for fact, value := range map[string]string{"id": "ip-10-0-1-7", "scope.zone": "west", "incarnation": "uid-1"} {
		require.NoError(t, run(noInput(), node, fact))
		asked := <-rig.asked
		require.Equal(t, object, asked.Borrowed.Object)
		require.Equal(t, []access.Given{{Name: "node", Value: value, Filled: true}, note, short}, asked.Borrowed.Given)
		given := <-rig.given
		require.Equal(t, value, given.Map["node"].String)
		require.NoError(t, <-rig.read)
	}

	noted := resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{"note": {Kind: "string", String: "drain"}}}
	require.NoError(t, run(noted, node, "incarnation"))
	require.Equal(t, []access.Given{{Name: "node", Value: "uid-1", Filled: true}, {Name: "note", Value: "drain"}, short}, (<-rig.asked).Borrowed.Given)
	<-rig.given
	require.NoError(t, <-rig.read)

	// A filled value is held to the action's schema as a typed one is, before the person is asked.
	require.Error(t, runChosen(owner, t, service, &descriptor, noInput(), node, map[string]string{"short": "id"}))
	require.Empty(t, rig.asked)
	require.Empty(t, rig.given)

	// What the window says of the object is only what the host looks it up by: an object the host does not hold as it is said
	// is refused, so no value of it is one the window made up.
	tampered := func(change func(*resourcev2.ResourceReference)) resourcev2.ResourceReference {
		reference := node
		reference.Address.Scope = slices.Clone(node.Address.Scope)
		change(&reference)
		return reference
	}
	typed := resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{"node": {Kind: "string", String: "another"}}}
	secret := rig.holds(t, "secret/items", "token", "uid-2")
	for name, refused := range map[string]error{
		"a value of its own for a parameter the host fills": run(typed, node, "id"),
		"an object with no such fact":                       run(noInput(), node, "scope.rack"),
		"a fact that the host does not know":                run(noInput(), node, "labels"),
		"an object of a type that is not lent":              run(noInput(), secret, "id"),
		"a name the host holds nothing of": run(noInput(), tampered(func(r *resourcev2.ResourceReference) {
			r.Address.ID = "ip-10-0-9-9"
		}), "id"),
		"a scope the host holds nothing of": run(noInput(), tampered(func(r *resourcev2.ResourceReference) {
			r.Address.Scope[0].Value = "east"
		}), "scope.zone"),
		"another incarnation than the host holds": run(noInput(), tampered(func(r *resourcev2.ResourceReference) {
			r.Incarnation = new("uid-0")
		}), "incarnation"),
	} {
		require.Error(t, refused, name)
	}
	require.Empty(t, rig.asked, "nothing is asked of what is refused")
	require.Empty(t, rig.given)

	// The window knows the refusal of an object that changed by these, and says it in its own words.
	var refused *apperror.AppError
	require.ErrorAs(t, run(noInput(), tampered(func(r *resourcev2.ResourceReference) { r.Address.ID = "ip-10-0-9-9" }), "id"), &refused)
	require.Equal(t, "CONFLICT", refused.Code)
	require.Equal(t, "The object you chose is gone, or another one is in its place. Choose it again.", refused.Detail)
	require.True(t, refused.NotDispatched)
}

// The tracked lane is the one that every write of a window takes. The window says the host's sentence only of a refusal that
// the host marks as nothing sent, and its own test reads the envelope that this one holds the lane to.
func TestAChangedObjectIsRefusedOnTheTrackedLaneAsNothingSent(t *testing.T) {
	rig := newBorrowedRun(t)
	service, owner, offered := rig.person(t)
	descriptor := offered["poke"]
	node := rig.holds(t, "opaque/items", "ip-10-0-1-7", "uid-1")
	node.Address.ID = "ip-10-0-9-9"
	encoded, err := json.Marshal(map[string]any{
		"pluginID": "gadgets", "presentation": resourcev2.ActivityPresentation{Title: "Poke"},
		"request": resourcev2.ActionRequest{
			Route: resourcev2.AccessRoute{Connection: borrowedRunConnection}, Action: "poke", ExpectedDescriptor: &descriptor, Input: noInput(),
		},
		"chosen": actions.Chosen{Reference: node, Fill: map[string]string{"node": "id"}},
	})
	require.NoError(t, err)

	_, err = service.Run(owner, "gadgets", "tracked", string(encoded))
	require.Error(t, err)
	var envelope map[string]any
	require.NoError(t, json.Unmarshal([]byte(err.Error()), &envelope))
	delete(envelope, "requestId")
	answered, err := json.Marshal(envelope)
	require.NoError(t, err)
	held, err := os.ReadFile(filepath.Join("testdata", "object_changed_refusal.json"))
	require.NoError(t, err)
	require.JSONEq(t, string(held), string(answered))
	require.Empty(t, rig.asked)
	require.Empty(t, rig.sent)
}

// The object is held to the incarnation it had when the person was asked: another one in its place at the answer is not acted on.
func TestAnObjectReplacedWhileThePersonIsAskedIsNotActedOn(t *testing.T) {
	rig := newBorrowedRun(t)
	service, owner, offered := rig.person(t)
	descriptor := offered["peek"]
	node := rig.holds(t, "opaque/items", "ip-10-0-1-7", "uid-1")
	rig.meanwhile = func() { rig.holds(t, "opaque/items", "ip-10-0-1-7", "uid-2") }

	err := runChosen(owner, t, service, &descriptor, noInput(), node, map[string]string{"node": "id"})
	require.ErrorContains(t, err, "The object you chose is gone, or another one is in its place.")
	require.Len(t, rig.asked, 1)
	require.Empty(t, rig.given, "the plugin is not called")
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

func plansAndAsks(t *testing.T, run func(*actions.Service, context.Context, string) (actions.RunResult, error)) {
	t.Helper()
	rig := newBorrowedRun(t)
	service, owner, offered := rig.person(t)
	descriptor := offered["drain"]
	target, err := rig.resources.ResolveTarget(testBorrowedRunContext(t), "widgets", hostresource.ResolveTargetRequest{
		Route: resourcev2.AccessRoute{Connection: borrowedRunConnection}, Type: "opaque/items", Representation: "native",
	})
	require.NoError(t, err)
	request, err := json.Marshal(map[string]any{
		"token": "6f3c1f0e-5d0a-4c0b-9a53-0c5a4f0f7a11",
		"route": resourcev2.AccessRoute{Connection: borrowedRunConnection}, "action": "drain", "expectedDescriptor": &descriptor, "input": noInput(),
		"chosen": []resourcev2.ResourceReference{{Address: resourcev2.ResourceAddress{
			Provider: "widgets-provider", Authority: target.Target.Authority, Type: "opaque/items", ID: "ip-10-0-1-7", Scope: []resourcev2.ScopeEntry{},
		}, Incarnation: new("uid-1")}},
	})
	require.NoError(t, err)
	result, err := run(service, owner, string(request))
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
