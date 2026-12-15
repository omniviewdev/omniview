package resource

import (
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
)

// WHAT THE WINDOWS WERE TOLD, BEFORE AND AFTER THE CUTOVER. The history signal's event was replaced by `resource/graph-watch/changed`, and what the host tells a window of a
// change must stay the same for everything the window may read.
//
// The table below applies each window's boundary to what the old signal delivered (graph_history_signals.go at 58a0c427a: `changedBy`, `marksOf`, `markLocked`,
// `compareLocked`, `historyMoved`, `infoChanged` and `subscribe`): for each cause, which flags each kind of interest was told. An interest was in one connection with its data (it was told
// data, recording and record of that connection), in one connection without it (recording and record), or in every connection (recording and record, of every one, whatever the policy of
// the host said of the connection: an interest with no target was admitted for no connection). Data was told only to an interest in the data of a connection whose own sources observed the
// population; recording and record were told for the connection the interest named, and for no other. The old event reached every window and every plugin's code in it; the new nudge
// reaches the window that holds the watch (a page of a browser is told by an event with no flag at all, see TestGraphWatchTheNudgeIsToldToTheWindowThatHoldsTheWatch...).
//
// The test replays each cause through the service, feed, registry and nudge. Both Settings windows must hear every permitted flag, and nothing from a connection their boundary denies.

// told says which flags an interest was told: d is data, r is recording and k is the record.
type told string

func (t told) has(flag rune) bool { return strings.ContainsRune(string(t), flag) }

// watchDeliveryRow is one cause and what the old signal told to each kind of interest.
type watchDeliveryRow struct {
	cause string
	// busy is an interest in the data and the state of the connection busy; recording one in the state of busy alone; every one in the state of every connection; quiet one in the data and
	// the state of quiet, which is another environment; refused is every connection's state, taken by the window that the policy of the host refuses the connection busy.
	busy, recording, every, quiet, refused told
	do                                     func(t *testing.T, rig *watchHostRig)
}

func deliveryRows() []watchDeliveryRow {
	return []watchDeliveryRow{
		{
			cause: "a commit of a population busy observes", busy: "d", recording: "", every: "", quiet: "", refused: "",
			do: func(t *testing.T, rig *watchHostRig) { rig.changePod(t, "busy", rig.busy) },
		},
		{
			cause: "a commit of a population nobody observes", busy: "", recording: "", every: "", quiet: "", refused: "",
			do: func(_ *testing.T, rig *watchHostRig) {
				rig.ingest.onSinkEvent(graphhistory.Event{
					Kind: graphhistory.EventCommitted, Populations: []graphhistory.Population{
						{Environment: rig.busy, Type: "sprockets", Scope: ""}, {Environment: "env-9", Type: "pods", Scope: ""},
					},
				})
			},
		},
		{
			cause: "the first commit of busy's environment", busy: "dr", recording: "r", every: "r", quiet: "", refused: "",
			do: func(t *testing.T, rig *watchHostRig) {
				rig.ingest.environmentCleared(rig.busy)
				rig.changePod(t, "busy", rig.busy)
			},
		},
		{
			cause: "maintenance removed older details of a type busy observes", busy: "d", recording: "", every: "", quiet: "", refused: "",
			do: func(_ *testing.T, rig *watchHostRig) {
				rig.ingest.maintained(graphhistory.Population{Environment: rig.busy, Type: "pods", Scope: ""})
			},
		},
		{
			cause: "expiry moved where the history starts", busy: "dr", recording: "r", every: "r", quiet: "dr", refused: "r",
			do: func(_ *testing.T, rig *watchHostRig) { rig.ingest.historyMoved() },
		},
		{
			cause: "the person chose another promptness", busy: "r", recording: "r", every: "r", quiet: "r", refused: "r",
			do: func(_ *testing.T, rig *watchHostRig) {
				rig.settings.level.Store(graphhistory.PromptnessEconomy)
				rig.ingest.SettingsChanged()
			},
		},
		{
			cause: "a question about older details of busy", busy: "k", recording: "k", every: "k", quiet: "", refused: "",
			do: func(_ *testing.T, rig *watchHostRig) {
				seen := []detailsSeen{{typ: "keys", name: "Keys", environment: rig.busy, mode: GraphHistoryDetailsRecorded}}
				now := rig.ingest.clock.Now()
				rig.details.observe("p1", "busy", seen, now.Add(-time.Hour))
				seen[0].mode = GraphHistoryDetailsSensitive
				rig.details.observe("p1", "busy", seen, now.Add(-time.Minute))
			},
		},
		{
			cause: "busy stopped", busy: "dr", recording: "r", every: "r", quiet: "", refused: "",
			do: func(_ *testing.T, rig *watchHostRig) { rig.ingest.connectionStopped("p1", "busy") },
		},
	}
}

// pass lets the intervals of the feed and of the registry pass: what is told next is told at once.
func (r *watchHostRig) pass(t *testing.T, by time.Duration) {
	t.Helper()
	stepped, stepping := r.ingest.clock.(*ingestFakeClock)
	require.True(t, stepping, "the rig's ingest runs on the clock of the test")
	stepped.move(by)
	stepped.fire()
	// A state comparison can be due after the data nudge. Drain the feed before expiring
	// the registry's interval so the order of the two independent clocks is deterministic.
	synctest.Wait()
	r.clock.advance(by)
}

func TestGraphWatchEachWindowHearsExactlyThePermittedFlags(t *testing.T) {
	for _, row := range deliveryRows() {
		t.Run(row.cause, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) { testGraphWatchDelivery(t, row) })
		})
	}
}

func testGraphWatchDelivery(t *testing.T, row watchDeliveryRow) {
	rig := newWatchHostRig(t)
	// The environments were written to before: only the row about the first commit says otherwise.
	state := rig.ingest.watchFeed().state
	state.mu.Lock()
	state.written[rig.busy], state.written[rig.quiet] = struct{}{}, struct{}{}
	state.mu.Unlock()

	withData := func(connection string) GraphWatchRequest {
		return GraphWatchRequest{
			Changes: &graphquery.WatchChanges{Connections: []graphquery.WatchConnection{{PluginID: "p1", Connection: connection, Types: nil}}, Root: nil},
			State:   &graphquery.WatchState{PluginID: "p1", Connection: connection}, Load: "load-" + connection, Replaces: "", Cursor: "",
		}
	}
	type follower struct {
		window *watchCaller
		token  string
	}
	taken := func(window *watchCaller, request GraphWatchRequest) follower {
		watched, err := window.service.Watch(window.ctx, request)
		require.NoError(t, err)
		return follower{window: window, token: watched.Token}
	}
	followers := map[string]follower{
		"busy":      taken(rig.a, withData("busy")),
		"recording": taken(rig.a, GraphWatchRequest{Changes: nil, State: &graphquery.WatchState{PluginID: "p1", Connection: "busy"}, Load: "load-recording", Replaces: "", Cursor: ""}),
		"every":     taken(rig.a, GraphWatchRequest{Changes: nil, State: &graphquery.WatchState{PluginID: "", Connection: ""}, Load: "load-every", Replaces: "", Cursor: ""}),
		"quiet":     taken(rig.a, withData("quiet")),
		"refused":   taken(rig.b, GraphWatchRequest{Changes: nil, State: &graphquery.WatchState{PluginID: "", Connection: ""}, Load: "load-every", Replaces: "", Cursor: ""}),
	}
	_, err := rig.b.service.Watch(rig.b.ctx, withData("busy"))
	require.Error(t, err, "the window that the policy refuses a connection could not follow it before, and cannot now")
	// Wait for both pumps and the senders without manufacturing a state change that every Settings watch hears.
	synctest.Wait()
	rig.pass(t, 2*graphquery.WatchInterval)
	synctest.Wait()
	for name, each := range followers {
		require.Zero(t, heardCount(each.window, each.token), "%s: nothing changed at registration", name)
	}

	row.do(t, rig)
	synctest.Wait()
	rig.pass(t, graphquery.WatchInterval)
	synctest.Wait()

	for name, expected := range map[string]told{"busy": row.busy, "recording": row.recording, "every": row.every, "quiet": row.quiet, "refused": row.refused} {
		each := followers[name]
		got := heard(each.window, each.token)
		assert.Equal(t, expected.has('d'), got.Data, "%s: data", name)
		assert.Equal(t, expected.has('k'), got.Record, "%s: record", name)
		assert.Equal(t, expected.has('r'), got.Recording, "%s: recording", name)
		delta, readErr := each.window.service.WatchNext(each.window.ctx, each.token, "")
		require.NoError(t, readErr)
		assert.Equal(t, graphquery.StateFlags{Recording: expected.has('r'), Record: expected.has('k')}, delta.State, "%s: flags read by the page", name)
	}
}
