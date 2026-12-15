package resource

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
)

// WHAT THE WINDOWS WERE TOLD, BEFORE AND AFTER THE CUTOVER. The history signal's event was replaced by `resource/graph-watch/changed`, and what the host tells a window of a
// change had to stay what it was or shrink: a window is told no more than it was.
//
// The table below is what the old signal delivered, read from the code before it was removed (graph_history_signals.go at 58a0c427a: `changedBy`, `marksOf`, `markLocked`,
// `compareLocked`, `historyMoved`, `infoChanged` and `subscribe`): for each cause, which flags each kind of interest was told. An interest was in one connection with its data (it was told
// data, recording and record of that connection), in one connection without it (recording and record), or in every connection (recording and record, of every one, whatever the policy of
// the host said of the connection: an interest with no target was admitted for no connection). Data was told only to an interest in the data of a connection whose own sources observed the
// population; recording and record were told for the connection the interest named, and for no other. The old event reached every window and every plugin's code in it; the new nudge
// reaches the window that holds the watch (a page of a browser is told by an event with no flag at all, see TestGraphWatchTheNudgeIsToldToTheWindowThatHoldsTheWatch...).
//
// The test replays each cause against windows that follow in each of these ways, through the service, the feed, the registry and the nudge, and asserts that no window is told a flag that
// the old signal did not tell it, and that it is told the same where the new path is exact.

// told says which flags an interest was told: d is data, r is recording and k is the record.
type told string

func (t told) has(flag rune) bool { return strings.ContainsRune(string(t), flag) }

// deliveryRow is one cause and what the old signal told to each kind of interest.
type deliveryRow struct {
	cause string
	// busy is an interest in the data and the state of the connection busy; recording one in the state of busy alone; every one in the state of every connection; quiet one in the data and
	// the state of quiet, which is another environment; refused is every connection's state, taken by the window that the policy of the host refuses the connection busy.
	busy, recording, every, quiet, refused told
	do                                     func(t *testing.T, rig *watchHostRig)
}

func deliveryRows() []deliveryRow {
	return []deliveryRow{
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
			cause: "the first commit of busy's environment", busy: "dr", recording: "r", every: "r", quiet: "", refused: "r",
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
			cause: "a question about older details of busy", busy: "k", recording: "k", every: "k", quiet: "", refused: "k",
			do: func(_ *testing.T, rig *watchHostRig) {
				seen := []detailsSeen{{typ: "keys", name: "Keys", environment: rig.busy, mode: GraphHistoryDetailsRecorded}}
				now := rig.ingest.clock.Now()
				rig.details.observe("p1", "busy", seen, now.Add(-time.Hour))
				seen[0].mode = GraphHistoryDetailsSensitive
				rig.details.observe("p1", "busy", seen, now.Add(-time.Minute))
			},
		},
		{
			cause: "busy stopped", busy: "dr", recording: "r", every: "r", quiet: "", refused: "r",
			do: func(_ *testing.T, rig *watchHostRig) { rig.ingest.connectionStopped("p1", "busy") },
		},
	}
}

// settle returns when the feed and the registry have handled everything that was marked before, as [stateRig.flush] does.
func (r *watchHostRig) settle(t *testing.T) {
	t.Helper()
	feed := r.ingest.watchFeed()
	for range 2 {
		turns := feed.state.turns.Load()
		feed.state.wakeUp()
		require.Eventually(t, func() bool { return feed.state.turns.Load() > turns }, 10*time.Second, time.Millisecond)
	}
	r.flushes++
	name := "flush-" + string(rune('a'+r.flushes))
	watched, err := r.a.service.Watch(r.a.ctx, GraphWatchRequest{Changes: nil, State: &graphquery.WatchState{PluginID: "p1", Connection: name}, Load: name, Replaces: "", Cursor: ""})
	require.NoError(t, err)
	feed.upkeep.StateChanged("p1", name, graphquery.StateFlags{Recording: true, Record: false})
	require.Eventually(t, func() bool {
		for _, nudge := range r.a.window.nudges() {
			if nudge.Token == watched.Token {
				return true
			}
		}
		return false
	}, 10*time.Second, time.Millisecond)
}

// pass lets the intervals of the feed and of the registry pass: what is told next is told at once.
func (r *watchHostRig) pass(t *testing.T, by time.Duration) {
	t.Helper()
	stepped, stepping := r.ingest.clock.(*ingestFakeClock)
	require.True(t, stepping, "the rig's ingest runs on the clock of the test")
	stepped.move(by)
	stepped.fire()
	r.clock.advance(by)
}

// heardSince puts together what a window was told through a watch after it had been told n things.
func heardSince(window *watchCaller, token string, n int) graphquery.Nudge {
	var got graphquery.Nudge
	for _, nudge := range window.window.nudges()[n:] {
		if nudge.Token == token {
			got.Data, got.Recording, got.Record = got.Data || nudge.Data, got.Recording || nudge.Recording, got.Record || nudge.Record
		}
	}
	return got
}

func TestGraphWatchNoWindowIsToldMoreThanTheOldSignalToldIt(t *testing.T) {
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
	rig.settle(t)

	for _, row := range deliveryRows() {
		t.Run(row.cause, func(t *testing.T) {
			// Every interval of the feed and of the registry has passed: what is told now is what the cause says, and the first nudge of a watch goes at once.
			rig.pass(t, 2*graphquery.WatchInterval)
			before := make(map[string]int, len(followers))
			for name, each := range followers {
				before[name] = len(each.window.window.nudges())
			}

			row.do(t, rig)
			rig.settle(t)
			rig.pass(t, graphquery.WatchInterval)
			rig.settle(t)

			for name, expected := range map[string]told{"busy": row.busy, "recording": row.recording, "every": row.every, "quiet": row.quiet, "refused": row.refused} {
				each := followers[name]
				got := heardSince(each.window, each.token, before[name])
				assert.False(t, got.Data && !expected.has('d'), "%s: told data that the old signal did not tell it", name)
				assert.False(t, got.Record && !expected.has('k'), "%s: told the record that the old signal did not tell it", name)
				assert.Equal(t, expected.has('d'), got.Data, "%s: data", name)
				assert.Equal(t, expected.has('k'), got.Record, "%s: record", name)
				if name != "every" && name != "refused" {
					// The windows that follow every connection are told what the settle says of its own connection as well: their recording is not what the cause said.
					assert.False(t, got.Recording && !expected.has('r'), "%s: told recording that the old signal did not tell it", name)
					assert.Equal(t, expected.has('r'), got.Recording, "%s: recording", name)
				}
			}
		})
	}
}
