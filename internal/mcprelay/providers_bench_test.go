package mcprelay

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	logging "github.com/omniviewdev/plugin-sdk/log"
)

// providersRelay is a loaded relay that holds the lists of providers: plugins plugins of perPlugin resources and prompts each.
func providersRelay(b *testing.B, plugins, perPlugin int) *Relay {
	b.Helper()
	relay := New(Options{
		Log: logging.NewNop(), Tools: &fakeTools{}, Version: "bench",
		Resources: []ResourceProvider{newFakeResources(manyResources(plugins, perPlugin)...)},
		Prompts:   []PromptProvider{newFakePrompts(manyPrompts(plugins, perPlugin)...)},
	})
	require.NoError(b, relay.loadConfig())
	relay.mu.Lock()
	relay.cfg.Enabled = true
	relay.authority.UpdatePolicy(relay.cfg)
	relay.projectProvidersLocked()
	relay.mu.Unlock()
	return relay
}

// serveInMemory connects a client to the relay's server over memory, as an authenticated client, so that a benchmark measures the
// server and not the network.
func serveInMemory(b *testing.B, relay *Relay) *mcp.ClientSession {
	b.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	b.Cleanup(cancel)
	clientTransport, serverTransport := mcp.NewInMemoryTransports()
	server, err := relay.server.Connect(relay.authority.Authenticate(ctx), serverTransport, nil)
	require.NoError(b, err)
	b.Cleanup(func() { _ = server.Close() })
	client, err := mcp.NewClient(&mcp.Implementation{Name: "bench", Version: "0"}, nil).Connect(ctx, clientTransport, nil)
	require.NoError(b, err)
	b.Cleanup(func() { _ = client.Close() })
	return client
}

// BenchmarkProviderLists is the list of 1,000 resources or 1,000 prompts of 20 plugins, one page, from the server to a client over memory.
func BenchmarkProviderLists(b *testing.B) {
	session := serveInMemory(b, providersRelay(b, 20, 50))
	b.Run("resources", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			listed, err := session.ListResources(b.Context(), nil)
			if err != nil || len(listed.Resources) != 1000 {
				b.Fatalf("listed %d: %v", len(listed.Resources), err)
			}
		}
	})
	b.Run("prompts", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			listed, err := session.ListPrompts(b.Context(), nil)
			if err != nil || len(listed.Prompts) != 1000 {
				b.Fatalf("listed %d: %v", len(listed.Prompts), err)
			}
		}
	})
}

// BenchmarkProviderComplete is a completion of a prompt argument, with a provider that answers 100 values, from a client over memory.
// It reports the 95th percentile of the calls.
func BenchmarkProviderComplete(b *testing.B) {
	relay := providersRelay(b, 20, 50)
	values := make([]string, 100)
	for i := range values {
		values[i] = fmt.Sprintf("connection-%03d", i)
	}
	prompts, ok := relay.promptProviders[0].(*fakePrompts)
	require.True(b, ok)
	prompts.complete = func(context.Context, BoundRead, CompletionRef, string, string) ([]string, error) {
		return values, nil
	}
	session := serveInMemory(b, relay)
	params := completePrompt("fixture-plugin-00_prompt-0000", "connection", "c")
	durations := make([]time.Duration, 0, 4096)
	b.ReportAllocs()
	for b.Loop() {
		start := time.Now()
		got, err := session.Complete(b.Context(), params)
		durations = append(durations, time.Since(start))
		if err != nil || len(got.Completion.Values) != 100 {
			b.Fatalf("completed %d: %v", len(got.Completion.Values), err)
		}
	}
	slices.Sort(durations)
	b.ReportMetric(float64(durations[len(durations)*95/100]), "p95-ns")
}

// BenchmarkBoundRead is what the relay does around a provider for one read: the session of the request, the admission
// of the read, the size check and the fence of the reply. The provider is a function that answers 1 KiB of text.
func BenchmarkBoundRead(b *testing.B) {
	authority := NewAuthority()
	cfg := DefaultConfig("bench")
	cfg.Enabled = true
	authority.UpdatePolicy(cfg)
	ctx, cancel := context.WithCancel(context.Background())
	b.Cleanup(cancel)
	clientTransport, serverTransport := mcp.NewInMemoryTransports()
	native, err := mcp.NewServer(&mcp.Implementation{Name: "bench", Version: "0"}, nil).Connect(ctx, serverTransport, nil)
	require.NoError(b, err)
	b.Cleanup(func() { _ = native.Close() })
	client, err := mcp.NewClient(&mcp.Implementation{Name: "bench", Version: "0"}, nil).Connect(ctx, clientTransport, nil)
	require.NoError(b, err)
	b.Cleanup(func() { _ = client.Close() })
	receipt := authority.Authenticate(ctx)
	reply := agentout.Result{Text: strings.Repeat("x", 1<<10), Structured: nil}
	provider := func(context.Context, BoundRead) error { return checkReply(reply, nil) }

	b.Run("provider alone", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if replyErr := provider(ctx, BoundRead{}); replyErr != nil {
				b.Fatal(replyErr)
			}
		}
	})
	b.Run("admitted read", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			request, release := context.WithCancel(receipt)
			scope, sessionErr := authority.Session(request, native)
			if sessionErr != nil {
				b.Fatal(sessionErr)
			}
			bound, call, bindErr := authority.BindRead(scope, ResourcesRead, string(AreaPlugins), "bench-plugin", nil)
			if bindErr != nil {
				b.Fatal(bindErr)
			}
			if endErr := authority.EndRead(bound, provider(bound, call)); endErr != nil {
				b.Fatal(endErr)
			}
			release()
		}
	})
}

// BenchmarkProjectProviders is the work of a change of the policy over the lists of 20 plugins and 1,000 resources and 1,000 prompts: it
// asks which entries are listed, and gives the server what is new and takes away what is gone.
func BenchmarkProjectProviders(b *testing.B) {
	relay := providersRelay(b, 20, 50)
	on, off := relay.cfg.clone(), relay.cfg.clone()
	off.PluginEnabled["fixture-plugin-00"] = false
	b.Run("unchanged", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			relay.mu.Lock()
			relay.projectProviders(relay.surface, &relay.lists, &on)
			relay.mu.Unlock()
		}
	})
	b.Run("one plugin leaves and comes back", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			relay.mu.Lock()
			relay.projectProviders(relay.surface, &relay.lists, &off)
			relay.projectProviders(relay.surface, &relay.lists, &on)
			relay.mu.Unlock()
		}
	})
}
