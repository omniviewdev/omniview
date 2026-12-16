package graphquery

import (
	"context"
	"fmt"
	"reflect"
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
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The tests of the registry of watches. Time is a fake clock and the history tells the hub of its commits when the test waits for it to: no test sleeps.

func TestWatchNudgesAreAtMostOnePerIntervalAndTheFirstAfterQuietGoesAtOnce(t *testing.T) {
	rig := newWatchRig(t, true)
	rig.listPods("web-0")
	rig.settle()
	window, ctx := rig.window()
	watched := rig.watchConnection(window, ctx, "load")

	first := rig.clock.Now()
	rig.updatePod("web-0", "2")
	rig.settle()
	rig.step()
	require.Equal(t, 1, rig.log.count(), "the first commit after a quiet interval is told at once")
	assert.Equal(t, []Nudge{{Token: watched.Token, Data: true}}, rig.log.of(watched.Token))

	for i := range 50 {
		rig.updatePod("web-0", fmt.Sprintf("burst-%d", i))
		rig.settle()
		rig.clock.Advance(time.Millisecond)
		rig.step()
	}
	assert.Equal(t, 1, rig.log.count(), "what comes while the interval runs is merged")
	assert.Equal(t, 1, rig.clock.armed(), "one timer waits for the end of the interval, whatever was committed")

	rig.advance(WatchInterval - 50*time.Millisecond)
	require.Equal(t, 2, rig.log.count(), "the merged nudge goes when the interval ends")
	assert.Equal(t, []time.Time{first, first.Add(WatchInterval)}, rig.log.timesOf(watched.Token))
	assert.Zero(t, rig.clock.armed(), "nothing waits when nothing is marked")

	rig.advance(10 * WatchInterval)
	assert.Equal(t, 2, rig.log.count(), "a quiet interval tells nothing")
	rig.updatePod("web-0", "4")
	rig.settle()
	rig.step()
	assert.Equal(t, 3, rig.log.count(), "the first commit after a quiet interval goes at once again")
}

func TestWatchNoMoreThanOneNudgeForEachIntervalWhateverIsCommitted(t *testing.T) {
	rig := newWatchRig(t, true)
	rig.listPods("web-0")
	rig.settle()
	window, ctx := rig.window()
	watched := rig.watchConnection(window, ctx, "load")

	const intervals = 10
	rig.updatePod("web-0", "first")
	rig.settle()
	rig.step()
	for interval := range intervals {
		for i := range 100 {
			rig.updatePod("web-0", fmt.Sprintf("interval-%d-%d", interval, i))
			rig.settle()
			rig.step()
		}
		rig.advance(WatchInterval)
	}
	times := rig.log.timesOf(watched.Token)
	assert.Len(t, times, intervals+1, "a nudge at once, and one for each interval that passed")
	for i := 1; i < len(times); i++ {
		assert.GreaterOrEqual(t, times[i].Sub(times[i-1]), WatchInterval, "no two nudges of a watch are closer than the interval")
	}
	for _, nudge := range rig.log.of(watched.Token) {
		assert.Equal(t, Nudge{Token: watched.Token, Data: true}, nudge, "what a commit says is that data changed, and nothing else")
	}
}

func TestWatchNothingRunsForWatchesWhenNothingIsMarked(t *testing.T) {
	for _, watches := range []int{1, 100, 1000} {
		t.Run(fmt.Sprintf("watches=%d", watches), func(t *testing.T) {
			rig := newWatchRig(t, false)
			types := make([]string, 1000)
			for i := range types {
				types[i] = fmt.Sprintf("type-%04d", i)
			}
			rig.sources.set(accesstest.Observing("bulk", "b1", rig.env, types...))
			host, ctx := rig.principal(invocation.KindHost, "")
			baseline := runtime.NumGoroutine()

			for i := range watches {
				_, err := rig.hub.Watch(ctx, host, WatchRequest{
					Changes: &WatchChanges{Connections: []WatchConnection{{PluginID: "bulk", Connection: "b1", Types: []string{types[i]}}}, Root: nil}, State: nil,
					Notify: true, Load: "", Replaces: "", Cursor: "",
				}, DetailTrimmed)
				require.NoError(t, err)
			}
			require.NoError(t, rig.hub.watches.invariants())
			assert.Len(t, rig.hub.watches.entries, watches, "each watch follows a population of its own")
			assert.LessOrEqual(t, runtime.NumGoroutine(), baseline+1, "the registry has one goroutine, and no goroutine for a watch")

			turns := rig.hub.watches.turns.Load()
			rig.clock.Advance(24 * time.Hour)
			assert.Zero(t, rig.clock.armed(), "no timer is armed while nothing is marked")
			assert.Equal(t, turns, rig.hub.watches.turns.Load(), "nothing wakes the pump while nothing is marked")
			assert.Zero(t, rig.log.count())
		})
	}
}

func TestWatchNothingRunsForAHistoryNobodyFollows(t *testing.T) {
	rig := newWatchRig(t, false)
	baseline := runtime.NumGoroutine()
	rig.listPods("web-0", "web-1")
	rig.updatePod("web-0", "2")
	rig.settle()
	rig.hub.ReachChanged(rigPlugin, rigConnection)
	rig.hub.Maintained(Maintenance{Kind: MaintenanceExpired})
	rig.hub.StateChanged(rigPlugin, rigConnection, StateFlags{Recording: true})

	assert.False(t, rig.hub.watches.pumping, "the pump starts with the first watch and not before")
	assert.Zero(t, rig.hub.watches.listening.Load())
	assert.Zero(t, rig.hub.watches.turns.Load())
	assert.Zero(t, rig.clock.armed())
	assert.Zero(t, rig.log.count())
	assert.LessOrEqual(t, runtime.NumGoroutine(), baseline)
}

func TestWatchTwoWindowsOnOneConnectionKeepSeparateAdmissionAndAreEachNudged(t *testing.T) {
	rig := newWatchRig(t, true)
	rig.listPods("web-0")
	rig.settle()
	first, firstCtx := rig.window()
	second, secondCtx := rig.window()
	one := rig.watchConnection(first, firstCtx, "load")
	two := rig.watchConnection(second, secondCtx, "load")
	require.Len(t, rig.hub.watches.entries, 2, "the boundary can distinguish owners with the same reach key")

	rig.updatePod("web-0", "2")
	rig.settle()
	rig.step()
	assert.Len(t, rig.log.of(one.Token), 1)
	assert.Len(t, rig.log.of(two.Token), 1, "each window is nudged")
	assert.Equal(t, []string{first.Owner()}, rig.log.ownersOf(one.Token), "and each is told to the owner of its watch")
	assert.Equal(t, []string{second.Owner()}, rig.log.ownersOf(two.Token), "and to no other")

	require.NoError(t, rig.hub.Unwatch(firstCtx, first, one.Token))
	require.Len(t, rig.hub.watches.entries, 1, "letting go of one keeps the other")
	rig.advance(WatchInterval)
	rig.updatePod("web-0", "3")
	rig.settle()
	rig.step()
	assert.Len(t, rig.log.of(one.Token), 1, "a watch that was let go of is told nothing more")
	assert.Len(t, rig.log.of(two.Token), 2)
	require.NoError(t, rig.hub.Unwatch(secondCtx, second, two.Token))
	assert.Empty(t, rig.hub.watches.entries, "the entry goes with its last watch")
	require.NoError(t, rig.hub.watches.invariants())
}

// rootOf names a pod as the root of a watch of a neighbourhood.
func (r *watchRig) rootOf(name string, links bool, also ...WatchConnection) *WatchChanges {
	uid := "uid-" + name
	return &WatchChanges{
		Connections: also,
		Root: &WatchRoot{
			Target: Target{PluginID: rigPlugin, Route: resourcev2.AccessRoute{Connection: rigConnection}, Reference: &resourcev2.ResourceReference{
				Address: resourcev2.ResourceAddress{
					Provider: rigPlugin, Authority: "authority-of-" + rigConnection, Type: "pods", Scope: []resourcev2.ScopeEntry{{Dimension: "namespace", Value: rigNamespace}}, ID: name,
				},
				Incarnation: &uid,
			}},
			Up: 0, Down: 0, Relationships: nil, Links: links,
		},
	}
}

//nolint:revive // The principal and the context of a caller go together, as every test names them.
func (r *watchRig) watchRoot(principal invocation.Principal, ctx context.Context, changes *WatchChanges) Watch {
	r.t.Helper()
	watched, err := r.hub.Watch(ctx, principal, WatchRequest{Changes: changes, State: nil, Notify: true, Load: "root", Replaces: "", Cursor: ""}, DetailTrimmed)
	require.NoError(r.t, err)
	return watched
}

func TestWatchOneProductionForEachWakeWhateverNumberOfWatchesFollowTheEntry(t *testing.T) {
	rig := newWatchRig(t, true)
	rig.listPods("web-0", "web-1")
	rig.settle()
	changes := rig.rootOf("web-0", false)
	var tokens []string
	window, ctx := rig.window()
	for range 5 {
		tokens = append(tokens, rig.watchRoot(window, ctx, changes).Token)
	}
	require.Len(t, rig.hub.watches.entries, 1)

	rig.updatePod("web-0", "2")
	rig.settle()
	rig.step()
	assert.Equal(t, 1, rig.reader.calls("Changes"), "one read of the history for the wake, and not one for each watch")
	for _, token := range tokens {
		assert.Len(t, rig.log.of(token), 1, "each watch is nudged")
	}
}

func TestWatchAQuietRootInABusyConnectionIsReadAtMostOnePerIntervalAndNotNudged(t *testing.T) {
	rig := newWatchRig(t, true)
	rig.listPods("web-0", "web-1")
	rig.settle()
	window, ctx := rig.window()
	root := rig.watchRoot(window, ctx, rig.rootOf("web-0", false))
	connection := rig.watchConnection(window, ctx, "page")

	const burst = 30
	for i := range burst {
		rig.updatePod("web-1", fmt.Sprintf("busy-%d", i))
		rig.settle()
		rig.step()
	}
	assert.Zero(t, rig.log.of(root.Token), "nothing changed around the root: it is not nudged")
	assert.NotEmpty(t, rig.log.of(connection.Token), "a connection watch of the same commits is nudged: what a commit names is exact")
	assert.Equal(t, 1, rig.reader.calls("Changes"), "a burst is read once, and the rest waits for the interval")
	rig.advance(WatchInterval)
	assert.Equal(t, 2, rig.reader.calls("Changes"), "and once more when the interval ends")
	assert.Zero(t, rig.log.of(root.Token), "still not nudged")

	rig.updatePod("web-0", "2")
	rig.settle()
	rig.advance(WatchInterval)
	assert.Len(t, rig.log.of(root.Token), 1, "a change around the root is nudged")
}

func TestWatchTheWakeIndexMeetsAPopulationWithNoScopeWithEveryScope(t *testing.T) {
	rig := newWatchRig(t, true)
	scoped := graphhistory.ScopeKey([]graphhistory.ScopeEntry{{Dimension: "namespace", Value: "ns1"}})
	elsewhere := graphhistory.ScopeKey([]graphhistory.ScopeEntry{{Dimension: "namespace", Value: "ns2"}})
	rig.sources.set(accesstest.Connection{
		Key: access.Key{Plugin: "scoped", Connection: "s1"}, Provider: "scoped",
		Observed: []access.Observed{{Type: "pods", Authority: "authority-of-s1", Environment: rig.env, Scopes: []string{scoped}}},
	})
	window, ctx := rig.window()
	scopedWatch, err := rig.hub.Watch(ctx, window, WatchRequest{
		Changes: &WatchChanges{Connections: []WatchConnection{{PluginID: "scoped", Connection: "s1", Types: nil}}, Root: nil}, State: nil, Notify: true, Load: "a", Replaces: "", Cursor: "",
	}, DetailTrimmed)
	require.NoError(t, err)
	everyScope := rig.watchConnection(window, ctx, "b")

	marked := func() int {
		rig.hub.watches.mu.Lock()
		defer rig.hub.watches.mu.Unlock()
		return len(rig.hub.watches.marked)
	}
	commit := func(scope string) {
		rig.hub.Committed(graphhistory.Event{Kind: graphhistory.EventCommitted, Populations: []graphhistory.Population{{Environment: rig.env, Type: "pods", Scope: scope}}})
	}

	commit(scoped)
	assert.Equal(t, 2, marked(), "a commit of a scope meets the entry that reads it, and the one that reads every scope")
	rig.step()
	assert.Len(t, rig.log.of(scopedWatch.Token), 1)
	assert.Len(t, rig.log.of(everyScope.Token), 1)

	rig.advance(WatchInterval)
	commit(elsewhere)
	assert.Equal(t, 1, marked(), "another scope meets only the entry that reads every scope")
	rig.step()
	assert.Len(t, rig.log.of(scopedWatch.Token), 1, "the entry that reads another scope is not told")
	assert.Len(t, rig.log.of(everyScope.Token), 2)

	rig.advance(WatchInterval)
	commit("")
	assert.Equal(t, 2, marked(), "a population with no scope is every scope, and meets every entry that reads the type")
	rig.step()
	assert.Len(t, rig.log.of(scopedWatch.Token), 2)
	assert.Len(t, rig.log.of(everyScope.Token), 3)
}

func TestWatchAnOverflowWakesEveryEntryThatReadsAnEnvironmentOfItAndGivesAReset(t *testing.T) {
	rig := newWatchRig(t, true)
	rig.listPods("web-0")
	rig.settle()
	window, ctx := rig.window()
	own := rig.watchConnection(window, ctx, "a")
	foreign, err := rig.hub.Watch(ctx, window, WatchRequest{
		Changes: &WatchChanges{Connections: []WatchConnection{{PluginID: rigOther, Connection: rigOtherConn, Types: nil}}, Root: nil}, State: nil, Notify: true, Load: "b", Replaces: "", Cursor: "",
	}, DetailTrimmed)
	require.NoError(t, err)

	rig.hub.Committed(graphhistory.Event{Kind: graphhistory.EventCommitted, Overflow: []graphhistory.Environment{rig.env}})
	rig.step()
	assert.Len(t, rig.log.of(own.Token), 1, "an overflow names an environment, and wakes what reads part of it")
	assert.Empty(t, rig.log.of(foreign.Token), "and nothing of another")
	delta := rig.next(window, ctx, own, own.Cursor)
	require.NotNil(t, delta.Reset)
	assert.Equal(t, ResetOverflow, delta.Reset.Cause)
	assert.Equal(t, []WatchedConnection{{Plugin: rigPlugin, Connection: rigConnection}}, delta.Reset.Connections, "the reset names connections of the caller, and no environment")
	assert.Empty(t, delta.Nodes)
	assert.True(t, rig.next(window, ctx, own, delta.Cursor).quiet(), "a reset is told once")

	populations := make([]graphhistory.Population, graphhistory.MaxAllow+1)
	for i := range populations {
		populations[i] = graphhistory.Population{Environment: rig.env, Type: fmt.Sprintf("type-%d", i), Scope: ""}
	}
	rig.advance(WatchInterval)
	rig.hub.Committed(graphhistory.Event{Kind: graphhistory.EventCommitted, Populations: populations})
	rig.step()
	delta = rig.next(window, ctx, own, delta.Cursor)
	require.NotNil(t, delta.Reset, "a notice with more populations than MaxAllow is read as the overflow of its environments")
	assert.Equal(t, ResetOverflow, delta.Reset.Cause)
}

func TestWatchACommitOutsideTheReachMarksNothingAndChangesNothingObservable(t *testing.T) {
	rig := newWatchRig(t, true)
	rig.listPods("web-0")
	rig.settle()
	plugin, ctx := rig.principal(invocation.KindPlugin, rigPlugin)
	watched := rig.watchConnection(plugin, ctx, "load")
	before := rig.registryShape()
	turns := rig.hub.watches.turns.Load()

	rig.hub.Committed(graphhistory.Event{
		Kind: graphhistory.EventCommitted, At: "1700000000999999", Populations: []graphhistory.Population{rig.foreignNodes()},
	})
	rig.hub.Committed(graphhistory.Event{Kind: graphhistory.EventCommitted, Overflow: []graphhistory.Environment{rig.other}})
	rig.hub.Maintained(Maintenance{Kind: MaintenanceExpired, Populations: []graphhistory.Population{rig.foreignNodes()}, Environments: []graphhistory.Environment{rig.other}})
	rig.step()

	assert.Equal(t, before, rig.registryShape(), "a commit outside the reach changes no state of the registry")
	assert.Equal(t, turns+1, rig.hub.watches.turns.Load(), "only the step of the test ran")
	assert.Zero(t, rig.log.count(), "and nobody was told")
	assert.True(t, rig.next(plugin, ctx, watched, watched.Cursor).quiet(), "and the watch has nothing to read")
}

// registryShape is what a test can see of the registry from outside: how much it holds and what waits.
func (r *watchRig) registryShape() string {
	registry := r.hub.watches
	registry.mu.Lock()
	defer registry.mu.Unlock()
	marks := make([]bool, 0, len(registry.entries))
	for _, e := range registry.entries {
		marks = append(marks, e.marked)
	}
	told := make([]int, 0)
	for _, w := range registry.tokens {
		told = append(told, int(w.resets))
	}
	return fmt.Sprint(len(registry.entries), len(registry.tokens), len(registry.marked), len(registry.pending), len(registry.dirty), len(registry.outboxes), marks, told, len(registry.stateMarks))
}

func TestWatchAWatchTakenBeforeTheConnectionObservesAnythingIsToldWhenItStartsTo(t *testing.T) {
	rig := newWatchRig(t, true)
	rig.sources.set(accesstest.Connection{Key: access.Key{Plugin: "later", Connection: "l1"}, Provider: "later", Observed: nil})
	window, ctx := rig.window()
	watched, err := rig.hub.Watch(ctx, window, WatchRequest{
		Changes: &WatchChanges{Connections: []WatchConnection{{PluginID: "later", Connection: "l1", Types: nil}}, Root: nil}, State: nil, Notify: true, Load: "a", Replaces: "", Cursor: "",
	}, DetailTrimmed)
	require.NoError(t, err, "a watch is granted before the connection observes anything")
	assert.Empty(t, watched.Cursor, "and begins nowhere")
	assert.True(t, rig.next(window, ctx, watched, "").quiet(), "it has nothing to say before the connection observes something")

	rig.sources.set(accesstest.Observing("later", "l1", rig.env, "pods"))
	rig.hub.ReachChanged("later", "l1")
	rig.step()
	require.Len(t, rig.log.of(watched.Token), 1, "it is told when the connection starts to observe")
	delta := rig.next(window, ctx, watched, "")
	require.NotNil(t, delta.Reset)
	assert.Equal(t, ResetReach, delta.Reset.Cause)
	assert.Equal(t, []WatchedConnection{{Plugin: "later", Connection: "l1"}}, delta.Reset.Connections)
	assert.NotEmpty(t, delta.Cursor, "the reset gives the cursor the watch goes on from")
	assert.True(t, rig.next(window, ctx, watched, delta.Cursor).quiet())
	require.NoError(t, rig.hub.watches.invariants())
}

func TestWatchAReachThatChangesReindexesTheEntryAndTheNextDeltaIsAResetOfTheReach(t *testing.T) {
	rig := newWatchRig(t, true)
	rig.listPods("web-0")
	rig.settle()
	window, ctx := rig.window()
	watched := rig.watchConnection(window, ctx, "a")

	rig.sources.set(accesstest.Observing(rigPlugin, rigConnection, rig.env, "pods", "nodes", "services"))
	rig.hub.ReachChanged(rigPlugin, rigConnection)
	rig.step()
	assert.Len(t, rig.log.of(watched.Token), 1)
	rig.hub.Committed(graphhistory.Event{Kind: graphhistory.EventCommitted, Populations: []graphhistory.Population{{Environment: rig.env, Type: "services", Scope: ""}}})
	assert.Len(t, rig.hub.watches.marked, 1, "the entry was indexed by the population that its reach gained")
	delta := rig.next(window, ctx, watched, watched.Cursor)
	require.NotNil(t, delta.Reset)
	assert.Equal(t, ResetReach, delta.Reset.Cause)

	rig.sources.remove(access.Key{Plugin: rigPlugin, Connection: rigConnection})
	rig.hub.ReachChanged(rigPlugin, rigConnection)
	rig.advance(WatchInterval)
	delta = rig.next(window, ctx, watched, delta.Cursor)
	require.NotNil(t, delta.Reset, "a connection that stopped is a change of the reach")
	assert.Equal(t, ResetReach, delta.Reset.Cause)
	assert.Empty(t, delta.Reset.Connections)
	assert.Equal(t, []Skipped{{Plugin: rigPlugin, Connection: rigConnection, Reason: SkipNotConnected}}, delta.Coverage.Skipped, "and says which connection it did not read")
	rig.hub.Committed(graphhistory.Event{Kind: graphhistory.EventCommitted, Populations: []graphhistory.Population{rig.pods()}})
	assert.Empty(t, rig.hub.watches.marked[:0], "nothing is indexed any more for the entry")
	require.NoError(t, rig.hub.watches.invariants())
}

func TestWatchMaintenanceClearingAndRuleChangesGiveAResetWithTheirCause(t *testing.T) {
	for name, test := range map[string]struct {
		change Maintenance
		cause  ResetCause
	}{
		"expiry of every history": {Maintenance{Kind: MaintenanceExpired}, ResetExpired},
		"a removal of details":    {Maintenance{Kind: MaintenanceExpired, Populations: []graphhistory.Population{{Type: "pods", Scope: ""}}}, ResetExpired},
		"a clearing":              {Maintenance{Kind: MaintenanceCleared}, ResetCleared},
		"a change of rules":       {Maintenance{Kind: MaintenanceRules}, ResetRules},
	} {
		t.Run(name, func(t *testing.T) {
			rig := newWatchRig(t, true)
			rig.listPods("web-0")
			rig.settle()
			window, ctx := rig.window()
			watched := rig.watchConnection(window, ctx, "a")
			change := test.change
			for i := range change.Populations {
				change.Populations[i].Environment = rig.env
			}
			rig.hub.Maintained(change)
			rig.step()
			require.Len(t, rig.log.of(watched.Token), 1, "what a read returns changed with no write, and the watch is told")
			delta := rig.next(window, ctx, watched, watched.Cursor)
			require.NotNil(t, delta.Reset)
			assert.Equal(t, test.cause, delta.Reset.Cause)
			assert.True(t, rig.next(window, ctx, watched, delta.Cursor).quiet(), "a reset is told once")
		})
	}
}

func TestWatchACursorThatComesBackMissesNothingAndRepeatsNothingAcrossCommitsAndPages(t *testing.T) {
	rig := newWatchRig(t, true)
	rig.listPods("seed")
	rig.settle()
	window, ctx := rig.window()
	watched := rig.watchConnection(window, ctx, "a")

	names := make([]string, 450)
	for i := range names {
		names[i] = fmt.Sprintf("pod-%03d", i)
	}
	rig.listPods(names...)
	rig.settle()
	rig.step()
	seen := make(map[string]int)
	cursor, pages := watched.Cursor, 0
	for {
		delta := rig.next(window, ctx, watched, cursor)
		pages++
		for _, change := range delta.Nodes {
			seen[change.Resource.Reference.Address.ID]++
		}
		cursor = delta.Cursor
		if !delta.More {
			break
		}
	}
	assert.Greater(t, pages, 1, "a delta of more than one page pages")
	assert.Len(t, seen, len(names)+1, "every resource of the window is told, and the one that the listing closed")
	for name, count := range seen {
		assert.Equal(t, 1, count, "%s is told once", name)
	}

	// Three commits that the reader is away for, and one cursor.
	for _, revision := range []string{"2", "3", "4"} {
		rig.updatePod("pod-000", revision)
		rig.updatePod("pod-"+revision+"00", revision)
	}
	rig.settle()
	away := cursor
	delta := rig.next(window, ctx, watched, away)
	assert.Len(t, delta.Nodes, 6, "what changed while the reader was away is told")
	assert.False(t, delta.More)
	again := rig.next(window, ctx, watched, delta.Cursor)
	assert.True(t, again.quiet(), "and nothing is told twice")
	assert.Len(t, rig.next(window, ctx, watched, away).Nodes, 6, "a cursor reads what it read again: the same cursor, the same window")
	assert.Zero(t, rig.reader.calls("Changes"), "a watch of connections reads the feed of populations")
}

func TestWatchACursorBeforeTheHistoryStartsIsAResetOfExpiredAndAnEmptySettledMovesNoCursor(t *testing.T) {
	rig := newWatchRig(t, true)
	rig.listPods("web-0")
	rig.settle()
	window, ctx := rig.window()
	watched := rig.watchConnection(window, ctx, "a")

	old := rig.cursorAfter(window, watched, "1000")
	delta := rig.next(window, ctx, watched, old)
	require.NotNil(t, delta.Reset, "what the retention deleted cannot be told as a delta")
	assert.Equal(t, ResetExpired, delta.Reset.Cause)
	assert.Empty(t, delta.Nodes)
	assert.NotEqual(t, old, delta.Cursor, "the reset gives the cursor to go on from")
	assert.True(t, rig.next(window, ctx, watched, delta.Cursor).quiet())

	rig.reader.settled = func(graphhistory.Instant) graphhistory.Instant { return "" }
	rig.updatePod("web-0", "2")
	rig.settle()
	held := rig.next(window, ctx, watched, delta.Cursor)
	assert.Equal(t, delta.Cursor, held.Cursor, "a history that cannot say what its answer is complete up to moves no cursor")
	assert.Empty(t, held.Settled)
}

func TestWatchDuplicateAndOutOfOrderEventsGiveRepeatedNudgesAndNeverARepeatedChange(t *testing.T) {
	rig := newWatchRig(t, true)
	rig.listPods("web-0", "web-1")
	rig.settle()
	window, ctx := rig.window()
	watched := rig.watchConnection(window, ctx, "a")

	rig.updatePod("web-0", "2")
	rig.settle()
	event := graphhistory.Event{Kind: graphhistory.EventCommitted, Populations: []graphhistory.Population{rig.pods()}}
	for range 5 {
		rig.hub.Committed(event)
	}
	rig.step()
	assert.Len(t, rig.log.of(watched.Token), 1, "events that repeat are merged")
	first := rig.next(window, ctx, watched, watched.Cursor)
	assert.Equal(t, []string{"modified web-0"}, changedNames(first))

	rig.hub.Committed(event)
	rig.advance(WatchInterval)
	assert.Len(t, rig.log.of(watched.Token), 2, "a nudge may repeat")
	second := rig.next(window, ctx, watched, first.Cursor)
	assert.True(t, second.quiet(), "and the change it tells of is never told again")

	changes := rig.rootOf("web-1", false)
	root := rig.watchRoot(window, ctx, changes)
	rig.updatePod("web-1", "2")
	rig.settle()
	rig.advance(WatchInterval)
	require.Len(t, rig.log.of(root.Token), 1)
	rig.hub.watches.mu.Lock()
	rootEntry := rig.hub.watches.tokens[root.Token].entry
	baseline := rootEntry.peekedAt
	rig.hub.watches.mu.Unlock()
	rig.hub.Committed(graphhistory.Event{Kind: graphhistory.EventCommitted, At: graphhistory.InstantFromMicros(baseline - 1), Populations: []graphhistory.Population{rig.pods()}})
	rig.hub.watches.mu.Lock()
	marked := rootEntry.marked
	rig.hub.watches.mu.Unlock()
	assert.False(t, marked, "an event that is not later than what an entry last read adds nothing: an event that comes late is no news")
	rig.hub.Committed(graphhistory.Event{Kind: graphhistory.EventCommitted, At: graphhistory.InstantFromMicros(baseline + 1), Populations: []graphhistory.Population{rig.pods()}})
	rig.hub.watches.mu.Lock()
	marked = rootEntry.marked
	rig.hub.watches.mu.Unlock()
	assert.True(t, marked, "and one that is later is news")
}

func TestWatchNextWaitsForACommitAndReturnsIt(t *testing.T) {
	rig := newWatchRig(t, false)
	rig.listPods("web-0")
	rig.settle()
	window, ctx := rig.window()
	watched, err := rig.hub.Watch(ctx, window, WatchRequest{
		Changes: &WatchChanges{Connections: []WatchConnection{{PluginID: rigPlugin, Connection: rigConnection, Types: nil}}, Root: nil}, State: nil,
		Notify: false, Load: "", Replaces: "", Cursor: "",
	}, DetailTrimmed)
	require.NoError(t, err)

	type result struct {
		delta Delta
		err   error
	}
	done := make(chan result, 1)
	go func() {
		delta, readErr := rig.hub.Next(ctx, window, watched.Token, watched.Cursor, MaxWatchWait, DetailTrimmed)
		done <- result{delta, readErr}
	}()
	rig.clock.waitArmed(1)
	rig.updatePod("web-0", "2")
	rig.settle()
	got := <-done
	require.NoError(t, got.err)
	assert.Equal(t, []string{"modified web-0"}, changedNames(got.delta), "a call that waits returns the commit that woke it")
	assert.Zero(t, rig.log.count(), "a caller that reads with a wait is sent no nudge")
}

func TestWatchNextReturnsEmptyWhenTheWaitEndsAndRefusesAWaitOverTheCap(t *testing.T) {
	rig := newWatchRig(t, false)
	rig.listPods("web-0")
	rig.settle()
	window, ctx := rig.window()
	watched := rig.watchConnection(window, ctx, "a")

	done := make(chan Delta, 1)
	go func() {
		delta, waitErr := rig.hub.Next(ctx, window, watched.Token, watched.Cursor, MaxWatchWait, DetailTrimmed)
		assert.NoError(t, waitErr)
		done <- delta
	}()
	rig.clock.waitArmed(1)
	rig.clock.Advance(MaxWatchWait)
	delta := <-done
	assert.True(t, delta.quiet(), "a call that waits returns empty when its wait ends")
	assert.NotEmpty(t, delta.Cursor)

	_, err := rig.hub.Next(ctx, window, watched.Token, watched.Cursor, MaxWatchWait+time.Second, DetailTrimmed)
	require.Error(t, err, "a wait is at most MaxWatchWait")
	_, err = rig.hub.Next(ctx, window, watched.Token, watched.Cursor, -time.Second, DetailTrimmed)
	require.Error(t, err)
}

func TestWatchTheNudgeCarriesNoInstantNoCountNoResourceAndNoPopulation(t *testing.T) {
	typ := reflect.TypeFor[Nudge]()
	for i := range typ.NumField() {
		field := typ.Field(i)
		assert.Contains(t, []reflect.Kind{reflect.Bool, reflect.String}, field.Type.Kind(), "the nudge field %s may hold a flag, a token or a cause, and no data", field.Name)
		lower := strings.ToLower(field.Name)
		for _, forbidden := range []string{"at", "time", "instant", "count", "resource", "population", "connection", "plugin"} {
			assert.NotEqual(t, forbidden, lower, "the nudge has no %s", forbidden)
		}
	}
	assert.Equal(t, 5, typ.NumField(), "a token, three flags and an end cause")
}

func TestWatchAnUnknownTokenAndATokenOfAnotherOwnerAreRefusedInTheSameWords(t *testing.T) {
	rig := newWatchRig(t, true)
	rig.listPods("web-0")
	rig.settle()
	window, ctx := rig.window()
	watched := rig.watchConnection(window, ctx, "a")
	other, otherCtx := rig.window()

	_, unknown := rig.hub.Next(otherCtx, other, "no-such-token", "", 0, DetailTrimmed)
	_, stolen := rig.hub.Next(otherCtx, other, watched.Token, "", 0, DetailTrimmed)
	require.Error(t, unknown)
	require.Error(t, stolen)
	assert.Equal(t, unknown.Error(), stolen.Error(), "a token that another owner holds is refused as one that names nothing")
	require.NoError(t, rig.hub.Unwatch(otherCtx, other, watched.Token), "letting go of another owner's token is no error")
	rig.updatePod("web-0", "2")
	rig.settle()
	rig.step()
	assert.Len(t, rig.log.of(watched.Token), 1, "and no effect")

	_, err := rig.hub.Next(ctx, other, watched.Token, "", 0, DetailTrimmed)
	require.Error(t, err, "a read is made for the caller that admitted the call and for no other")
	agent, agentCtx := rig.principal(invocation.KindAgent, "session")
	_, err = rig.hub.Watch(agentCtx, agent, WatchRequest{
		Changes: &WatchChanges{Connections: []WatchConnection{{PluginID: rigPlugin, Connection: rigConnection, Types: nil}}, Root: nil}, State: nil, Notify: false, Load: "", Replaces: "", Cursor: "",
	}, DetailTrimmed)
	require.Error(t, err, "an agent reads no graph while the host gave the policy none for agents")
}

func TestWatchAWatchOfAConnectionTheCallerMayNotReadIsRefused(t *testing.T) {
	rig := newWatchRig(t, true)
	plugin, ctx := rig.principal(invocation.KindPlugin, rigPlugin)
	_, err := rig.hub.Watch(ctx, plugin, WatchRequest{
		Changes: &WatchChanges{Connections: []WatchConnection{{PluginID: rigOther, Connection: rigOtherConn, Types: nil}}, Root: nil}, State: nil,
		Notify: true, Load: "a", Replaces: "", Cursor: "",
	}, DetailTrimmed)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "may not read")
	_, err = rig.hub.Watch(ctx, plugin, WatchRequest{
		Changes: nil, State: &WatchState{PluginID: rigOther, Connection: rigOtherConn}, Notify: true, Load: "a", Replaces: "", Cursor: "",
	}, DetailTrimmed)
	require.Error(t, err, "a watch of the state of a connection is refused as a watch of its data is")
	assert.Zero(t, rig.hub.watches.listening.Load())
}

func TestWatchAnotherConnectionsActivityDoesNotMoveThisWatchsNudge(t *testing.T) {
	rig := newWatchRig(t, true)
	rig.listPods("web-0")
	rig.settle()
	window, ctx := rig.window()
	mine := rig.watchConnection(window, ctx, "a")
	theirs, err := rig.hub.Watch(ctx, window, WatchRequest{
		Changes: &WatchChanges{Connections: []WatchConnection{{PluginID: rigOther, Connection: rigOtherConn, Types: nil}}, Root: nil}, State: nil,
		Notify: true, Load: "b", Replaces: "", Cursor: "",
	}, DetailTrimmed)
	require.NoError(t, err)

	start := rig.clock.Now()
	rig.updatePod("web-0", "2")
	rig.settle()
	rig.step()
	rig.clock.Advance(100 * time.Millisecond)
	rig.hub.Committed(graphhistory.Event{Kind: graphhistory.EventCommitted, Populations: []graphhistory.Population{rig.foreignNodes()}})
	rig.step()
	rig.clock.Advance(20 * time.Millisecond)
	rig.updatePod("web-0", "3")
	rig.settle()
	rig.step()
	rig.advance(WatchInterval - 120*time.Millisecond)
	rig.advance(500 * time.Millisecond)

	assert.Equal(t, []time.Time{start, start.Add(WatchInterval)}, rig.log.timesOf(mine.Token), "a watch is told by what it follows, in an interval of its own")
	assert.Equal(t, []time.Time{start.Add(100 * time.Millisecond)}, rig.log.timesOf(theirs.Token))
}

func TestWatchStateIsToldToTheWatchesThatFollowTheConnectionAndToEveryWatchOfEveryConnection(t *testing.T) {
	rig := newWatchRig(t, true)
	window, ctx := rig.window()
	own, err := rig.hub.Watch(ctx, window, WatchRequest{
		Changes: nil, State: &WatchState{PluginID: rigPlugin, Connection: rigConnection}, Notify: true, Load: "a", Replaces: "", Cursor: "",
	}, DetailTrimmed)
	require.NoError(t, err)
	settings, err := rig.hub.Watch(ctx, window, WatchRequest{Changes: nil, State: &WatchState{PluginID: "", Connection: ""}, Notify: true, Load: "b", Replaces: "", Cursor: ""}, DetailTrimmed)
	require.NoError(t, err)
	assert.Empty(t, own.Cursor, "a watch of state has no cursor")

	rig.hub.StateChanged(rigPlugin, rigConnection, StateFlags{Recording: true})
	rig.step()
	assert.Equal(t, []Nudge{{Token: own.Token, Recording: true}}, rig.log.of(own.Token))
	assert.Equal(t, []Nudge{{Token: settings.Token, Recording: true}}, rig.log.of(settings.Token))
	delta := rig.next(window, ctx, own, "")
	assert.Equal(t, StateFlags{Recording: true}, delta.State, "the flags of the state are read with the watch")
	assert.True(t, rig.next(window, ctx, own, "").quiet(), "and told once")

	rig.advance(WatchInterval)
	rig.hub.StateChanged(rigOther, rigOtherConn, StateFlags{Record: true})
	rig.step()
	assert.Len(t, rig.log.of(own.Token), 1, "a connection that the watch does not follow says nothing to it")
	assert.Equal(t, []Nudge{{Token: settings.Token, Recording: true}, {Token: settings.Token, Record: true}}, rig.log.of(settings.Token), "and every connection says it to a watch of all")

	plugin, pluginCtx := rig.principal(invocation.KindPlugin, rigPlugin)
	scoped, err := rig.hub.Watch(pluginCtx, plugin, WatchRequest{Changes: nil, State: &WatchState{PluginID: "", Connection: ""}, Notify: true, Load: "", Replaces: "", Cursor: ""}, DetailTrimmed)
	require.NoError(t, err)
	rig.advance(WatchInterval)
	rig.hub.StateChanged(rigOther, rigOtherConn, StateFlags{Recording: true})
	rig.hub.StateChanged(rigPlugin, rigConnection, StateFlags{Record: true})
	rig.step()
	assert.Equal(t, []Nudge{{Token: scoped.Token, Record: true}}, rig.log.of(scoped.Token), "a watch of every connection is told of the ones its caller may read, and of no other")
}

func TestWatchStateInterestSaysWhichConnectionsAWatchFollowsAndNothingWhenNoneDoes(t *testing.T) {
	rig := newWatchRig(t, true)
	window, ctx := rig.window()
	assert.False(t, rig.hub.StateWatched())
	assert.False(t, rig.hub.StateFollowed(rigPlugin, rigConnection), "no watch follows anything")
	assert.Equal(t, StateInterest{All: false, Connections: nil}, rig.hub.StateInterest())

	changes := rig.watchConnection(window, ctx, "load")
	assert.False(t, rig.hub.StateWatched(), "a watch of changes follows no state")

	own, err := rig.hub.Watch(ctx, window, WatchRequest{
		Changes: nil, State: &WatchState{PluginID: rigPlugin, Connection: rigConnection}, Notify: true, Load: "a", Replaces: "", Cursor: "",
	}, DetailTrimmed)
	require.NoError(t, err)
	assert.True(t, rig.hub.StateWatched())
	assert.True(t, rig.hub.StateFollowed(rigPlugin, rigConnection))
	assert.False(t, rig.hub.StateFollowed(rigOther, rigOtherConn), "a connection that no watch names is not followed")
	assert.Equal(t, StateInterest{All: false, Connections: []WatchedConnection{{Plugin: rigPlugin, Connection: rigConnection}}}, rig.hub.StateInterest())

	every, err := rig.hub.Watch(ctx, window, WatchRequest{Changes: nil, State: &WatchState{PluginID: "", Connection: ""}, Notify: true, Load: "b", Replaces: "", Cursor: ""}, DetailTrimmed)
	require.NoError(t, err)
	assert.True(t, rig.hub.StateFollowed(rigOther, rigOtherConn), "a watch of every connection follows each")
	assert.True(t, rig.hub.StateInterest().All)

	require.NoError(t, rig.hub.Unwatch(ctx, window, every.Token))
	require.NoError(t, rig.hub.Unwatch(ctx, window, own.Token))
	assert.False(t, rig.hub.StateWatched(), "once the last watch of state is let go nothing follows it")
	assert.Equal(t, StateInterest{All: false, Connections: nil}, rig.hub.StateInterest())
	_ = changes
}

func TestWatchDeltasAreNeverBuiltFromWhatTheCallerMayNotRead(t *testing.T) {
	deltas := make([]Delta, 2)
	for i := range deltas {
		rig := newWatchRig(t, true)
		rig.listPods("web-0")
		rig.settle()
		plugin, callCtx := rig.principal(invocation.KindPlugin, rigPlugin)
		watched := rig.watchConnection(plugin, callCtx, "a")
		rig.updatePod("web-0", "2")
		rig.updatePod("web-0", "3")
		rig.settle()
		if i == 0 {
			// The world that has more: a population of another environment that the caller may not read, with changes recorded after everything it reads, and a frame held back.
			rig.ref.Advance(time.Second)
			listing(t, rig.ref, rig.foreignNodes(), upsertOf("", "node-9", "1", ""))
			release := rig.ref.Hold(rig.foreignNodes())
			require.NoError(t, rig.ref.Update(rig.foreignNodes(), []graphhistory.Upsert{upsertOf("", "node-9", "2", "")}, nil))
			rig.settle()
			t.Cleanup(release)
		}
		rig.step()
		deltas[i] = rig.next(plugin, callCtx, watched, watched.Cursor)
		deltas[i].Cursor = ""
	}
	require.NotEmpty(t, deltas[0].Nodes)
	assert.NotEmpty(t, deltas[0].Settled)
	assert.Equal(t, withoutHandles(t, jsonOf(t, deltas[1])), withoutHandles(t, jsonOf(t, deltas[0])), "a delta built with and without a population outside the reach is the same, Settled included")
}

func TestWatchNothingOutsideTheReachIsTold(t *testing.T) {
	rig := newWatchRig(t, true)
	rig.listPods("web-0")
	rig.settle()
	plugin, ctx := rig.principal(invocation.KindPlugin, rigPlugin)
	watched := rig.watchConnection(plugin, ctx, "a")

	rig.ref.Advance(time.Second)
	listing(t, rig.ref, rig.foreignNodes(), upsertOf("", "node-9", "1", ""))
	var instants []string
	var mu sync.Mutex
	rig.ref.SetEventHandler(func(event graphhistory.Event) {
		if len(event.Populations) > 0 && event.Populations[0].Environment == rig.other {
			mu.Lock()
			instants = append(instants, string(event.At))
			mu.Unlock()
		}
		rig.hub.Committed(event)
	})
	require.NoError(t, rig.ref.Update(rig.foreignNodes(), []graphhistory.Upsert{upsertOf("", "node-9", "2", "")}, nil))
	rig.updatePod("web-0", "2")
	rig.settle()
	mu.Lock()
	require.NotEmpty(t, instants, "the history told the hub of the commit of what the caller may not read")
	mu.Unlock()
	rig.step()
	delta := rig.next(plugin, ctx, watched, watched.Cursor)

	told := []string{jsonOf(t, delta), jsonOf(t, rig.log.all())}
	_, refused := rig.hub.Next(ctx, plugin, "no-such-token", "", 0, DetailTrimmed)
	told = append(told, refused.Error())
	for _, text := range told {
		for _, handle := range []string{string(rig.env), string(rig.other)} {
			assert.NotContains(t, text, handle, "no environment handle is told")
		}
		for _, instant := range instants {
			assert.NotContains(t, text, instant, "the instant of a notice of the history is told to no caller")
		}
	}
	for _, nudge := range rig.log.all() {
		assert.JSONEq(t, `{"token":"`+nudge.Token+`","data":true}`, jsonOf(t, nudge), "a nudge holds a token and flags")
	}
}

func TestWatchAnOwnerRetiredCannotTakeAWatchAndLosesItsWatches(t *testing.T) {
	rig := newWatchRig(t, true)
	rig.listPods("web-0")
	rig.settle()
	window, ctx := rig.window()
	other, otherCtx := rig.window()
	mine := rig.watchConnection(window, ctx, "a")
	_ = rig.watchConnection(other, otherCtx, "a")
	require.Equal(t, 2, int(rig.hub.watches.listening.Load()))

	rig.hub.RetireOwner(window.Owner())
	assert.Equal(t, 1, int(rig.hub.watches.listening.Load()), "the watches of a retired owner are let go of, and no other's")
	rig.step()
	assert.Equal(t, []Nudge{{Token: mine.Token, Ended: EndRetired}}, rig.log.of(mine.Token), "and their pages are told")
	_, err := rig.hub.Watch(ctx, window, WatchRequest{
		Changes: &WatchChanges{Connections: []WatchConnection{{PluginID: rigPlugin, Connection: rigConnection, Types: nil}}, Root: nil}, State: nil,
		Notify: true, Load: "b", Replaces: "", Cursor: "",
	}, DetailTrimmed)
	require.Error(t, err, "a call of a retired owner that was still running cannot take a watch")
	_, err = rig.hub.Next(ctx, window, mine.Token, "", 0, DetailTrimmed)
	require.Error(t, err)

	for i := range 2 * MaxRetiredOwners {
		rig.hub.RetireOwner(fmt.Sprintf("owner-%d", i))
	}
	assert.Len(t, rig.hub.watches.retired, MaxRetiredOwners, "the registry remembers the last owners it retired and no more")
	require.NoError(t, rig.hub.watches.invariants())
}

func TestWatchAnInterestEndsWithItsLoadAndItsWindow(t *testing.T) {
	rig := newWatchRig(t, true)
	rig.listPods("web-0")
	rig.settle()
	window, ctx := rig.window()
	other, otherCtx := rig.window()
	registry := rig.hub.watches
	take := func(principal invocation.Principal, ctx context.Context, load, replaces string) (Watch, error) {
		return rig.hub.Watch(ctx, principal, WatchRequest{
			Changes: &WatchChanges{Connections: []WatchConnection{{PluginID: rigPlugin, Connection: rigConnection, Types: nil}}, Root: nil}, State: nil,
			Notify: true, Load: load, Replaces: replaces, Cursor: "",
		}, DetailTrimmed)
	}

	first, err := take(window, ctx, "load-a", "")
	require.NoError(t, err)
	_, err = take(window, ctx, "load-a", "")
	require.NoError(t, err)
	_, err = take(other, otherCtx, "load-a", "")
	require.NoError(t, err)
	assert.Equal(t, 2, registry.ownedLocked(window.Owner()))

	require.NoError(t, rig.hub.Unwatch(otherCtx, other, first.Token))
	assert.Equal(t, 2, registry.ownedLocked(window.Owner()), "a token of another window is no effect")
	require.NoError(t, rig.hub.Unwatch(ctx, window, first.Token))
	assert.Equal(t, 1, registry.ownedLocked(window.Owner()))

	_, err = take(window, ctx, "load-b", "load-a")
	require.NoError(t, err)
	assert.Equal(t, 1, registry.ownedLocked(window.Owner()), "a page that is loaded again lets go of what the load it replaced left behind")
	assert.Equal(t, 1, registry.ownedLocked(other.Owner()), "and of no other window's")

	rig.hub.RetireOwner(window.Owner())
	assert.Zero(t, registry.ownedLocked(window.Owner()))
	rig.hub.RetireOwner(other.Owner())
	assert.Zero(t, registry.listening.Load(), "every watch was let go of: the registry holds none")
}

func TestWatchAWindowThatIsLoadedAgainAndAgainNeverMeetsTheBound(t *testing.T) {
	rig := newWatchRig(t, true)
	window, ctx := rig.window()
	registry := rig.hub.watches
	take := func(load string) error {
		_, err := rig.hub.Watch(ctx, window, WatchRequest{
			Changes: &WatchChanges{Connections: []WatchConnection{{PluginID: rigPlugin, Connection: rigConnection, Types: nil}}, Root: nil}, State: nil,
			Notify: true, Load: load, Replaces: "", Cursor: "",
		}, DetailTrimmed)
		return err
	}

	for load := range 5 * MaxWatchesWindow {
		require.NoError(t, take(fmt.Sprintf("load-%d", load)), "watches of earlier loads are let go of to make room for the load that asks")
	}
	assert.LessOrEqual(t, registry.ownedLocked(window.Owner()), MaxWatchesWindow)

	for range MaxWatchesWindow {
		_ = take("one-load")
	}
	err := take("one-load")
	require.Error(t, err, "one load that asks for more than the bound is refused")
	assert.Contains(t, err.Error(), "limit")
	assert.Equal(t, MaxWatchesWindow, registry.ownedLocked(window.Owner()))
	require.NoError(t, registry.invariants())
}

func TestWatchAnOwnerAtItsBoundLetsGoOfAWhollyOlderLoadAndTellsEachWatchItLetGoOf(t *testing.T) {
	rig := newWatchRig(t, true)
	window, ctx := rig.window()
	take := func(load string) Watch {
		return rig.watchConnection(window, ctx, load)
	}

	old := take("old")
	var kept []Watch
	for range MaxWatchesWindow - 1 {
		kept = append(kept, take("new"))
	}
	require.Equal(t, MaxWatchesWindow, rig.hub.watches.ownedLocked(window.Owner()))

	take("new")
	assert.Equal(t, MaxWatchesWindow, rig.hub.watches.ownedLocked(window.Owner()), "the old load's watch went, and the new load's came")
	rig.step()
	assert.Equal(t, []Nudge{{Token: old.Token, Ended: EndRoom}}, rig.log.of(old.Token), "the page that held it is told, by the token the host made")
	for _, watched := range kept {
		assert.Empty(t, rig.log.of(watched.Token), "a watch that was kept is told nothing")
	}
	assert.Equal(t, 1, rig.log.count())
}

func TestWatchAnOwnerAtItsBoundKeepsLoadsAsRecentAsTheAskerAndRefusesIt(t *testing.T) {
	rig := newWatchRig(t, true)
	window, ctx := rig.window()
	take := func(load string) error {
		_, err := rig.hub.Watch(ctx, window, WatchRequest{
			Changes: &WatchChanges{Connections: []WatchConnection{{PluginID: rigPlugin, Connection: rigConnection, Types: nil}}, Root: nil}, State: nil,
			Notify: true, Load: load, Replaces: "", Cursor: "",
		}, DetailTrimmed)
		return err
	}

	for range MaxWatchesWindow / 2 {
		require.NoError(t, take("main"))
		require.NoError(t, take("remote"))
	}
	for _, load := range []string{"main", "remote"} {
		err := take(load)
		require.Error(t, err, "a page whose watches are as recent as the other's is refused and not given room at the other's cost")
		assert.Contains(t, err.Error(), "limit")
	}
	assert.Equal(t, MaxWatchesWindow, rig.hub.watches.ownedLocked(window.Owner()))
	rig.step()
	assert.Zero(t, rig.log.count(), "no page lost anything")
}

func TestWatchAnOwnerAtItsBoundLetsGoOfTheLoadThatWasHeardFromLongestAgo(t *testing.T) {
	rig := newWatchRig(t, true)
	window, ctx := rig.window()
	take := func(load string, count int) []Watch {
		taken := make([]Watch, 0, count)
		for range count {
			taken = append(taken, rig.watchConnection(window, ctx, load))
		}
		return taken
	}

	first := take("first", 5)
	second := take("second", MaxWatchesWindow-5)
	require.NoError(t, rig.hub.Unwatch(ctx, window, first[0].Token)) // the first load is heard from: a page that lets go of something is there
	take("third", 1)
	require.Equal(t, MaxWatchesWindow, rig.hub.watches.ownedLocked(window.Owner()))

	take("fresh", 1)
	rig.step()
	var told []string
	for _, nudge := range rig.log.all() {
		assert.Equal(t, EndRoom, nudge.Ended)
		told = append(told, nudge.Token)
	}
	tokens := make([]string, len(second))
	for i, watched := range second {
		tokens[i] = watched.Token
	}
	assert.ElementsMatch(t, tokens, told, "the second load asked longest ago and is let go of, and not the first, whose watches are the oldest")
}

func TestWatchTheCapDependsOnTheKindOfCallerAndTheHostHoldsMost(t *testing.T) {
	rig := newWatchRig(t, true)
	types := make([]string, MaxWatchesHost+1)
	for i := range types {
		types[i] = fmt.Sprintf("type-%04d", i)
	}
	rig.sources.set(accesstest.Observing("bulk", "b1", rig.env, types[:900]...))
	host, hostCtx := rig.principal(invocation.KindHost, "")
	for i := range MaxWatchesHost {
		_, err := rig.hub.Watch(hostCtx, host, WatchRequest{
			Changes: &WatchChanges{Connections: []WatchConnection{{PluginID: "bulk", Connection: "b1", Types: []string{types[i%900]}}}, Root: nil}, State: nil,
			Notify: false, Load: "", Replaces: "", Cursor: "",
		}, DetailTrimmed)
		require.NoError(t, err, "watch %d of the host", i)
	}
	_, err := rig.hub.Watch(hostCtx, host, WatchRequest{
		Changes: &WatchChanges{Connections: []WatchConnection{{PluginID: "bulk", Connection: "b1", Types: nil}}, Root: nil}, State: nil, Notify: false, Load: "", Replaces: "", Cursor: "",
	}, DetailTrimmed)
	require.Error(t, err, "the host holds MaxWatchesHost")
	assert.Contains(t, err.Error(), "limit")
	assert.Len(t, rig.hub.watches.entries, 900, "watches of the same population share an entry")

	plugin, pluginCtx := rig.principal(invocation.KindPlugin, rigPlugin)
	for range MaxWatchesGuest {
		rig.watchConnection(plugin, pluginCtx, "")
	}
	_, err = rig.hub.Watch(pluginCtx, plugin, WatchRequest{
		Changes: &WatchChanges{Connections: []WatchConnection{{PluginID: rigPlugin, Connection: rigConnection, Types: nil}}, Root: nil}, State: nil, Notify: false, Load: "", Replaces: "", Cursor: "",
	}, DetailTrimmed)
	require.Error(t, err, "every other kind holds MaxWatchesGuest")
	require.NoError(t, rig.hub.watches.invariants())
	assert.Equal(t, MaxWatchesWindow, WatchLimit(invocation.KindWindow))
}

func TestWatchTakingAWatchIsGrantedWhateverTheHistoryIsJustNow(t *testing.T) {
	rig := newWatchRig(t, true)
	rig.listPods("web-0")
	rig.settle()
	rig.gate.set(func(g *scriptedGate) { g.off = true })
	window, ctx := rig.window()
	watched := rig.watchConnection(window, ctx, "a")
	assert.Empty(t, watched.Cursor, "a history that is off is not asked anything")
	assert.Zero(t, rig.reader.calls("PopulationChanges"))

	delta := rig.next(window, ctx, watched, "")
	require.NotNil(t, delta.Reset)
	assert.Equal(t, ResetUnavailable, delta.Reset.Cause)
	assert.True(t, rig.next(window, ctx, watched, "").quiet(), "a history that is unavailable is told once and not in a storm")

	rig.gate.set(func(g *scriptedGate) { g.off = false })
	back := rig.next(window, ctx, watched, "")
	require.NotNil(t, back.Reset, "and again when it is back")
	assert.Equal(t, ResetUnavailable, back.Reset.Cause)
	assert.NotEmpty(t, back.Cursor)
	assert.True(t, rig.next(window, ctx, watched, back.Cursor).quiet())

	rig.gate.set(func(g *scriptedGate) { g.cleared = "1700000000000009" })
	cleared := rig.next(window, ctx, watched, back.Cursor)
	require.NotNil(t, cleared.Reset)
	assert.Equal(t, ResetCleared, cleared.Reset.Cause, "a clearing of the history of what the watch reads is a reset of it")
}

func TestWatchRunsAreToldInTheProjectionTheWatchWasTakenWith(t *testing.T) {
	rig := newWatchRig(t, true)
	rig.listPods("web-0")
	rig.settle()
	windows, scope, _ := authenticatedWindow(t)
	rig.hub.policy = access.New(rig.sources, access.WithWindows(windows), access.WithHostWindows(stateHostWindow{native: scope.Principal()}))
	window, ctx := rig.admitted(scope)
	ctx = windows.Authenticate(ctx)
	trimmed := rig.watchConnection(window, ctx, "a")
	full, err := rig.hub.Watch(ctx, window, WatchRequest{
		Changes: &WatchChanges{Connections: []WatchConnection{{PluginID: rigPlugin, Connection: rigConnection, Types: nil}}, Root: nil}, State: nil,
		Notify: true, Load: "b", Replaces: "", Cursor: "",
	}, DetailFull)
	require.NoError(t, err)
	require.Len(t, rig.hub.watches.entries, 2, "a projection of its own is an entry of its own")

	rig.ref.Advance(time.Second)
	stamp := rig.ref.Clock()
	digest := strings.Repeat("a", 64)
	require.NoError(t, rig.ref.RecordActionRun(context.Background(), graphhistory.ActionRun{
		Environment: rig.env, RunID: "run-1", PluginID: rigPlugin, ActionID: "restart", DescriptorDigest: digest, ParamsHash: digest, ActorKind: "agent", SessionLabel: "a1b2c3d4",
		Outcome: "succeeded", Started: stamp, Finished: stamp,
		Links: []graphhistory.ActionLink{{Node: graphhistory.Ref{Environment: rig.env, Type: "pods", Scope: namespaceDefault, Name: "web-0"}, Incarnation: "uid-web-0", Role: graphhistory.ActionRoleTarget, Disposition: ""}},
	}))
	rig.settle()
	rig.step()
	require.Len(t, rig.log.of(trimmed.Token), 1, "a run is a commit of the populations it touched")

	short := rig.next(window, ctx, trimmed, trimmed.Cursor)
	require.Len(t, short.Runs, 1)
	assert.Equal(t, "restart", short.Runs[0].ActionID)
	assert.Empty(t, short.Runs[0].SessionLabel, "a watch that was not taken with the full projection is told no session label")
	assert.Empty(t, short.Runs[0].ParamsHash, "and no parameter hash")
	assert.NotEqual(t, "run-1", short.Runs[0].RunID, "and no identifier of the run that names its record")
	require.Len(t, short.Runs[0].Links, 1)
	assert.Equal(t, "web-0", short.Runs[0].Links[0].Resource.Reference.Address.ID)
	assert.Equal(t, graphhistory.ActionRoleTarget, short.Runs[0].Links[0].Role)

	whole := rig.next(window, ctx, full, full.Cursor)
	require.Len(t, whole.Runs, 1)
	assert.Equal(t, "run-1", whole.Runs[0].RunID)
	assert.Equal(t, "a1b2c3d4", whole.Runs[0].SessionLabel)
	assert.Equal(t, digest, whole.Runs[0].ParamsHash)
	assert.True(t, rig.next(window, ctx, trimmed, short.Cursor).quiet(), "a run is told once")
}

func TestAgentWatchDoesNotRevealRunsOnHiddenTargets(t *testing.T) {
	rig := newWatchRig(t, true)
	rig.sources.set(accesstest.Observing(rigPlugin, rigConnection, rig.env, "pods"))
	rig.hub.policy = access.New(rig.sources, access.WithAgents(accesstest.NewAgents("session", fixtureKey())))
	caller, ctx := rig.admitted(invocation.ForAgent("session"))
	rig.listPods("web-0")
	rig.settle()
	watched := rig.watchConnection(caller, ctx, "")
	pod := graphhistory.ActionLink{Node: podRef(rig.env, "web-0"), Incarnation: "uid-web-0", Role: graphhistory.ActionRoleTarget}
	receipt := pod
	receipt.Role, receipt.Disposition = graphhistory.ActionRoleAffected, graphhistory.ActionDispositionAccepted
	node := graphhistory.ActionLink{Node: graphhistory.Ref{Environment: rig.env, Type: "nodes", Name: "node-1"}, Incarnation: "uid-node", Role: graphhistory.ActionRoleTarget}
	digest := strings.Repeat("a", 64)
	for n := range graphhistory.DefaultActionRuns + 1 {
		rig.ref.Advance(time.Second)
		stamp := rig.ref.Clock()
		action, links := "drain", []graphhistory.ActionLink{node, receipt}
		if n == graphhistory.DefaultActionRuns {
			action, links = "restart", []graphhistory.ActionLink{pod}
		}
		require.NoError(t, rig.ref.RecordActionRun(ctx, graphhistory.ActionRun{
			Environment: rig.env, RunID: "run-" + string(stamp), PluginID: rigPlugin, ActionID: action, DescriptorDigest: digest, ParamsHash: digest, ActorKind: "agent", SessionLabel: "a1b2c3d4",
			Outcome: "succeeded", Started: stamp, Finished: stamp, Links: links,
		}))
	}
	rig.settle()
	delta := rig.next(caller, ctx, watched, watched.Cursor)
	require.Len(t, delta.Runs, 1)
	require.Equal(t, "restart", delta.Runs[0].ActionID)
}

func TestGraphPrivateHistoryRequiresAnAuthenticatedHostWindow(t *testing.T) {
	windows, native, _ := authenticatedWindow(t)
	grant := invocation.NewGrantHandle("grant-0001", rigPlugin, rigConnection)
	for _, tc := range []struct {
		name       string
		scope      *invocation.Scope
		stamped    bool
		hostWindow bool
		full       bool
	}{
		{"host", invocation.NewScope(invocation.KindHost), false, false, false},
		{"host window", native, true, true, true},
		{"unstamped host window", native, false, true, false},
		{"another window's stamp", invocation.NewScope(invocation.KindWindow), true, true, false},
		{"authenticated browser", native, true, false, false},
		{"plugin", invocation.ForPlugin(rigPlugin), true, false, false},
		{"plugin UI", invocation.ForPluginUI(rigPlugin, invocation.ForWindow(nil, "", nil).Principal()), true, false, false},
		{"agent", invocation.ForAgent("session"), true, false, false},
		{"automation", invocation.ForAutomation(grant), true, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rig := newWatchRig(t, true)
			p, ctx := rig.admitted(tc.scope)
			plain := ctx
			if tc.stamped {
				ctx = windows.Authenticate(ctx)
			}
			options := []access.Option{access.WithWindows(windows), access.WithAgents(accesstest.NewAgents("session", access.Key{Plugin: rigPlugin, Connection: rigConnection}))}
			if tc.hostWindow {
				options = append(options, access.WithHostWindows(stateHostWindow{native: p}))
			}
			rig.hub.policy = access.New(rig.sources, options...)
			rig.listPods("web-0")
			rig.settle()
			watched, watchErr := rig.hub.Watch(ctx, p, WatchRequest{Changes: &WatchChanges{Connections: []WatchConnection{{PluginID: rigPlugin, Connection: rigConnection}}}}, DetailFull)
			if p.Kind() == invocation.KindPluginUI {
				require.Error(t, watchErr)
				assert.Equal(t, "FORBIDDEN", codeOf(watchErr))
				assert.Empty(t, watched.Token)
			} else {
				require.NoError(t, watchErr)
			}
			rig.ref.Advance(time.Second)
			stamp := rig.ref.Clock()
			digest := strings.Repeat("b", 64)
			require.NoError(t, rig.ref.RecordActionRun(ctx, graphhistory.ActionRun{
				Environment: rig.env, RunID: "run-1", PluginID: rigPlugin, ActionID: "restart", DescriptorDigest: digest, ParamsHash: digest, ActorKind: "agent", SessionLabel: "a1b2c3d4",
				Outcome: "succeeded", Started: stamp, Finished: stamp,
				Links: []graphhistory.ActionLink{{Node: podRef(rig.env, "web-0"), Incarnation: "uid-web-0", Role: graphhistory.ActionRoleTarget}},
			}))
			rig.settle()
			info, err := rig.hub.Info(agentRead(ctx, t, OperationInfo), p, infoOfConnection(), WithSize())
			require.NoError(t, err)
			assert.Equal(t, tc.full, info.Size.UsedBytes > 0)
			assert.Equal(t, tc.full, info.Usage != (Usage{}))
			runs, err := rig.hub.ActionRuns(agentRead(ctx, t, OperationActionRuns), p, ActionRunsRequest{Target: withIncarnation(clusterPod(rigConnection, "web-0"), "uid-web-0")}, DetailFull)
			require.NoError(t, err)
			require.Len(t, runs.Runs, 1)
			assert.Equal(t, !tc.full, runs.Trimmed)
			run := runs.Runs[0]
			assert.Equal(t, tc.full, run.RunID == "run-1")
			assert.Equal(t, tc.full, run.SessionLabel != "")
			assert.Equal(t, tc.full, run.ParamsHash != "")
			if p.Kind() == invocation.KindPluginUI {
				return
			}
			delta, err := rig.hub.Next(ctx, p, watched.Token, watched.Cursor, 0, DetailFull)
			require.NoError(t, err)
			require.Len(t, delta.Runs, 1)
			change := delta.Runs[0]
			assert.Equal(t, run.RunID, change.RunID)
			assert.Equal(t, run.SessionLabel, change.SessionLabel)
			assert.Equal(t, run.ParamsHash, change.ParamsHash)
			if tc.full {
				less, readErr := rig.hub.Next(plain, p, watched.Token, watched.Cursor, 0, DetailFull)
				require.NoError(t, readErr)
				require.Len(t, less.Runs, 1)
				assert.Empty(t, less.Runs[0].SessionLabel, "registration cannot authenticate a later read")
			}
		})
	}
}

func agentWatchRig(t *testing.T) *watchRig {
	t.Helper()
	rig := newWatchRig(t, true)
	key := access.Key{Plugin: rigPlugin, Connection: rigConnection}
	rig.hub.policy = access.New(rig.sources, access.WithAgents(accesstest.NewAgents("first", key).Also("second", key)))
	rig.listPods("web-0")
	rig.settle()
	return rig
}

func TestWatchAgentSessionCountsReservationsAndLiveWatchesAcrossOwners(t *testing.T) {
	rig := agentWatchRig(t)
	request := WatchRequest{Changes: &WatchChanges{Connections: []WatchConnection{{PluginID: rigPlugin, Connection: rigConnection}}}}
	for range MaxWatchesGuest - 1 {
		p, ctx := rig.principal(invocation.KindAgent, "first")
		rig.watchConnection(p, ctx, "")
	}
	taken, resume := rig.holdObservation()
	last, lastCtx := rig.principal(invocation.KindAgent, "first")
	result := make(chan Watch, 1)
	go func() {
		w, err := rig.hub.Watch(lastCtx, last, request, DetailTrimmed)
		assert.NoError(t, err)
		result <- w
	}()
	<-taken
	another, ctx := rig.principal(invocation.KindAgent, "first")
	before := rig.reader.calls("PopulationChanges")
	_, err := rig.hub.Watch(ctx, another, request, DetailTrimmed)
	require.Error(t, err, "the last place is already reserved")
	assert.Equal(t, "RESOURCE_LIMIT", codeOf(err))
	assert.Equal(t, before, rig.reader.calls("PopulationChanges"))
	free, freeCtx := rig.principal(invocation.KindAgent, "second")
	rig.watchConnection(free, freeCtx, "")
	resume()
	watched := <-result
	_, err = rig.hub.Watch(ctx, another, request, DetailTrimmed)
	require.Error(t, err, "the reservation became a live watch")
	assert.Equal(t, "RESOURCE_LIMIT", codeOf(err))
	require.NoError(t, rig.hub.Unwatch(lastCtx, last, watched.Token))
	rig.watchConnection(another, ctx, "")
	require.NoError(t, rig.hub.watches.invariants())
}

func TestWatchAgentWaitsAreLimitedBeforeReadingAcrossOwners(t *testing.T) {
	rig := agentWatchRig(t)
	waiting, cancel := context.WithCancel(t.Context())
	defer cancel()
	results := make(chan error, access.SessionWaits+1)
	start := func(session string) {
		p, ctx := rig.principal(invocation.KindAgent, session)
		w := rig.watchConnection(p, ctx, "")
		go func() {
			call, stop := context.WithCancel(ctx)
			defer stop()
			release := context.AfterFunc(waiting, stop)
			defer release()
			_, err := rig.hub.Next(call, p, w.Token, w.Cursor, MaxWatchWait, DetailTrimmed)
			results <- err
		}()
	}
	for range access.SessionWaits {
		start("first")
	}
	rig.clock.waitArmed(access.SessionWaits)
	start("second")
	rig.clock.waitArmed(access.SessionWaits + 1)
	p, ctx := rig.principal(invocation.KindAgent, "first")
	w := rig.watchConnection(p, ctx, "")
	rig.updatePod("web-0", "2")
	rig.settle()
	before := rig.reader.calls("PopulationChanges")
	_, err := rig.hub.Next(ctx, p, w.Token, w.Cursor, MaxWatchWait, DetailTrimmed)
	require.Error(t, err, "even a read that could answer at once needs a wait place")
	assert.Equal(t, "RESOURCE_LIMIT", codeOf(err))
	assert.Equal(t, before, rig.reader.calls("PopulationChanges"))
	assert.Equal(t, []string{"modified web-0"}, changedNames(rig.next(p, ctx, w, w.Cursor)), "reads without a wait need no place")
	cancel()
	for range access.SessionWaits + 1 {
		require.ErrorIs(t, <-results, context.Canceled)
	}
	delta, err := rig.hub.Next(ctx, p, w.Token, w.Cursor, MaxWatchWait, DetailTrimmed)
	require.NoError(t, err)
	assert.Equal(t, []string{"modified web-0"}, changedNames(delta), "cancellation gave the places back")
}

func TestWatchAgentLosingReachGetsNoNudgeOrReset(t *testing.T) {
	rig := agentWatchRig(t)
	p, ctx := rig.principal(invocation.KindAgent, "first")
	other, otherCtx := rig.principal(invocation.KindAgent, "second")
	live := rig.watchConnection(other, otherCtx, "")
	named := rig.watchConnection(p, ctx, "")
	all, err := rig.hub.Watch(ctx, p, WatchRequest{Changes: &WatchChanges{}, Notify: true}, DetailTrimmed)
	require.NoError(t, err)
	state, err := rig.hub.Watch(ctx, p, WatchRequest{State: &WatchState{PluginID: rigPlugin, Connection: rigConnection}, Notify: true}, DetailTrimmed)
	require.NoError(t, err)
	rig.hub.StateChanged(rigPlugin, rigConnection, StateFlags{Recording: true})
	rig.hub.policy = access.New(rig.sources, access.WithAgents(accesstest.NewAgents("second", access.Key{Plugin: rigPlugin, Connection: rigConnection})))
	rig.hub.AgentReachChanged("")
	rig.updatePod("web-0", "2")
	rig.settle()
	rig.hub.Maintained(Maintenance{Kind: MaintenanceExpired, Populations: []graphhistory.Population{rig.pods()}})
	rig.step()
	rig.advance(WatchInterval)
	for _, w := range []Watch{named, all, state} {
		assert.Empty(t, rig.log.of(w.Token))
		delta, readErr := rig.hub.Next(ctx, p, w.Token, w.Cursor, 0, DetailFull)
		require.EqualError(t, readErr, unknownWatch().Error())
		assert.Empty(t, delta)
	}
	assert.Equal(t, []Nudge{{Token: live.Token, Data: true}}, rig.log.of(live.Token))
	require.NoError(t, rig.hub.watches.invariants())
}

func TestWatchAgentExpandedReachDropsOnlyRevokedPopulations(t *testing.T) {
	rig := agentWatchRig(t)
	keep := access.Key{Plugin: rigOther, Connection: rigOtherConn}
	both := accesstest.NewAgents("first", keep, access.Key{Plugin: rigPlugin, Connection: rigConnection})
	rig.hub.policy = access.New(rig.sources, access.WithAgents(both))
	p, ctx := rig.principal(invocation.KindAgent, "first")
	w, err := rig.hub.Watch(ctx, p, WatchRequest{Changes: &WatchChanges{}, Notify: true}, DetailTrimmed)
	require.NoError(t, err)
	rig.hub.policy = access.New(rig.sources, access.WithAgents(accesstest.NewAgents("first", keep)))
	rig.hub.AgentReachChanged("")
	reduced := rig.next(p, ctx, w, w.Cursor)
	require.NotNil(t, reduced.Reset)
	require.Equal(t, []WatchedConnection{{Plugin: keep.Plugin, Connection: keep.Connection}}, reduced.Reset.Connections)
	rig.hub.Maintained(Maintenance{Kind: MaintenanceExpired, Populations: []graphhistory.Population{rig.pods()}})
	rig.updatePod("web-0", "2")
	rig.settle()
	rig.step()
	rig.hub.Maintained(Maintenance{Kind: MaintenanceExpired, Environments: []graphhistory.Environment{rig.env}})
	rig.advance(WatchInterval)
	assert.Empty(t, rig.log.of(w.Token), "a revoked population never produces a nudge")
	assert.Nil(t, rig.next(p, ctx, w, reduced.Cursor).Reset, "no maintenance reset from a revoked population")
	rig.hub.Maintained(Maintenance{Kind: MaintenanceExpired, Populations: []graphhistory.Population{rig.foreignNodes()}})
	rig.advance(WatchInterval)
	assert.Equal(t, []Nudge{{Token: w.Token, Data: true}}, rig.log.of(w.Token), "the remaining population is still followed")
}

type revokingAgent struct {
	revoke func()
}

func (*revokingAgent) SessionCurrent(session string) bool { return session != "" }

func (a *revokingAgent) Reads(_, _, _ string) bool {
	revoke := a.revoke
	if revoke == nil {
		return false
	}
	a.revoke = nil
	revoke()
	return true // The answer in flight was made under the old policy.
}

func TestWatchAgentRevocationDuringStateDeliverySuppressesTheNudge(t *testing.T) {
	rig := agentWatchRig(t)
	caller, ctx := rig.principal(invocation.KindAgent, "first")
	state, err := rig.hub.Watch(ctx, caller, WatchRequest{State: &WatchState{}, Notify: true}, DetailTrimmed)
	require.NoError(t, err)
	agent := &revokingAgent{revoke: func() { rig.hub.AgentReachChanged("") }}
	rig.hub.policy = access.New(rig.sources, access.WithAgents(agent))
	rig.hub.StateChanged(rigPlugin, rigConnection, StateFlags{Recording: true})
	rig.step()
	require.Nil(t, agent.revoke)
	assert.Empty(t, rig.log.of(state.Token))
	delta, err := rig.hub.Next(ctx, caller, state.Token, "", 0, DetailTrimmed)
	require.NoError(t, err)
	assert.Empty(t, delta.State)
}

func TestWatchAgentRevocationDuringReadSuppressesTheAnswer(t *testing.T) {
	for _, registering := range []bool{true, false} {
		t.Run(fmt.Sprintf("registration=%t", registering), func(t *testing.T) {
			rig := agentWatchRig(t)
			keep := access.Key{Plugin: rigOther, Connection: rigOtherConn}
			agents := accesstest.NewAgents("first", keep, access.Key{Plugin: rigPlugin, Connection: rigConnection})
			rig.hub.policy = access.New(rig.sources, access.WithAgents(agents))
			p, ctx := rig.principal(invocation.KindAgent, "first")
			request := WatchRequest{Changes: &WatchChanges{}}
			var w Watch
			if !registering {
				var err error
				w, err = rig.hub.Watch(ctx, p, request, DetailTrimmed)
				require.NoError(t, err)
				rig.updatePod("web-0", "2")
				rig.settle()
			}
			rig.reader.settled = func(at graphhistory.Instant) graphhistory.Instant {
				rig.hub.policy = access.New(rig.sources, access.WithAgents(accesstest.NewAgents("first", keep)))
				rig.hub.AgentReachChanged("")
				return at
			}
			if registering {
				got, err := rig.hub.Watch(ctx, p, request, DetailTrimmed)
				require.Error(t, err, "no cursor may escape a revoked registration")
				assert.Empty(t, got)
				assert.Zero(t, rig.hub.watches.listening.Load())
				return
			}
			got, err := rig.hub.Next(ctx, p, w.Token, w.Cursor, 0, DetailTrimmed)
			require.Error(t, err, "a page read before the revocation must not escape afterwards")
			assert.Empty(t, got)
		})
	}
}

func TestWatchAgentRevocationFencesPendingAdmission(t *testing.T) {
	rig := agentWatchRig(t)
	p, ctx := rig.principal(invocation.KindAgent, "first")
	taken, resume := rig.holdObservation()
	result := make(chan error, 1)
	go func() {
		_, err := rig.hub.Watch(ctx, p, WatchRequest{Changes: &WatchChanges{}, Notify: true}, DetailTrimmed)
		result <- err
	}()
	<-taken
	rig.hub.AgentReachChanged("first")
	resume()
	err := <-result
	require.Error(t, err)
	assert.Equal(t, "FORBIDDEN", codeOf(err))
	assert.Zero(t, rig.reader.calls("PopulationChanges"))
	assert.Empty(t, rig.log.all())
	require.NoError(t, rig.hub.watches.invariants())
}

func TestWatchTheRegistryHoldsOneGoroutineAndBoundedStateUnderLoad(t *testing.T) {
	rig := newWatchRig(t, false)
	rig.listPods("web-0")
	rig.settle()
	baseline := runtime.NumGoroutine()
	windows := make([]invocation.Principal, 0, 40)
	contexts := make([]context.Context, 0, 40)
	for range 40 {
		window, ctx := rig.window()
		windows, contexts = append(windows, window), append(contexts, ctx)
		for load := range 3 * MaxWatchesWindow {
			rig.watchConnection(window, ctx, fmt.Sprintf("load-%d", load))
		}
	}
	assert.Len(t, rig.hub.watches.entries, len(windows), "each window has one admission for its watches")
	rig.hub.watches.senders.Wait()
	for runtime.NumGoroutine() > baseline+1 {
		// The goroutines that told the nudges of the owners have told them all and are returning: the scheduler only has to retire them. What is left is the pump, and none for a watch.
		runtime.Gosched()
	}
	require.NoError(t, rig.hub.watches.invariants())
	for i := range windows {
		assert.LessOrEqual(t, rig.hub.watches.ownedLocked(windows[i].Owner()), MaxWatchesWindow)
		_ = contexts[i]
	}

	rig.hub.Close()
	assert.Zero(t, rig.hub.watches.listening.Load())
	assert.Empty(t, rig.hub.watches.entries)
	assert.Empty(t, rig.hub.watches.types, "the index holds nothing once its entries are gone")
	for runtime.NumGoroutine() > baseline {
		// The pump has returned: the scheduler only has to retire its goroutine.
		runtime.Gosched()
	}
	_, err := rig.hub.Watch(contexts[0], windows[0], WatchRequest{
		Changes: &WatchChanges{Connections: []WatchConnection{{PluginID: rigPlugin, Connection: rigConnection, Types: nil}}, Root: nil}, State: nil, Notify: true, Load: "x", Replaces: "", Cursor: "",
	}, DetailTrimmed)
	require.Error(t, err, "a hub that is closed takes no watch")
	assert.Zero(t, rig.hub.watches.listening.Load())
}
