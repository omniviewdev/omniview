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

	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	"github.com/omniviewdev/omniview/backend/pkg/toolcatalog"
	logging "github.com/omniviewdev/plugin-sdk/log"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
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
	// one keeps the catalog reads apart. The SDK keeps one catalog of a plugin, and two reads that cross can each be sent
	// it again whatever their order: what is counted here is what the order of the reads costs.
	one    *sync.Mutex
	plugin interface {
		Catalog(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error)
		GetActions(context.Context, resourcev2.AccessRoute, string) ([]sdkaction.Descriptor, error)
	}
}

func (s overTransport) Catalog(ctx context.Context, _ string, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
	s.one.Lock()
	defer s.one.Unlock()
	return s.plugin.Catalog(ctx, request)
}

func (s overTransport) IndexActions(ctx context.Context, _ string, route resourcev2.AccessRoute, typ string, _ resourcev2.Catalog) ([]sdkaction.Descriptor, error) {
	catalog, err := s.Catalog(ctx, "fixture", resourcev2.CatalogRequest{Route: route, Refresh: false})
	if err != nil {
		return nil, err
	}
	return s.plugin.GetActions(resourcev2.WithCatalogRevision(ctx, catalog.Revision), route, typ)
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
		one: new(sync.Mutex),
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

// The transport keeps one catalog of a plugin, so the fill's reads stay on one connection while it has some: a catalog is
// sent a few times for each connection (its types, its actions, one first read beside another connection's), not once for
// each read.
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
	assert.LessOrEqual(t, sent.Load(), int32(4*len(connections)))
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
