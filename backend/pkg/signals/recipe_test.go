package signals_test

import (
	"context"
	"net"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"

	hub "github.com/omniviewdev/omniview/backend/pkg/signals"
	"github.com/omniviewdev/omniview/backend/pkg/signals/hubtest"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
	signalsplugin "github.com/omniviewdev/plugin-sdk/pkg/signals/plugin"
	"github.com/omniviewdev/plugin-sdk/pkg/signals/unit"
	signalspb "github.com/omniviewdev/plugin-sdk/proto/v1/signals"
)

// publishes is a plugin's server that sends the catalog as it is. The SDK's server refuses a recipe that a host cannot use,
// so only a server that is not the SDK's, an older plugin's, sends one.
type publishes struct {
	signalspb.UnimplementedSignalsPluginServer
	catalog signals.Catalog
	queries atomic.Int32
}

func (p *publishes) Describe(context.Context, *signalspb.DescribeRequest) (*signalspb.Catalog, error) {
	return p.catalog.ToProto(), nil
}

func (p *publishes) Query(context.Context, *signalspb.QueryRequest) (*signalspb.QueryResponse, error) {
	p.queries.Add(1)
	return nil, status.Error(codes.Unimplemented, "not read")
}

// overWire is the SDK's client of a plugin's server, which drops the recipes that it cannot use.
func overWire(t *testing.T, server signalspb.SignalsPluginServer) *signalsplugin.Client {
	t.Helper()
	listener := bufconn.Listen(1 << 16)
	served := grpc.NewServer()
	signalspb.RegisterSignalsPluginServer(served, server)
	var serving sync.WaitGroup
	serving.Go(func() { _ = served.Serve(listener) })
	connection, err := grpc.NewClient("passthrough:///signals",
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return listener.DialContext(ctx) }),
		grpc.WithTransportCredentials(insecure.NewCredentials()))
	require.NoError(t, err)
	t.Cleanup(func() {
		_ = connection.Close()
		served.Stop()
		serving.Wait()
	})
	return signalsplugin.NewClient(connection)
}

// A recipe that the client dropped is not a signal that its plugin serves itself: its plugin is never asked for it, a working
// source serves it in its place, and with none the signal is unsupported.
func TestADroppedRecipeIsNoSource(t *testing.T) {
	published := catalogOf(hubtest.Alpha, "cpu")
	published.Epoch = "1"
	published.Descriptors[0].Recipe = &signals.Recipe{ID: "another-signal", Unit: unit.None, Evaluator: "eval", Expression: "opaque"}

	t.Run("nothing else serves it", func(t *testing.T) {
		plugin := &publishes{catalog: published}
		h := configured(t, hub.Config{Providers: hubtest.Providers{hubtest.Alpha: overWire(t, plugin)}})
		catalog, err := h.Catalog(t.Context(), host(), catalogRequest(connection))
		require.NoError(t, err)
		require.Len(t, catalog.Descriptors, 1)
		require.Equal(t, signals.StatusUnsupported, catalog.Descriptors[0].Selected.Status)
		require.NotEmpty(t, catalog.Descriptors[0].Selected.Message)
		require.Empty(t, catalog.Descriptors[0].Alternatives)
		answer := mustQuery(t, h, current("a", "cpu"))
		require.Len(t, answer.Frames, 1)
		require.Equal(t, signals.StatusUnsupported, answer.Frames[0].Meta.Status)
		require.Zero(t, plugin.queries.Load())
	})

	t.Run("a working source serves it", func(t *testing.T) {
		plugin := &publishes{catalog: published}
		other := hubtest.NewFake()
		remote := catalogOf(hubtest.Beta, "cpu")
		remote.Descriptors[0].Source.Native = false
		other.SetCatalog(remote)
		other.OnQuery(func(_ context.Context, q signals.QueryRequest) (signals.QueryResponse, error) {
			return respond(numeric(remote.Descriptors[0].Source, "cpu", q.Subjects, 1)), nil
		})
		config := withSources(hubtest.NewFake(), other)
		config.Providers = hubtest.Providers{hubtest.Alpha: overWire(t, plugin), hubtest.Beta: other}
		h := configured(t, config)
		catalog, err := h.Catalog(t.Context(), host(), catalogRequest(connection))
		require.NoError(t, err)
		require.Len(t, catalog.Descriptors, 1)
		require.Equal(t, hubtest.Beta, catalog.Descriptors[0].Selected.Provider.Plugin)
		require.Equal(t, signals.StatusOK, catalog.Descriptors[0].Selected.Status)
		require.Empty(t, catalog.Descriptors[0].Alternatives, "a claim that serves nothing is not offered")
		answer := mustQuery(t, h, current("a", "cpu"))
		require.Equal(t, signals.StatusOK, answer.Frames[0].Meta.Status)
		require.Len(t, other.Queries(), 1)
		require.Zero(t, plugin.queries.Load())
	})
}

// A claim is the caller's: a change to what it holds does not reach the catalog that the next caller reads.
func TestAClaimsSlicesAreItsOwn(t *testing.T) {
	fake := hubtest.NewFake()
	catalog := catalogOf(hubtest.Alpha, "lines")
	catalog.Descriptors[0].Kind, catalog.Descriptors[0].Unit = signals.KindLogs, ""
	catalog.Descriptors[0].Dimensions = []signals.Dimension{{Key: "part", Label: "Part"}}
	catalog.Descriptors[0].Options = []signals.LogOption{{Kind: signals.LogOptionSince, Label: "Since"}}
	fake.SetCatalog(catalog)
	h := configured(t, hub.Config{Providers: hubtest.Providers{hubtest.Alpha: fake}})
	first, err := h.Catalog(t.Context(), host(), catalogRequest(connection))
	require.NoError(t, err)
	require.Len(t, first.Descriptors, 1)
	first.Descriptors[0].Selected.Descriptor.Dimensions[0].Label = "changed"
	first.Descriptors[0].Selected.Descriptor.Options[0].Label = "changed"
	second, err := h.Catalog(t.Context(), host(), catalogRequest(connection))
	require.NoError(t, err)
	require.Equal(t, "Part", second.Descriptors[0].Selected.Descriptor.Dimensions[0].Label)
	require.Equal(t, "Since", second.Descriptors[0].Selected.Descriptor.Options[0].Label)
}
