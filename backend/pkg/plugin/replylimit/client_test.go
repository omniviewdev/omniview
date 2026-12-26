package replylimit_test

import (
	"context"
	"net"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/test/bufconn"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/replylimit"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	resourceplugin "github.com/omniviewdev/plugin-sdk/pkg/resource/v2/plugin"
)

type owner struct{}

func (owner) Catalog(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
	return resourcev2.Catalog{Provider: "canonical", Revision: "catalog-1", Coverage: resourcev2.Coverage{Kind: "complete", Paths: []string{}}, Types: []resourcev2.ResourceType{{
		Type: "root/type", Representations: []resourcev2.Representation{{ID: "doc", Revision: "1"}},
		IdentityDimensions: []resourcev2.Dimension{}, QueryDimensions: []resourcev2.Dimension{},
		Capabilities: []resourcev2.Capability{{Operation: resourcev2.OperationGet, Scope: resourcev2.QueryScope{}}},
	}}}, nil
}

func (owner) Get(_ context.Context, in resourcev2.GetRequest) (resourcev2.Record, error) {
	return resourcev2.Record{Reference: in.Reference, Representation: resourcev2.Representation{ID: "doc", Revision: "1"},
		Body:     resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{"payload": {Kind: "string", String: strings.Repeat("s", 2048)}}},
		Coverage: resourcev2.Coverage{Kind: "complete", Paths: []string{}}}, nil
}

func TestAReservedLimitHoldsOneGetAndNothingElse(t *testing.T) {
	listener := bufconn.Listen(64 << 10)
	server := grpc.NewServer(resourceplugin.ServerOptions()...)
	resourceplugin.RegisterServer(server, owner{})
	go func() { _ = server.Serve(listener) }()
	conn, err := grpc.NewClient("passthrough:///owner", grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return listener.DialContext(ctx) }))
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close(); server.Stop(); _ = listener.Close() })
	client := replylimit.NewClient(conn)
	route := resourcev2.AccessRoute{Connection: "selected"}

	catalog, err := client.Catalog(replylimit.With(t.Context(), 1), resourcev2.CatalogRequest{Route: route})
	require.NoError(t, err, "the limit is a Get's alone")
	ctx := resourcev2.WithCatalogRevision(t.Context(), catalog.Revision)
	uid := "uid"
	get := resourcev2.GetRequest{Route: route, Representation: "doc", Reference: resourcev2.ResourceReference{Incarnation: &uid, Address: resourcev2.ResourceAddress{
		Provider: "canonical", Authority: "authority", Type: "root/type", ID: "root", Scope: []resourcev2.ScopeEntry{},
	}}}

	_, err = client.Get(replylimit.With(replylimit.With(ctx, 64), 4096), get)
	require.Error(t, err, "a reply over the narrower of two limits is refused")
	got, err := client.Get(ctx, get)
	require.NoError(t, err)
	assert.Len(t, got.Body.Map["payload"].String, 2048)
}

func TestTheHostSaysItReadsAFormsHints(t *testing.T) {
	listener := bufconn.Listen(64 << 10)
	announced := make(chan string, 1)
	server := grpc.NewServer(append(resourceplugin.ServerOptions(), grpc.ChainUnaryInterceptor(
		func(ctx context.Context, in any, _ *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
			values, _ := metadata.FromIncomingContext(ctx)
			select {
			case announced <- strings.Join(values.Get("omniview-resource-feature-extensions"), ","):
			default:
			}
			return next(ctx, in)
		}))...)
	resourceplugin.RegisterServer(server, owner{})
	go func() { _ = server.Serve(listener) }()
	conn, err := grpc.NewClient("passthrough:///owner", grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return listener.DialContext(ctx) }))
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close(); server.Stop(); _ = listener.Close() })

	_, err = replylimit.NewClient(conn).Catalog(t.Context(), resourcev2.CatalogRequest{Route: resourcev2.AccessRoute{Connection: "selected"}})
	require.NoError(t, err)
	// A plugin sends a title, a default and the read of a form only to a host that says so.
	assert.Contains(t, strings.Split(<-announced, ","), string(resourcev2.FeatureActionFormHints))
}

// agentsOwner offers one action to agents alone.
type agentsOwner struct{ owner }

func (agentsOwner) GetActions(context.Context, resourcev2.AccessRoute, string) ([]sdkaction.Descriptor, error) {
	return []sdkaction.Descriptor{{
		ID: "read-scale", Label: "Read scale", Scope: sdkaction.ScopeInstance, Effect: sdkaction.EffectRead,
		ParamsSchema: &sdkaction.Schema{}, Presentation: &sdkaction.Presentation{AgentOnly: true},
	}}, nil
}

// A plugin marks an action as one for agents alone only for a host that says it reads the mark: without it every person is offered the action.
func TestAPluginIsToldThatTheHostKeepsAnAgentsActionFromPeople(t *testing.T) {
	listener := bufconn.Listen(64 << 10)
	server := grpc.NewServer(resourceplugin.ServerOptions()...)
	resourceplugin.RegisterServer(server, agentsOwner{})
	go func() { _ = server.Serve(listener) }()
	conn, err := grpc.NewClient("passthrough:///owner", grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return listener.DialContext(ctx) }))
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close(); server.Stop(); _ = listener.Close() })
	client := replylimit.NewClient(conn)
	route := resourcev2.AccessRoute{Connection: "selected"}
	catalog, err := client.Catalog(t.Context(), resourcev2.CatalogRequest{Route: route})
	require.NoError(t, err)

	actions, err := client.GetActions(resourcev2.WithCatalogRevision(t.Context(), catalog.Revision), route, "root/type")

	require.NoError(t, err)
	require.Len(t, actions, 1)
	require.NotNil(t, actions[0].Presentation)
	assert.True(t, actions[0].Presentation.AgentOnly)
}
