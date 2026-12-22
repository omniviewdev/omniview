package mcprelay

import (
	"context"
	"net"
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
	logging "github.com/omniviewdev/plugin-sdk/log"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	resourceplugin "github.com/omniviewdev/plugin-sdk/pkg/resource/v2/plugin"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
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

func (s overTransport) IndexActions(ctx context.Context, _ string, route resourcev2.AccessRoute, _ string, _ resourcev2.Catalog) ([]sdkaction.Descriptor, error) {
	catalog, err := s.plugin.Catalog(ctx, resourcev2.CatalogRequest{Route: route, Refresh: false})
	if err != nil {
		return nil, err
	}
	return s.plugin.GetActions(resourcev2.WithCatalogRevision(ctx, catalog.Revision), route, catalog.Types[0].Type)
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
			listener := bufconn.Listen(1 << 20)
			server := grpc.NewServer(resourceplugin.ServerOptions()...)
			require.NoError(t, (&resourceplugin.GRPCPlugin{Impl: provider}).GRPCServer(nil, server))
			go func() { _ = server.Serve(listener) }()
			t.Cleanup(server.Stop)
			conn, err := grpc.NewClient("passthrough:///bufnet", grpc.WithTransportCredentials(insecure.NewCredentials()),
				grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return listener.Dial() }))
			require.NoError(t, err)
			t.Cleanup(func() { _ = conn.Close() })
			service := overTransport{
				retiringService: &retiringService{hubFake: &hubFake{declared: map[string][]sdkaction.Descriptor{"fixture": nil}, fakeConnections: &fakeConnections{
					connections: map[string][]sdktypes.Connection{"fixture": {{ID: "route-a", Name: "A"}}},
					states:      map[string][]resource.ConnectionState{},
				}}},
				plugin: resourceplugin.NewClient(conn),
			}
			relay := New(Options{Log: logging.NewNop(), Store: &memoryStore{}, Connections: service, Version: "test"})
			t.Cleanup(func() { require.NoError(t, relay.ServiceShutdown()) })
			require.NoError(t, relay.loadConfig())
			builder := fillOver(t, relay, "route-a")
			builder.Wait()
			require.EqualValues(t, 1, provider.reads.Load())

			builder.Request()
			builder.Wait()

			assert.EqualValues(t, 2, provider.reads.Load())
		})
	}
}
