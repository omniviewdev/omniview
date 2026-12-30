package mcprelay

import (
	"context"
	"net"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/backend/pkg/toolcatalog"
	"github.com/omniviewdev/omniview/internal/appstate"
	logging "github.com/omniviewdev/plugin-sdk/log"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	resourceplugin "github.com/omniviewdev/plugin-sdk/pkg/resource/v2/plugin"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
	resourcepb "github.com/omniviewdev/plugin-sdk/proto/resource/v2"
)

// failingActions is a plugin whose first read of a type's actions fails as answer says.
type failingActions struct {
	*generatedNativeSource
	answer error
	reads  atomic.Int32
}

func (p *failingActions) GetActions(ctx context.Context, route resourcev2.AccessRoute, typ string) ([]sdkaction.Descriptor, error) {
	if typ != "" && p.reads.Add(1) == 1 {
		return nil, p.answer
	}
	return p.generatedNativeSource.GetActions(ctx, route, typ)
}

// overTransport reads the actions of a type through the SDK's own client of a plugin, under the revision that the plugin's
// catalog answers, as the hub's index read does.
type overTransport struct {
	*retiringService
	plugin interface {
		Catalog(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error)
		GetActions(context.Context, resourcev2.AccessRoute, string) ([]sdkaction.Descriptor, error)
	}
}

func (s overTransport) Catalog(ctx context.Context, _ string, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
	return s.plugin.Catalog(ctx, request)
}

// IndexActions and ConfirmIndex ask the plugin what the hub's do.
func (s overTransport) IndexActions(
	ctx context.Context, _ string, route resourcev2.AccessRoute, typ string, catalog resourcev2.Catalog,
) ([]sdkaction.Descriptor, actions.Stamp, error) {
	var under actions.Stamp
	list, err := s.plugin.GetActions(resourcev2.WithCatalogRevision(ctx, catalog.Revision), route, typ)
	return list, under, err
}

func (s overTransport) ConfirmIndex(
	ctx context.Context, _ string, route resourcev2.AccessRoute, catalog resourcev2.Catalog, _ actions.Stamp,
) error {
	current, err := s.plugin.Catalog(ctx, resourcev2.CatalogRequest{Route: route, Refresh: false})
	if err == nil && current.Revision != catalog.Revision {
		err = resourcev2.NewError("RESET_REQUIRED", "The catalog moved.")
	}
	return err
}

// pluginOverTransport is a relay over the SDK's client of provider, with the connections given.
func pluginOverTransport(t *testing.T, provider resourcev2.Provider, connections []string, options ...grpc.ServerOption) *Relay {
	t.Helper()
	listener := bufconn.Listen(1 << 20)
	server := grpc.NewServer(append(resourceplugin.ServerOptions(), options...)...)
	require.NoError(t, (&resourceplugin.GRPCPlugin{Impl: provider}).GRPCServer(nil, server))
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)
	conn, err := grpc.NewClient("passthrough:///bufnet", grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return listener.Dial() }))
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	configured := make([]sdktypes.Connection, len(connections))
	for i, id := range connections {
		configured[i] = sdktypes.Connection{ID: id, Name: id}
	}
	service := overTransport{
		retiringService: &retiringService{hubFake: &hubFake{declared: map[string][]sdkaction.Descriptor{"fixture": nil}, fakeConnections: &fakeConnections{
			connections: map[string][]sdktypes.Connection{"fixture": configured},
			states:      map[string][]resource.ConnectionState{},
		}}},
		plugin: resourceplugin.NewClient(conn),
	}
	relay := New(Options{Log: logging.NewNop(), Store: &memoryStore{}, Connections: service, Version: "test"})
	t.Cleanup(func() { require.NoError(t, relay.ServiceShutdown()) })
	require.NoError(t, relay.loadConfig())
	return relay
}

// stableCatalogs is a plugin that keeps one catalog for each connection, so that the transport need not send it again.
type stableCatalogs struct {
	*generatedNativeSource
	mu       sync.Mutex
	catalogs map[string]*resourcev2.Catalog
}

func (p *stableCatalogs) ImmutableCatalog(ctx context.Context, request resourcev2.CatalogRequest) (*resourcev2.Catalog, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if known := p.catalogs[request.Route.Connection]; known != nil {
		return known, nil
	}
	catalog, err := p.generatedNativeSource.Catalog(ctx, request)
	if err != nil {
		return nil, err
	}
	p.catalogs[request.Route.Connection] = &catalog
	return &catalog, nil
}

func (p *stableCatalogs) Catalog(ctx context.Context, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
	catalog, err := p.ImmutableCatalog(ctx, request)
	if err != nil {
		return resourcev2.Catalog{}, err
	}
	return *catalog, nil
}

// The transport keeps one catalog of a plugin, and the fill reads a plugin one read at a time, one connection after
// another: a catalog is sent twice for each connection, for its types and for its actions, not once for each read.
func TestTheFillDoesNotMakeThePluginSendItsCatalogForEachRead(t *testing.T) {
	epoch, err := resourcev2.NewCatalogBindingEpoch()
	require.NoError(t, err)
	provider := &stableCatalogs{
		generatedNativeSource: &generatedNativeSource{epoch: epoch, revision: "one", actions: true, typeCount: 30},
		catalogs:              map[string]*resourcev2.Catalog{},
	}
	var sent atomic.Int32
	count := grpc.ChainUnaryInterceptor(func(ctx context.Context, request any, _ *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
		response, callErr := next(ctx, request)
		if answered, ok := response.(*resourcepb.Response); ok && answered.GetCatalog() != nil {
			sent.Add(1)
		}
		return response, callErr
	})
	connections := []string{"route-a", "route-b", "route-c", "route-d"}
	relay := pluginOverTransport(t, provider, connections, count)

	builder := fillOver(t, relay, connections...)
	builder.Wait()

	actions := 0
	for _, entry := range builder.Snapshot().Entries {
		if entry.Lane == toolcatalog.LaneAction {
			actions++
			require.Len(t, entry.Connections, len(connections), entry.ID)
		}
	}
	require.Equal(t, 30, actions)
	t.Log("full catalogs sent:", sent.Load())
	assert.LessOrEqual(t, sent.Load(), int32(2*len(connections)))
}

// Over the controller and its hub, a plugin that cannot confirm a catalog sends the whole of it once for the types of a
// connection and once for each 32 types whose actions were listed, not once for each type.
func TestAFillReadsACatalogOnceForManyTypes(t *testing.T) {
	epoch, err := resourcev2.NewCatalogBindingEpoch()
	require.NoError(t, err)
	// Its calls are counted with no lock of its own, and the fill reads one plugin one at a time.
	provider := &generatedNativeSource{epoch: epoch, revision: "one", actions: true, typeCount: 30}
	var sent atomic.Int32
	listener := bufconn.Listen(1 << 20)
	server := grpc.NewServer(append(resourceplugin.ServerOptions(),
		grpc.ChainUnaryInterceptor(func(ctx context.Context, request any, _ *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
			response, callErr := next(ctx, request)
			if answered, ok := response.(*resourcepb.Response); ok && answered.GetCatalog() != nil {
				sent.Add(1)
			}
			return response, callErr
		}))...)
	require.NoError(t, (&resourceplugin.GRPCPlugin{Impl: provider}).GRPCServer(nil, server))
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)
	conn, err := grpc.NewClient("passthrough:///bufnet", grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return listener.Dial() }))
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })

	service, relay := relayOverHub(t, conn)
	connections := []string{"route-a", "route-b", "route-c", "route-d"}
	builder := toolcatalog.New(toolcatalog.Options{
		Context: invocation.HostContext(context.Background()),
		Source:  connectedSource{catalogSource: catalogSource{relay: relay}, plugin: "alpha", connections: connections},
	})
	t.Cleanup(builder.Close)
	builder.Build(invocation.HostContext(t.Context()))
	t.Cleanup(builder.HoldResources())
	builder.Wait()

	require.True(t, builder.Snapshot().ResourcesComplete)
	require.EqualValues(t, 120, service.actionReads.Load())
	t.Log("full catalogs sent:", sent.Load())
	assert.LessOrEqual(t, sent.Load(), int32(2*len(connections)))
}

// relayOverHub is a relay over the controller and its hub, with conn's plugin as alpha.
func relayOverHub(t *testing.T, conn *grpc.ClientConn) (*countingService, *Relay) {
	t.Helper()
	state := appstate.NewTestService(t)
	authority := NewAuthority()
	ctrl := resource.NewController(logging.NewNop(), nil, state.PluginStore, invocation.NewBoundary(authority))
	ctrl.Run(context.Background())
	require.NoError(t, ctrl.OnPluginStart("alpha", config.PluginMeta{}, plugintypes.NewInProcessBackend(plugintypes.InProcessBackendConfig{
		Providers: map[string]interface{}{"resource": resourceplugin.NewClient(conn)},
	})))
	shutdown, ok := ctrl.(interface{ ServiceShutdown() error })
	require.True(t, ok)
	// The SDK's client has no connection to close.
	t.Cleanup(func() {
		_ = ctrl.OnPluginStop("alpha", config.PluginMeta{})
		_ = shutdown.ServiceShutdown()
	})
	hub, ok := ctrl.(countedHub)
	require.True(t, ok)
	service := &countingService{Controller: ctrl, hub: hub}
	relay := New(Options{Log: logging.NewNop(), Store: &memoryStore{}, Connections: service, Authority: authority, Version: "test"})
	t.Cleanup(func() { require.NoError(t, relay.ServiceShutdown()) })
	require.NoError(t, relay.loadConfig())
	return service, relay
}

// Builds that arrive while actions are listed leave the lists to be confirmed by a later pass: the hub's stamp of a route
// that did not move is the same there, and the types are not listed again and again.
func TestFrequentBuildsDoNotStopAFillOverTheHub(t *testing.T) {
	epoch, err := resourcev2.NewCatalogBindingEpoch()
	require.NoError(t, err)
	provider := &generatedNativeSource{epoch: epoch, revision: "one", actions: true, typeCount: 40}
	listener := bufconn.Listen(1 << 20)
	server := grpc.NewServer(resourceplugin.ServerOptions()...)
	require.NoError(t, (&resourceplugin.GRPCPlugin{Impl: provider}).GRPCServer(nil, server))
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)
	conn, err := grpc.NewClient("passthrough:///bufnet", grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return listener.Dial() }))
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	service, relay := relayOverHub(t, conn)
	builder := toolcatalog.New(toolcatalog.Options{
		Context: invocation.HostContext(context.Background()),
		Source:  connectedSource{catalogSource: catalogSource{relay: relay}, plugin: "alpha", connections: []string{"route-a"}},
	})
	t.Cleanup(builder.Close)
	var builds atomic.Int32
	service.onRead = func(read int32) {
		// The builds stop at last, so that the test ends also where no list is ever confirmed.
		if read%20 == 0 && builds.Add(1) <= 100 {
			builder.Request()
		}
	}
	builder.Build(invocation.HostContext(t.Context()))
	t.Cleanup(builder.HoldResources())
	builder.Wait()

	require.True(t, builder.Snapshot().ResourcesComplete)
	assert.LessOrEqual(t, service.actionReads.Load(), int32(45))
}

// refusedCatalog answers every catalog with a gRPC status, as a plugin's transport does.
type refusedCatalog struct {
	*retiringService
	code codes.Code
}

func (s refusedCatalog) Catalog(context.Context, string, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
	return resourcev2.Catalog{}, status.Error(s.code, "no")
}

// The class of a catalog that was not answered says whether it is denied or may answer later.
func TestACatalogRefusedOverTheTransportHasItsClass(t *testing.T) {
	for _, one := range []struct {
		code  codes.Code
		class string
	}{
		{codes.PermissionDenied, "FORBIDDEN"}, {codes.Unauthenticated, "UNAUTHORIZED"}, {codes.Unimplemented, "UNSUPPORTED"},
		{codes.Unavailable, "UNAVAILABLE"}, {codes.DeadlineExceeded, "TIMEOUT"},
	} {
		service := refusedCatalog{retiringService: &retiringService{hubFake: &hubFake{fakeConnections: &fakeConnections{}}}, code: one.code}
		relay := New(Options{Log: logging.NewNop(), Store: &memoryStore{}, Connections: service, Version: "test"})
		require.NoError(t, relay.loadConfig())

		_, err := catalogSource{relay: relay}.ResourceTypes(t.Context(), "fixture", "route-a")

		assert.Equal(t, one.class, resourcev2.ErrorCode(err), one.code.String())
		require.NoError(t, relay.ServiceShutdown())
	}
}

// refusingPlugin answers its catalog until it is told to refuse it.
type refusingPlugin struct {
	*generatedNativeSource
	refusal atomic.Pointer[string]
}

func (p *refusingPlugin) Catalog(ctx context.Context, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
	if code := p.refusal.Load(); code != nil {
		return resourcev2.Catalog{}, resourcev2.NewError(*code, "no")
	}
	return p.generatedNativeSource.Catalog(ctx, request)
}

// asTheController answers as the controller does: with the host's own error over the plugin's.
type asTheController struct{ overTransport }

func (s asTheController) Catalog(ctx context.Context, plugin string, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
	catalog, err := s.overTransport.Catalog(ctx, plugin, request)
	if err != nil {
		return catalog, apperror.ForResource(err, "")
	}
	return catalog, nil
}

// Every denial reaches the fill as one, from a plugin's transport and as the controller answers it, and drops what an
// accepted catalog had given.
func TestADeniedCatalogReachesTheFillAsADenial(t *testing.T) {
	for _, code := range []string{"FORBIDDEN", "PERMISSION_DENIED", "UNAUTHORIZED", "GRANT_DENIED", "UNSUPPORTED"} {
		for name, controller := range map[string]bool{"transport": false, "controller": true} {
			t.Run(code+"/"+name, func(t *testing.T) {
				epoch, err := resourcev2.NewCatalogBindingEpoch()
				require.NoError(t, err)
				provider := &refusingPlugin{generatedNativeSource: &generatedNativeSource{epoch: epoch, revision: "one"}}
				relay := pluginOverTransport(t, provider, []string{"route-a"})
				if controller {
					service, ok := relay.connections.(overTransport)
					require.True(t, ok)
					relay.connections = asTheController{service}
				}
				builder := fillOver(t, relay, "route-a")
				builder.Wait()
				listed := func() int {
					var count int
					for _, entry := range builder.Snapshot().Entries {
						if entry.Lane == toolcatalog.LaneOp {
							count++
						}
					}
					return count
				}
				require.Positive(t, listed())

				provider.refusal.Store(&code)
				_, err = catalogSource{relay: relay}.ResourceTypes(t.Context(), "fixture", "route-a")
				t.Log("the fill sees", resourcev2.ErrorCode(err))
				builder.Request()
				builder.Wait()

				assert.Zero(t, listed(), "the fill saw %s", resourcev2.ErrorCode(err))
			})
		}
	}
}

// isolatingConnections answers the states of the connections of every plugin but one, as the controller does when a read
// of that one's fails.
type isolatingConnections struct{ *fakeConnections }

func (s isolatingConnections) DiscoverConnectionStates(context.Context, string) (map[string][]resource.ConnectionState, error) {
	return map[string][]resource.ConnectionState{"answered": {}}, nil
}

// The plugins with connections whose states were not answered are named, and the inventory is complete all the same.
func TestTheInventoryNamesThePluginsThatDidNotAnswer(t *testing.T) {
	service := isolatingConnections{&fakeConnections{connections: map[string][]sdktypes.Connection{
		"silent": {{ID: "c1", Name: "one"}}, "answered": {{ID: "c2", Name: "two"}}, "also-silent": {{ID: "c3", Name: "three"}},
	}}}
	relay := New(Options{Log: logging.NewNop(), Store: &memoryStore{}, Connections: service, Version: "test"})
	t.Cleanup(func() { require.NoError(t, relay.ServiceShutdown()) })
	require.NoError(t, relay.loadConfig())

	inventory := catalogSource{relay: relay}.Inventory(t.Context())

	assert.Equal(t, []string{"also-silent", "silent"}, inventory.Unanswered)
	assert.True(t, inventory.Complete)
}

// A read of a type's actions that the transport timed out, ended or lost says nothing of the type: it is made again.
func TestAnActionReadThatTheTransportLostIsMadeAgain(t *testing.T) {
	for name, answer := range map[string]error{
		"deadline": context.DeadlineExceeded, "cancelled": context.Canceled, "unavailable": status.Error(codes.Unavailable, "gone"),
	} {
		t.Run(name, func(t *testing.T) {
			epoch, err := resourcev2.NewCatalogBindingEpoch()
			require.NoError(t, err)
			provider := &failingActions{generatedNativeSource: &generatedNativeSource{epoch: epoch, revision: "one", actions: true}, answer: answer}
			builder := fillOver(t, pluginOverTransport(t, provider, []string{"route-a"}), "route-a")
			builder.Wait()
			require.EqualValues(t, 1, provider.reads.Load())

			builder.Request()
			builder.Wait()

			assert.EqualValues(t, 2, provider.reads.Load())
		})
	}
}
