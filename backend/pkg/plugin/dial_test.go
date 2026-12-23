package plugin

import (
	"context"
	"net"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"

	"github.com/omniviewdev/plugin-sdk/pkg/link"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	resourceplugin "github.com/omniviewdev/plugin-sdk/pkg/resource/v2/plugin"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

// claimingProvider states former ids and lists a connection that has them, beside how it signs in.
type claimingProvider struct{ resourcev2.Provider }

func (claimingProvider) Features(context.Context) (resourcev2.FeatureSet, error) {
	return resourcev2.FeatureSet{Traits: []resourcev2.Feature{resourcev2.FeatureConnectionSignIn, resourcev2.FeatureConnectionFormerIDs}}, nil
}

func (claimingProvider) connections() []types.Connection {
	return []types.Connection{{
		ID: "now", Name: "now", FormerIDs: types.FormerIDs{"before"},
		SignIn: link.SignIns{{Kind: link.KindAWSProfile, Value: "work@0011223344556677"}},
	}}
}

func (p claimingProvider) LoadConnections(context.Context) ([]types.Connection, error) {
	return p.connections(), nil
}

func (p claimingProvider) ListConnections(context.Context) ([]types.Connection, error) {
	return p.connections(), nil
}

func (p claimingProvider) GetConnection(context.Context, string) (types.Connection, error) {
	return p.connections()[0], nil
}

func (p claimingProvider) StopConnection(ctx context.Context, id string) (types.Connection, error) {
	return p.GetConnection(ctx, id)
}

func (p claimingProvider) StartConnection(context.Context, string) (types.ConnectionStatus, error) {
	connection := p.connections()[0]
	return types.ConnectionStatus{Status: types.ConnectionStatusConnected, Connection: &connection}, nil
}

func (p claimingProvider) CheckConnection(ctx context.Context, id string) (types.ConnectionStatus, error) {
	return p.StartConnection(ctx, id)
}

// Until the host acts on former ids it does not say that it reads them, so a plugin sends it neither the trait nor the
// member, and there is nothing to reach a page, an agent or another plugin. What else it announces stays.
func TestTheHostDoesNotAnnounceFormerConnectionIDs(t *testing.T) {
	listener := bufconn.Listen(1 << 16)
	server := grpc.NewServer()
	resourceplugin.RegisterServer(server, claimingProvider{})
	var serving sync.WaitGroup
	serving.Go(func() { _ = server.Serve(listener) })
	connection, err := grpc.NewClient("passthrough:///plugin", append(hostDialOptions(),
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return listener.DialContext(ctx) }),
		grpc.WithTransportCredentials(insecure.NewCredentials()))...)
	require.NoError(t, err)
	t.Cleanup(func() {
		_ = connection.Close()
		server.Stop()
		serving.Wait()
	})
	client := resourceplugin.NewClient(connection)

	features, err := client.Features(t.Context())
	require.NoError(t, err)
	require.NotContains(t, features.Traits, resourcev2.FeatureConnectionFormerIDs)
	require.Contains(t, features.Traits, resourcev2.FeatureConnectionSignIn)
	answered := map[string]types.Connection{}
	for name, list := range map[string]func(context.Context) ([]types.Connection, error){
		"load": client.LoadConnections, "list": client.ListConnections,
	} {
		listed, listErr := list(t.Context())
		require.NoError(t, listErr, name)
		require.Len(t, listed, 1, name)
		answered[name] = listed[0]
	}
	for name, one := range map[string]func(context.Context, string) (types.Connection, error){
		"get": client.GetConnection, "stop": client.StopConnection,
	} {
		answered[name], err = one(t.Context(), "now")
		require.NoError(t, err, name)
	}
	for name, ask := range map[string]func(context.Context, string) (types.ConnectionStatus, error){
		"start": client.StartConnection, "check": client.CheckConnection,
	} {
		status, askErr := ask(t.Context(), "now")
		require.NoError(t, askErr, name)
		require.NotNil(t, status.Connection, name)
		answered[name] = *status.Connection
	}
	for name, got := range answered {
		require.Empty(t, got.FormerIDs, name)
		require.NotEmpty(t, got.SignIn, name)
	}
}
