package graphquery

import (
	"context"
	"fmt"
	"math/rand/v2"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/access/accesstest"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// The registry under a random interleaving of what can happen to it: watches taken and let go of, commits, changes of the reach, maintenance, state, reads, time, owners
// retired and the hub closed. After each step the registry must agree with itself (every list with every other, every bound held), and no nudge may break the rule of the
// interval. The sequential run steps the pump itself, so that a failure is the same on every run.

// opener is a caller of the interleaving, with its call context.
type opener struct {
	principal invocation.Principal
	ctx       context.Context
}

// known is a watch the interleaving took.
type known struct {
	token  string
	caller int
	cursor string
}

// interleaving is what one run keeps.
type interleaving struct {
	t       *testing.T
	rig     *watchRig
	callers []opener
	watches []known
	created map[string]struct{}
	seen    int
	last    map[string]time.Time
	closed  bool
}

func newInterleaving(t *testing.T) *interleaving {
	t.Helper()
	rig := newWatchRig(t, true)
	rig.listPods("web-0", "web-1")
	rig.settle()
	run := &interleaving{t: t, rig: rig, created: make(map[string]struct{}), last: make(map[string]time.Time)}
	for range 3 {
		window, ctx := rig.window()
		run.callers = append(run.callers, opener{principal: window, ctx: ctx})
	}
	plugin, pluginCtx := rig.principal(invocation.KindPlugin, rigPlugin)
	host, hostCtx := rig.principal(invocation.KindHost, "")
	run.callers = append(run.callers, opener{principal: plugin, ctx: pluginCtx}, opener{principal: host, ctx: hostCtx})
	return run
}

// refusal says whether an error is one the registry gives for a reason of its own.
func refusal(err error) bool {
	if err == nil {
		return true
	}
	for _, code := range []string{"RESOURCE_LIMIT", "NOT_FOUND", "UNAVAILABLE", "FORBIDDEN", "INVALID_REQUEST"} {
		if resourcev2Code(err) == code {
			return true
		}
	}
	return false
}

func resourcev2Code(err error) string {
	for _, code := range []string{"RESOURCE_LIMIT", "NOT_FOUND", "UNAVAILABLE", "FORBIDDEN", "INVALID_REQUEST", "INTERNAL"} {
		if strings.Contains(err.Error(), `"code":"`+code+`"`) {
			return code
		}
	}
	return ""
}

// request makes the request a byte chooses.
func (run *interleaving) request(choice byte, load string) WatchRequest {
	connection := func(types ...string) *WatchChanges {
		return &WatchChanges{Connections: []WatchConnection{{PluginID: rigPlugin, Connection: rigConnection, Types: types}}, Root: nil}
	}
	request := WatchRequest{Changes: nil, State: nil, Notify: choice&0x80 != 0, Load: load, Replaces: "", Cursor: ""}
	switch choice % 7 {
	case 0:
		request.Changes = connection()
	case 1:
		request.Changes = connection("pods")
	case 2:
		request.Changes = connection("nodes", "pods")
	case 3:
		request.Changes = run.rig.rootOf("web-0", false)
	case 4:
		request.State = &WatchState{PluginID: rigPlugin, Connection: rigConnection}
	case 5:
		request.State = &WatchState{PluginID: "", Connection: ""}
	default:
		request.Changes = &WatchChanges{Connections: nil, Root: nil}
	}
	return request
}

// step does one thing, which the bytes choose.
func (run *interleaving) step(data []byte) {
	t, rig := run.t, run.rig
	op, a, b := data[0]%13, data[1], data[2]
	caller := run.callers[int(a)%len(run.callers)]
	switch op {
	case 0, 1, 2:
		load := fmt.Sprintf("load-%d", b%4)
		replaces := ""
		if b%11 == 0 {
			replaces = fmt.Sprintf("load-%d", (b/4)%4)
		}
		request := run.request(a, load)
		request.Replaces = replaces
		watched, err := rig.hub.Watch(caller.ctx, caller.principal, request, Detail(b%2))
		require.True(t, refusal(err), "a watch is granted or refused for a reason of the registry: %v", err)
		if err == nil {
			run.created[watched.Token] = struct{}{}
			run.watches = append(run.watches, known{token: watched.Token, caller: int(a) % len(run.callers), cursor: watched.Cursor})
		}
	case 3:
		if len(run.watches) > 0 {
			held := run.watches[int(b)%len(run.watches)]
			owner := run.callers[held.caller]
			if a%5 == 0 {
				owner = caller
			}
			require.NoError(t, rig.hub.Unwatch(owner.ctx, owner.principal, held.token))
		}
	case 4:
		run.commit(a, b)
	case 5:
		observed := [][]string{{"pods", "nodes"}, {"pods"}, {}, {"pods", "nodes", "services"}}[int(a)%4]
		if a%7 == 0 {
			rig.sources.remove(access.Key{Plugin: rigPlugin, Connection: rigConnection})
		} else {
			rig.sources.set(accesstest.Observing(rigPlugin, rigConnection, rig.env, observed...))
		}
		rig.hub.ReachChanged(rigPlugin, rigConnection)
	case 6:
		rig.hub.Maintained(Maintenance{Kind: MaintenanceKind(a % 3), Populations: [][]graphhistory.Population{nil, {rig.pods()}}[int(b)%2], Environments: nil})
	case 7:
		rig.hub.StateChanged(rigPlugin, rigConnection, StateFlags{Recording: a&1 != 0, Record: a&2 != 0})
	case 8:
		run.read(a, b)
	case 9:
		rig.clock.Advance(time.Duration(int(b)%7) * 100 * time.Millisecond)
		rig.step()
	case 10:
		rig.hub.RetireOwner(caller.principal.Owner())
	case 11:
		rig.step()
	case 12:
		if a%23 == 0 {
			rig.hub.Close()
			run.closed = true
		}
	}
}

func (run *interleaving) commit(a, b byte) {
	populations := [][]graphhistory.Population{
		{run.rig.pods()}, {run.rig.nodes()}, {run.rig.foreignNodes()}, {run.rig.pods(), run.rig.nodes()}, nil,
		{{Environment: run.rig.env, Type: "pods", Scope: namespaceDefault}},
	}[int(a)%6]
	event := graphhistory.Event{Kind: graphhistory.EventCommitted, Populations: populations}
	if b%5 == 0 {
		event.Overflow = []graphhistory.Environment{run.rig.env}
	}
	if b%3 == 0 {
		event.At = graphhistory.InstantFromMicros(int64(1_700_000_000_000_000) + int64(b))
	}
	run.rig.hub.Committed(event)
}

// read reads a watch for its caller, from the cursor it holds.
func (run *interleaving) read(a, b byte) {
	if len(run.watches) == 0 {
		return
	}
	i := int(a) % len(run.watches)
	held := run.watches[i]
	caller := run.callers[held.caller]
	delta, err := run.rig.hub.Next(caller.ctx, caller.principal, held.token, held.cursor, 0)
	require.True(run.t, refusal(err), "a read is answered or refused for a reason of the registry: %v", err)
	if err == nil {
		if b%3 != 0 {
			run.watches[i].cursor = delta.Cursor
		}
		require.False(run.t, delta.Reset != nil && (len(delta.Nodes) > 0 || len(delta.Edges) > 0 || len(delta.Runs) > 0), "a reset holds no changes")
	}
}

// check holds the registry to what it promises, and the nudges to the interval.
func (run *interleaving) check() {
	t := run.t
	require.NoError(t, run.rig.hub.watches.invariants())
	sent := run.rig.log.all()
	times := make([]time.Time, 0, len(sent))
	run.rig.log.mu.Lock()
	times = append(times, run.rig.log.at...)
	run.rig.log.mu.Unlock()
	for ; run.seen < len(sent); run.seen++ {
		nudge := sent[run.seen]
		if _, created := run.created[nudge.Token]; !created {
			t.Fatalf("a nudge names a token that was never taken: %s", nudge.Token)
		}
		if nudge.Ended != "" {
			continue
		}
		if previous, told := run.last[nudge.Token]; told {
			require.GreaterOrEqual(t, times[run.seen].Sub(previous), WatchInterval, "a watch is told at most once in an interval")
		}
		run.last[nudge.Token] = times[run.seen]
	}
}

// runInterleaving plays the bytes as steps.
func runInterleaving(t *testing.T, data []byte) {
	t.Helper()
	run := newInterleaving(t)
	for len(data) >= 3 {
		run.step(data)
		run.check()
		data = data[3:]
	}
	if !run.closed {
		run.rig.clock.Advance(3 * WatchInterval)
		run.rig.step()
		run.check()
		registry := run.rig.hub.watches
		registry.mu.Lock()
		require.Empty(t, registry.pending, "everything that was marked has been told once the intervals have passed")
		require.Empty(t, registry.marked)
		registry.mu.Unlock()
	}
	run.rig.hub.Close()
	require.NoError(t, run.rig.hub.watches.invariants())
	require.Zero(t, run.rig.hub.watches.listening.Load(), "a hub that is closed holds no watch")
	require.Empty(t, run.rig.hub.watches.entries)
	require.Empty(t, run.rig.hub.watches.types)
	require.Empty(t, run.rig.hub.watches.envs)
	require.Empty(t, run.rig.hub.watches.conns)
	require.Zero(t, run.rig.clock.armed(), "no timer is left armed")
}

func TestWatchRandomInterleavingsKeepTheRegistryAgainstItselfAndTheIntervalOfEveryWatch(t *testing.T) {
	for seed := range uint64(60) {
		t.Run(fmt.Sprintf("seed=%d", seed), func(t *testing.T) {
			source := rand.New(rand.NewPCG(seed, seed*7919+1))
			data := make([]byte, 3*400)
			for i := range data {
				data[i] = byte(source.UintN(256))
			}
			runInterleaving(t, data)
		})
	}
}

func FuzzWatchInterleaving(f *testing.F) {
	f.Add([]byte{0, 0, 0, 4, 0, 0, 9, 0, 1, 8, 0, 0, 3, 0, 0, 12, 23, 0})
	f.Add([]byte{0, 3, 0, 0, 4, 1, 4, 0, 0, 9, 0, 3, 5, 1, 0, 9, 0, 3, 8, 0, 0, 6, 0, 1, 10, 0, 0})
	f.Add([]byte{2, 0x84, 1, 4, 5, 5, 9, 0, 6, 7, 3, 0, 8, 0, 0, 12, 0, 0})
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 3*600 {
			data = data[:3*600]
		}
		runInterleaving(t, data)
	})
}

// commitLoop tells the registry of commits, from a goroutine of its own, as the sink does.
func commitLoop(rig *watchRig, source *rand.Rand) {
	for range 300 {
		populations := [][]graphhistory.Population{{rig.pods()}, {rig.nodes()}, {rig.foreignNodes()}, nil}[source.IntN(4)]
		rig.hub.Committed(graphhistory.Event{Kind: graphhistory.EventCommitted, Populations: populations, Overflow: [][]graphhistory.Environment{nil, {rig.env}}[source.IntN(2)]})
	}
}

// watchLoop is a window that takes, reads and lets go of watches, and is retired.
func watchLoop(rig *watchRig, source *rand.Rand) {
	window, ctx := rig.window()
	var held []Watch
	for i := range 150 {
		switch source.IntN(4) {
		case 0, 1:
			request := WatchRequest{
				Changes: &WatchChanges{Connections: []WatchConnection{{PluginID: rigPlugin, Connection: rigConnection, Types: nil}}, Root: nil}, State: nil,
				Notify: source.IntN(2) == 0, Load: fmt.Sprintf("load-%d", i%3), Replaces: "", Cursor: "",
			}
			if watched, err := rig.hub.Watch(ctx, window, request, DetailTrimmed); err == nil {
				held = append(held, watched)
			}
		case 2:
			if len(held) > 0 {
				_, _ = rig.hub.Next(ctx, window, held[source.IntN(len(held))].Token, "", 0)
			}
		default:
			if len(held) > 0 {
				_ = rig.hub.Unwatch(ctx, window, held[source.IntN(len(held))].Token)
			}
		}
	}
	rig.hub.RetireOwner(window.Owner())
}

// changeLoop changes what a connection observes, and what maintenance and the host say of it.
func changeLoop(rig *watchRig, source *rand.Rand) {
	for range 200 {
		rig.sources.set(accesstest.Observing(rigPlugin, rigConnection, rig.env, [][]string{{"pods"}, {"pods", "nodes"}, {}}[source.IntN(3)]...))
		rig.hub.ReachChanged(rigPlugin, rigConnection)
		rig.hub.Maintained(Maintenance{Kind: MaintenanceKind(source.IntN(3)), Populations: nil, Environments: nil})
		rig.hub.StateChanged(rigPlugin, rigConnection, StateFlags{Recording: true, Record: source.IntN(2) == 0})
	}
}

// TestWatchConcurrentCommitsWatchesReadsAndRetirementsAreSafe runs every input at once, against the pump, and holds the registry to the same promises when it is over. It is run
// by the race detector.
func TestWatchConcurrentCommitsWatchesReadsAndRetirementsAreSafe(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: it runs every input of the registry from many goroutines against the pump")
	}
	rig := newWatchRig(t, false)
	rig.listPods("web-0", "web-1")
	rig.settle()
	baseline := runtime.NumGoroutine()
	var wg sync.WaitGroup
	run := func(seed uint64, work func(rig *watchRig, source *rand.Rand)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			work(rig, rand.New(rand.NewPCG(seed, 42)))
		}()
	}
	for i := range uint64(4) {
		run(i, commitLoop)
		run(10+i, watchLoop)
	}
	run(20, changeLoop)
	run(21, func(rig *watchRig, _ *rand.Rand) {
		for range 300 {
			rig.clock.Advance(100 * time.Millisecond)
		}
	})
	wg.Wait()
	require.NoError(t, rig.hub.watches.invariants())

	rig.hub.Close()
	require.NoError(t, rig.hub.watches.invariants())
	require.Zero(t, rig.hub.watches.listening.Load())
	require.Empty(t, rig.hub.watches.entries)
	for runtime.NumGoroutine() > baseline {
		runtime.Gosched()
	}
}
