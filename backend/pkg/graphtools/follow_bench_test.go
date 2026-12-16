package graphtools

import (
	"context"
	"encoding/json"
	"runtime"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/access/accesstest"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// followWorldLife is how many commits a world takes before the benchmark builds it again: the reference answers from the whole of its history, so a world that grows would make each read
// of it slower than the one before.
const followWorldLife = 256

// followOfReply reads the follow cursor of the structured content of a reply.
func followOfReply(b *testing.B, reply json.RawMessage) string {
	b.Helper()
	var read struct {
		Follow string `json:"follow"`
	}
	require.NoError(b, json.Unmarshal(reply, &read))
	require.NotEmpty(b, read.Follow)
	return read.Follow
}

// BenchmarkAgentFollow times a follow that waits for a change, from the moment the history announces a commit to the moment the reply is ready: what an agent waits for, less its transport. The
// follow is already waiting when the commit is made, and the clock of the hub is moved past the interval of a watch before it, so that the commit is the first of its interval, which is told at
// once.
func BenchmarkAgentFollow(b *testing.B) {
	var w *world
	var follow string
	build := func() {
		w = newWorld(b, false)
		var reply json.RawMessage
		for args := connectionScope(); ; {
			page := w.call("changes", args)
			require.False(b, page.IsError, quoted(page))
			reply = json.RawMessage(structured(b, page))
			var read struct {
				Cursor string `json:"cursor"`
			}
			require.NoError(b, json.Unmarshal(reply, &read))
			if read.Cursor == "" {
				break
			}
			args["cursor"] = read.Cursor
		}
		follow = followOfReply(b, reply)
	}
	took := make([]int64, 0, b.N)
	b.ReportAllocs()
	for i := range b.N {
		if i%followWorldLife == 0 {
			build()
		}
		finished := w.callAsync(agent(), "changes", with(connectionScope(), map[string]any{"follow": follow, "wait_seconds": 30}))
		w.clock.waitArmed(1)
		w.clock.Advance(graphquery.WatchInterval)
		w.update("web-1", strconv.Itoa(i+2))
		start := time.Now()
		got := <-finished
		took = append(took, time.Since(start).Nanoseconds())
		require.NoError(b, got.err)
		require.False(b, got.reply.IsError, quoted(got.reply))
		follow = followOfReply(b, json.RawMessage(structured(b, got.reply)))
	}
	slices.Sort(took)
	if len(took) > 0 {
		b.ReportMetric(float64(took[len(took)/2]), "median-ns/op")
		b.ReportMetric(float64(took[len(took)*95/100]), "p95-ns/op")
	}
}

// BenchmarkParkedFollows parks sixteen follows, two for each of eight sessions, and reports what each holds while it waits. A parked follow runs nothing until a commit or its wait ends: it is
// a goroutine blocked on a channel, and a timer.
func BenchmarkParkedFollows(b *testing.B) {
	const sessions = 8
	b.ReportAllocs()
	for range b.N {
		b.StopTimer()
		key := access.Key{Plugin: "kubernetes", Connection: readable}
		agents := accesstest.NewAgents("s0", key)
		for i := 1; i < sessions; i++ {
			agents.Also("s"+strconv.Itoa(i), key)
		}
		w := newWorldWith(b, false, func(context.Context, string, access.Location) error { return nil }, agents)
		follows := make([]string, 0, sessions)
		for i := range sessions {
			ctx := invocation.ForAgent("s" + strconv.Itoa(i)).Context(context.Background())
			page := w.callAs(ctx, "changes", connectionScope())
			require.False(b, page.IsError, quoted(page))
			follows = append(follows, followOfReply(b, json.RawMessage(structured(b, page))))
		}
		var before, after runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&before)
		b.StartTimer()
		finished := make([]<-chan called, 0, sessions*access.SessionWaits)
		for i := range sessions {
			for range access.SessionWaits {
				ctx := invocation.ForAgent("s" + strconv.Itoa(i)).Context(context.Background())
				finished = append(finished, w.callAsync(ctx, "changes", with(connectionScope(), map[string]any{"follow": follows[i], "wait_seconds": 30})))
			}
		}
		w.clock.waitArmed(len(finished))
		b.StopTimer()
		runtime.GC()
		runtime.ReadMemStats(&after)
		held := float64(after.HeapAlloc+after.StackInuse) - float64(before.HeapAlloc+before.StackInuse)
		b.ReportMetric(held/float64(len(finished)), "held-B/follow")
		w.commit("web-1", strconv.Itoa(b.N+2))
		for _, done := range finished {
			got := <-done
			require.NoError(b, got.err)
		}
	}
}
