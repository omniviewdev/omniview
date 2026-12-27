package signals_test

import (
	"context"
	"net"
	"strconv"
	"sync"
	"sync/atomic"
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

// A metrics source that is slow to answer is waited for, longer than the description of a source is.
func TestAMetricsReadIsGivenFifteenSeconds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, fake := setup(t, "cpu")
		warm(t, h)
		fake.OnQuery(func(ctx context.Context, q signals.QueryRequest) (signals.QueryResponse, error) {
			require.Equal(t, 15*time.Second, q.Deadline)
			advance(10 * time.Second)
			return echo(ctx, q)
		})

		answer := mustQuery(t, h, current("a", "cpu"))

		require.Equal(t, signals.StatusOK, answer.Frames[0].Meta.Status)
	})
}

func TestADescriptionOfASourceStillEndsAfterFiveSeconds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, fake := setup(t, "cpu")
		release := make(chan struct{})
		fake.OnDescribe(func(context.Context, signals.DescribeRequest) (signals.Catalog, error) {
			<-release
			return signals.Catalog{}, nil
		})
		started := time.Now()

		_, _ = h.Catalog(t.Context(), host(), catalogRequest(connection))

		require.Equal(t, hub.CoalesceDelay+5*time.Second+hub.DeadlineGrace, time.Since(started))
		close(release)
	})
}

// Every slot that a source that does not answer could hold is one that another source waits for.
func TestOneSlowSourceLeavesSlotsForAnother(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, fake := setup(t, "cpu")
		_, err := h.Catalog(t.Context(), host(), catalogRequest("slow"))
		require.NoError(t, err)
		warm(t, h)
		release := make(chan struct{})
		var held atomic.Int32
		fake.OnQuery(func(ctx context.Context, q signals.QueryRequest) (signals.QueryResponse, error) {
			if q.Connection == "slow" {
				held.Add(1)
				<-release
			}
			return echo(context.WithoutCancel(ctx), q)
		})
		var waiting []<-chan queryReply
		for i := range hub.MaxJobs {
			q := current("a", "cpu")
			q.Subjects = []signals.QuerySubject{hubtest.Subject(hubtest.Alpha, "slow", "pods", strconv.Itoa(i))}
			waiting = append(waiting, start(t.Context(), h, host(), q))
			synctest.Wait()
			advance(hub.CoalesceDelay + hub.DispatchInterval)
		}
		require.EqualValues(t, hub.MaxSourceJobs, held.Load())
		require.Less(t, hub.MaxSourceJobs, hub.MaxJobs)
		started := time.Now()

		answer := mustQuery(t, h, current("a", "cpu"))

		require.Equal(t, signals.StatusOK, answer.Frames[0].Meta.Status)
		require.LessOrEqual(t, time.Since(started), hub.CoalesceDelay+hub.DispatchInterval)
		close(release)
		for _, reply := range waiting {
			<-reply
		}
	})
}
