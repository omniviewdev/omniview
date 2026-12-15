package mcprelay

import (
	"context"
	"fmt"
	"runtime"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

	logging "github.com/omniviewdev/plugin-sdk/log"
)

// BenchmarkResourceUpdatedFanout is the notification that a resource changed, from the relay to 32 sessions that subscribed to it
// over memory: from the send to the last session having it. The send is the relay's own, past the interval, so the benchmark
// measures what the server does for each session, the gate of each notification included.
func BenchmarkResourceUpdatedFanout(b *testing.B) {
	const sessions = 32
	relay := New(Options{
		Log: logging.NewNop(), Tools: &fakeTools{}, Version: "bench",
		Resources: []ResourceProvider{newWatchedResources(fixtureResources()...)},
	})
	require.NoError(b, relay.loadConfig())
	relay.mu.Lock()
	relay.cfg.Enabled = true
	relay.authority.UpdatePolicy(relay.cfg)
	relay.projectProvidersLocked()
	relay.mu.Unlock()
	ctx, cancel := context.WithCancel(context.Background())
	b.Cleanup(cancel)
	received := make(chan struct{}, sessions)
	for range sessions {
		clientTransport, serverTransport := mcp.NewInMemoryTransports()
		server, err := relay.server.Connect(relay.authority.Authenticate(ctx), serverTransport, nil)
		require.NoError(b, err)
		b.Cleanup(func() { _ = server.Close() })
		client, err := mcp.NewClient(&mcp.Implementation{Name: "bench", Version: "0"}, &mcp.ClientOptions{
			ResourceUpdatedHandler: func(context.Context, *mcp.ResourceUpdatedNotificationRequest) { received <- struct{}{} },
		}).Connect(ctx, clientTransport, &mcp.ClientSessionOptions{ProtocolVersion: "2025-11-25"})
		require.NoError(b, err)
		b.Cleanup(func() { _ = client.Close() })
		require.NoError(b, client.Subscribe(ctx, &mcp.SubscribeParams{URI: fixtureContext}))
	}
	b.ReportAllocs()
	for b.Loop() {
		relay.sendResourceUpdated(fixtureContext)
		for range sessions {
			<-received
		}
	}
}

// BenchmarkSubscriptionsRevalidate is what a change of the policy or of the lists adds for the subscriptions that the relay holds:
// each of the 1,024 that the relay allows is held to the rule of a read again, over the lists of 20 plugins with 1,000 entries,
// under the relay's lock.
func BenchmarkSubscriptionsRevalidate(b *testing.B) {
	const sessions, each = maxSubscriptions / maxSessionSubscriptions, maxSessionSubscriptions
	relay := providersRelay(b, 20, 50)
	table := newSubscriptions(wallClock{}, func(string) {}, func(error) {})
	b.Cleanup(table.close)
	for i := range sessions {
		life, end := context.WithCancel(context.Background())
		b.Cleanup(end)
		owner := &authoritySession{id: "bench", epoch: 0, ctx: life, cancel: end}
		key := new(mcp.ServerSession)
		for j := range each {
			plugin, doc := (i*each+j)/50%20, (i*each+j)%50
			_, err := table.subscribe(context.Background(), key, owner, fmt.Sprintf("omniview://plugins/fixture-plugin-%02d/doc-%04d", plugin, doc),
				func(context.Context, func()) (func(), error) { return func() {}, nil })
			if err != nil {
				b.Fatal(err)
			}
		}
	}
	b.ReportAllocs()
	for b.Loop() {
		table.revalidate(&relay.lists, &relay.cfg)
	}
}

// BenchmarkSubscriptionsHeld is what the table keeps for subscriptions: 16 sessions of 64 subscriptions each, which is the bound
// of the relay, in bytes for each subscription and for each session, with the watches of a provider that keeps nothing.
func BenchmarkSubscriptionsHeld(b *testing.B) {
	const sessions, each = maxSubscriptions / maxSessionSubscriptions, maxSessionSubscriptions
	var before, after runtime.MemStats
	for b.Loop() {
		b.StopTimer()
		table := newSubscriptions(wallClock{}, func(string) {}, func(error) {})
		keys := make([]*mcp.ServerSession, sessions)
		owners := make([]*authoritySession, sessions)
		ends := make([]context.CancelFunc, sessions)
		for i := range sessions {
			keys[i] = new(mcp.ServerSession)
			life, end := context.WithCancel(context.Background())
			owners[i], ends[i] = &authoritySession{id: "bench", epoch: 0, ctx: life, cancel: end}, end
		}
		runtime.GC()
		runtime.ReadMemStats(&before)
		b.StartTimer()
		for i := range sessions {
			for j := range each {
				_, err := table.subscribe(context.Background(), keys[i], owners[i], fmt.Sprintf("omniview://context/%d/%d", i, j),
					func(context.Context, func()) (func(), error) { return func() {}, nil })
				if err != nil {
					b.Fatal(err)
				}
			}
		}
		b.StopTimer()
		runtime.GC()
		runtime.ReadMemStats(&after)
		held := float64(after.HeapAlloc) - float64(before.HeapAlloc)
		b.ReportMetric(held/float64(sessions*each), "B/subscription")
		b.ReportMetric(held/float64(sessions), "B/session")
		runtime.KeepAlive(table)
		for _, end := range ends {
			end()
		}
		table.close()
		table.cancelling.Wait()
		b.StartTimer()
	}
}
