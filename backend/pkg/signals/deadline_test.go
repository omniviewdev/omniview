package signals_test

import (
	"context"
	"net"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"

	hub "github.com/omniviewdev/omniview/backend/pkg/signals"
	"github.com/omniviewdev/omniview/backend/pkg/signals/hubtest"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
	signalsplugin "github.com/omniviewdev/plugin-sdk/pkg/signals/plugin"
)

// served is a hub over a provider that is reached through the SDK's server and client, as a plugin's is.
func served(t *testing.T, provider *hubtest.Fake) *hub.Hub {
	t.Helper()
	listener := bufconn.Listen(1 << 16)
	server := grpc.NewServer()
	signalsplugin.RegisterServer(server, provider)
	var serving sync.WaitGroup
	serving.Go(func() { _ = server.Serve(listener) })
	connection, err := grpc.NewClient("passthrough:///signals",
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return listener.DialContext(ctx) }),
		grpc.WithTransportCredentials(insecure.NewCredentials()))
	require.NoError(t, err)
	client := signalsplugin.NewClient(connection)
	h, err := hub.New(hub.Config{Providers: hubtest.Providers{hubtest.Alpha: client}, Policy: hubtest.Policy(nil)})
	require.NoError(t, err)
	t.Cleanup(func() {
		h.Close()
		_ = client.Close(context.Background())
		_ = connection.Close()
		server.Stop()
		serving.Wait()
	})
	return h
}

// A provider that uses its whole time and then answers what it has is heard: the hub waits longer than the time that
// it gave.
func TestAnAnswerAtTheProvidersDeadlineIsReceived(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake := hubtest.NewFake()
		fake.SetCatalog(catalogOf(hubtest.Alpha, "cpu"))
		fake.OnQuery(func(ctx context.Context, q signals.QueryRequest) (signals.QueryResponse, error) {
			<-ctx.Done()
			return echo(context.WithoutCancel(ctx), q)
		})
		h := served(t, fake)
		warm(t, h)

		answer := mustQuery(t, h, current("a", "cpu"))

		require.Empty(t, answer.NoData)
		require.Len(t, answer.Frames, 1)
		require.Equal(t, signals.StatusOK, answer.Frames[0].Meta.Status)
	})
}

func TestAProviderThatNeverAnswersStillEndsTheRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake := hubtest.NewFake()
		fake.SetCatalog(catalogOf(hubtest.Alpha, "cpu"))
		release := make(chan struct{})
		fake.OnQuery(func(ctx context.Context, q signals.QueryRequest) (signals.QueryResponse, error) {
			<-release
			return echo(context.WithoutCancel(ctx), q)
		})
		h := served(t, fake)
		warm(t, h)
		started := time.Now()

		answer := mustQuery(t, h, current("a", "cpu"))

		require.Equal(t, signals.StatusFailed, answer.Frames[0].Meta.Status)
		require.LessOrEqual(t, time.Since(started), hub.CoalesceDelay+hub.MetricDeadline+hub.DeadlineGrace)
		close(release)
	})
}
