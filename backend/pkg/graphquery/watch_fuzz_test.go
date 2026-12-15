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

	"github.com/stretchr/testify/assert"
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
	// waiting are the calls of Next that wait, which the run started, and answered is what each of them answered.
	waiting    sync.WaitGroup
	answeredMu sync.Mutex
	answered   []error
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
	op, a, b := data[0]%15, data[1], data[2]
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
	case 13:
		run.otherConnection(a, b)
	case 14:
		run.wait(a)
	}
}

// otherConnection changes what the connection of another plugin observes, and tells the registry: no watch of a caller that cannot read it hears of it.
func (run *interleaving) otherConnection(a, b byte) {
	if b%4 == 0 {
		run.rig.sources.remove(access.Key{Plugin: rigOther, Connection: rigOtherConn})
	} else {
		run.rig.sources.set(accesstest.Observing(rigOther, rigOtherConn, run.rig.other, [][]string{{"nodes"}, {"nodes", "pods"}, {}}[int(a)%3]...))
	}
	run.rig.hub.ReachChanged(rigOther, rigOtherConn)
}

// wait starts a call of Next that waits for a watch from the cursor the run holds, on a goroutine of its own: it ends with a change, with the end of the watch or of the registry, or
// when the clock reaches the end of its wait.
func (run *interleaving) wait(a byte) {
	if len(run.watches) == 0 {
		return
	}
	held := run.watches[int(a)%len(run.watches)]
	caller := run.callers[held.caller]
	run.waiting.Add(1)
	go func() {
		defer run.waiting.Done()
		_, err := run.rig.hub.Next(caller.ctx, caller.principal, held.token, held.cursor, MaxWatchWait, DetailTrimmed)
		run.answeredMu.Lock()
		run.answered = append(run.answered, err)
		run.answeredMu.Unlock()
	}()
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
	delta, err := run.rig.hub.Next(caller.ctx, caller.principal, held.token, held.cursor, 0, Detail(b%2))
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
	run.waiting.Wait()
	run.answeredMu.Lock()
	for _, err := range run.answered {
		require.True(t, refusal(err), "a call that waited ended with a delta or a refusal of the registry: %v", err)
	}
	run.answeredMu.Unlock()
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
				_, _ = rig.hub.Next(ctx, window, held[source.IntN(len(held))].Token, "", 0, DetailTrimmed)
			}
		default:
			if len(held) > 0 {
				_ = rig.hub.Unwatch(ctx, window, held[source.IntN(len(held))].Token)
			}
		}
	}
	rig.hub.RetireOwner(window.Owner())
}

// waitLoop is a window that takes a watch and reads it with Next, waiting, until the run ends. The calls that wait of the goroutines that share a watch are as many as the watch holds.
func waitLoop(rig *watchRig, source *rand.Rand, stop <-chan struct{}, shared *Watch, sharedFor opener) {
	caller := sharedFor
	if shared == nil {
		window, base := rig.window()
		caller = opener{principal: window, ctx: base}
	}
	ctx, cancel := context.WithCancel(caller.ctx)
	defer cancel()
	go func() {
		select {
		case <-stop:
			cancel()
		case <-ctx.Done():
		}
	}()
	var watched Watch
	if shared != nil {
		watched = *shared
	} else {
		var err error
		request := WatchRequest{
			Changes: &WatchChanges{Connections: []WatchConnection{{PluginID: rigPlugin, Connection: rigConnection, Types: nil}}, Root: nil}, State: nil,
			Notify: false, Load: "wait", Replaces: "", Cursor: "",
		}
		if watched, err = rig.hub.Watch(ctx, caller.principal, request, DetailTrimmed); err != nil {
			return
		}
	}
	cursor := watched.Cursor
	for range 100 {
		delta, err := rig.hub.Next(ctx, caller.principal, watched.Token, cursor, time.Duration(1+source.IntN(5))*100*time.Millisecond, DetailTrimmed)
		if err != nil {
			return
		}
		cursor = delta.Cursor
	}
}

// changeLoop changes what a connection observes, and what maintenance and the host say of it, and what the connection of another plugin observes.
func changeLoop(rig *watchRig, source *rand.Rand) {
	for range 200 {
		rig.sources.set(accesstest.Observing(rigOther, rigOtherConn, rig.other, [][]string{{"nodes"}, {}}[source.IntN(2)]...))
		rig.hub.ReachChanged(rigOther, rigOtherConn)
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
	stop := make(chan struct{})
	var waiters sync.WaitGroup
	sharedWindow, sharedCtx := rig.window()
	shared, err := rig.hub.Watch(sharedCtx, sharedWindow, WatchRequest{
		Changes: &WatchChanges{Connections: []WatchConnection{{PluginID: rigPlugin, Connection: rigConnection, Types: nil}}, Root: nil}, State: nil,
		Notify: true, Load: "shared", Replaces: "", Cursor: "",
	}, DetailTrimmed)
	require.NoError(t, err)
	for i := range uint64(MaxWatchWaiters + 1) {
		waiters.Add(1)
		go func() {
			defer waiters.Done()
			waitLoop(rig, rand.New(rand.NewPCG(30+i, 42)), stop, &shared, opener{principal: sharedWindow, ctx: sharedCtx})
		}()
	}
	for i := range uint64(3) {
		waiters.Add(1)
		go func() {
			defer waiters.Done()
			waitLoop(rig, rand.New(rand.NewPCG(40+i, 42)), stop, nil, opener{principal: sharedWindow, ctx: sharedCtx})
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
	close(stop)
	waiters.Wait()
	require.NoError(t, rig.hub.watches.invariants())

	rig.hub.Close()
	require.NoError(t, rig.hub.watches.invariants())
	require.Zero(t, rig.hub.watches.listening.Load())
	require.Empty(t, rig.hub.watches.entries)
	for runtime.NumGoroutine() > baseline {
		runtime.Gosched()
	}
}

// TestWatchRandomHappeningsToAConnectionACallerCannotReadNeverTellItAnything plays, in a random order, everything that can happen to a connection of another plugin: it is listed,
// observes more or less, stops and is recorded again, its types commit, its history is expired, cleared or compacted, the notices of the sink overflow, and its state changes. Three
// watches of a plugin that reads only its own connection, which follow every connection it may read, the neighbourhood of one of its resources, and the state of every connection,
// are told nothing, wake nothing, and read nothing, whatever the order and whatever the time.
func TestWatchRandomHappeningsToAConnectionACallerCannotReadNeverTellItAnything(t *testing.T) {
	for seed := range uint64(40) {
		t.Run(fmt.Sprintf("seed=%d", seed), func(t *testing.T) {
			source := rand.New(rand.NewPCG(seed, seed*104729+3))
			rig := newWatchRig(t, true)
			rig.listPods("web-0")
			rig.settle()
			plugin, ctx := rig.principal(invocation.KindPlugin, rigPlugin)
			every := rig.watchEvery(plugin, ctx, "every")
			neighbourhood := rig.watchRoot(plugin, ctx, rig.rootOf("web-0", false))
			state, err := rig.hub.Watch(ctx, plugin, WatchRequest{
				Changes: nil, State: &WatchState{PluginID: "", Connection: ""}, Notify: true, Load: "state", Replaces: "", Cursor: "",
			}, DetailTrimmed)
			require.NoError(t, err)
			reads := rig.reader.calls("Changes") + rig.reader.calls("PopulationChanges")
			cursor := rig.positionOfCursor(plugin, every, every.Cursor)

			for range 150 {
				rig.happenToTheOtherConnection(source)
				if source.IntN(3) == 0 {
					rig.clock.Advance(time.Duration(source.IntN(8)) * 100 * time.Millisecond)
				}
				rig.step()
			}
			rig.advance(3 * WatchInterval)

			assert.Empty(t, rig.log.all(), "nothing was told to any watch")
			assert.Equal(t, reads, rig.reader.calls("Changes")+rig.reader.calls("PopulationChanges"), "and the history was asked nothing for any of them")
			registry := rig.hub.watches
			registry.mu.Lock()
			assert.Empty(t, registry.pending)
			assert.Empty(t, registry.marked)
			assert.Empty(t, registry.dirty)
			for _, w := range registry.tokens {
				assert.Zero(t, w.nudge)
				assert.Zero(t, w.unread)
				assert.Zero(t, w.resets)
			}
			registry.mu.Unlock()
			for _, watched := range []Watch{every, neighbourhood} {
				assert.True(t, rig.next(plugin, ctx, watched, watched.Cursor).quiet())
			}
			assert.Equal(t, cursor, rig.positionOfCursor(plugin, every, rig.next(plugin, ctx, every, every.Cursor).Cursor))
			assert.False(t, rig.next(plugin, ctx, state, "").State.Recording)
			require.NoError(t, registry.invariants())
		})
	}
}

// happenToTheOtherConnection does one of the things that can happen to the connection of another plugin.
func (r *watchRig) happenToTheOtherConnection(source *rand.Rand) {
	other := access.Key{Plugin: rigOther, Connection: rigOtherConn}
	switch source.IntN(8) {
	case 0:
		r.sources.set(accesstest.Observing(rigOther, rigOtherConn, r.other, [][]string{{"nodes"}, {"nodes", "pods"}, {}}[source.IntN(3)]...))
		r.hub.ReachChanged(rigOther, rigOtherConn)
	case 1:
		r.sources.remove(other)
		r.hub.ReachChanged(rigOther, rigOtherConn)
	case 2:
		r.hub.ReachChanged(rigOther, rigOtherConn)
	case 3:
		r.hub.Committed(graphhistory.Event{Kind: graphhistory.EventCommitted, Populations: []graphhistory.Population{r.foreignNodes()}})
	case 4:
		r.hub.Committed(graphhistory.Event{Kind: graphhistory.EventCommitted, Populations: nil, Overflow: []graphhistory.Environment{r.other}})
	case 5:
		r.hub.Maintained(Maintenance{Kind: MaintenanceKind(source.IntN(3)), Populations: nil, Environments: []graphhistory.Environment{r.other}})
	case 6:
		r.hub.Maintained(Maintenance{Kind: MaintenanceKind(source.IntN(3)), Populations: []graphhistory.Population{r.foreignNodes()}, Environments: nil})
	default:
		r.hub.StateChanged(rigOther, rigOtherConn, StateFlags{Recording: source.IntN(2) == 0, Record: source.IntN(2) == 0})
	}
}
