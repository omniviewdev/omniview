package resource

import (
	"encoding/json"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// What the arm tells a window of a reset of a feed, and of what the host records: the hub's word that it changed wakes the reads whose answer holds it, and a reader of the whole of the history is
// told that it did.

// heardOf is the count of what the hub told that an answer of an info that names no connection carries.
func heardOf(t *testing.T, event viewdata.Event) uint64 {
	t.Helper()
	var info GraphQueryInfo
	require.NoError(t, json.Unmarshal([]byte(viewAnswerOf(t, event)), &info))
	return info.Heard
}

// A delta that says reset says that what a feed follows may be stale in ways its first page does not hold (the links that join what it reads): the first page that is read for it is told as a view
// built again even when it says what the readers held, and a first page that is read again for any other reason and says the same tells nothing.
func TestAResetThatLeavesTheFirstPageAsItWasIsToldAsAViewBuiltAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newGraphArmRig(t)
		reader := rig.reader(11)
		opened := rig.open(reader, graphBindingText("changes", map[string]any{"target": rig.podTarget("busy"), "up": 0, "down": 0}))
		up := rig.upstreamOf(reader)
		first := firstTold(reader, opened)
		require.Equal(t, []string{viewdata.KindAnswer}, kindsOf(reader.window.told(opened.ViewID)))

		var delta graphquery.Delta
		delta.Reset = &graphquery.Reset{Cause: graphquery.ResetLinks}
		up.keep(up.token(), delta, nil)
		up.wake()
		synctest.Wait()

		told := reader.window.told(opened.ViewID)
		require.Equal(t, []string{viewdata.KindAnswer, viewdata.KindReset, viewdata.KindAnswer}, kindsOf(told), "the view is built again, and the first page is told in a new generation")
		assert.NotEqual(t, first.ViewGeneration, told[2].ViewGeneration)
		assert.Equal(t, "1", told[2].Sequence)
		assert.Equal(t, "resync", told[1].Reset.Reason)
		assert.Equal(t, viewAnswerOf(t, first), viewAnswerOf(t, told[2]), "the first page says what it said")

		up.mu.Lock()
		up.needFirst = true
		up.mu.Unlock()
		up.wake()
		synctest.Wait()
		assert.Len(t, reader.window.told(opened.ViewID), 3, "a first page that is read again with no reset behind it, and says the same, tells nothing")
	})
}

// What the host's record says of a connection (the questions about older details, how far their removal has gone, a clearing) is in the answer of an info that names the connection, and of a
// coverage that is read with it: the hub's word that it changed wakes both, and no read that holds nothing of it.
func TestWhatTheHostsRecordSaysOfAConnectionWakesItsInfoAndItsCoverageAndNoOtherRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newGraphArmRig(t)
		reader := rig.reader(11)
		connection := map[string]any{"pluginID": "p1", "route": map[string]any{"connection": "busy"}}
		rig.open(reader, graphBindingText("info", connection))
		rig.open(reader, graphBindingText("coverage", map[string]any{"target": connection, "type": "pods"}))
		rig.open(reader, rig.findPods("busy"))
		info, coverage, find := rig.reads(graphquery.OperationInfo), rig.reads(graphquery.OperationCoverage), rig.reads(graphquery.OperationFind)
		require.NotZero(t, info)
		require.NotZero(t, coverage)
		require.NotZero(t, find)

		rig.ingest.watchFeed().upkeep.StateChanged("p1", "busy", graphquery.StateFlags{Recording: false, Record: true})
		rig.settle()

		assert.Equal(t, info+1, rig.reads(graphquery.OperationInfo), "the info of the connection holds its record")
		assert.Equal(t, coverage+1, rig.reads(graphquery.OperationCoverage), "and the coverage is read with it")
		assert.Equal(t, find, rig.reads(graphquery.OperationFind), "a find holds nothing of the record")

		rig.ingest.watchFeed().upkeep.StateChanged("p1", "busy", graphquery.StateFlags{Recording: true, Record: false})
		rig.settle()
		assert.Equal(t, info+2, rig.reads(graphquery.OperationInfo), "what recording says wakes the info as it did")
		assert.Equal(t, find+1, rig.reads(graphquery.OperationFind), "and every read that follows the connection")
	})
}

// An info that names no connection holds neither what a connection records nor its record: it is told, as the Settings pages are, that either changed in any connection the window may read, by an
// answer that carries how many times the hub said so. A reader that is told it need not know which connection or which of the two: it reads what it shows again.
func TestAnInfoThatNamesNoConnectionIsToldWheneverRecordingOrTheRecordOfAConnectionChanges(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newGraphArmRig(t)
		reader := rig.reader(11)
		opened := rig.open(reader, graphBindingText("info", map[string]any{"pluginID": ""}))
		require.Equal(t, []string{viewdata.KindAnswer}, kindsOf(reader.window.told(opened.ViewID)))
		require.Zero(t, heardOf(t, firstTold(reader, opened)))
		upkeep := rig.ingest.watchFeed().upkeep

		upkeep.StateChanged("p1", "quiet", graphquery.StateFlags{Recording: false, Record: true})
		rig.settle()
		told := reader.window.told(opened.ViewID)
		require.Equal(t, []string{viewdata.KindAnswer, viewdata.KindAnswer}, kindsOf(told), "the record of a connection changed, and the reader is told")
		assert.Equal(t, uint64(1), heardOf(t, told[1]))

		upkeep.StateChanged("p1", "busy", graphquery.StateFlags{Recording: true, Record: false})
		rig.settle()
		told = reader.window.told(opened.ViewID)
		require.Equal(t, []string{viewdata.KindAnswer, viewdata.KindAnswer, viewdata.KindAnswer}, kindsOf(told), "what a connection records changed, and the reader is told")
		assert.Equal(t, uint64(2), heardOf(t, told[2]))
	})
}

// The registry checked the connection before it sent the nudge. Losing it while the arm is reading, or just before delivery, must not even move the count in the next answer.
func TestGraphInfoIgnoresAStateNudgeAfterTheWindowLostItsConnection(t *testing.T) {
	for _, at := range []string{"read", "delivery"} {
		t.Run(at, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig := newGraphArmRig(t)
				reader := rig.reader(11)
				rig.askedAboutOlderDetails("quiet", "keys", rig.quiet)
				opened := rig.open(reader, graphBindingText("info", map[string]any{}))
				require.Zero(t, heardOf(t, firstTold(reader, opened)))
				reads := rig.readsOf(graphquery.OperationInfo, "")
				var resume func()
				if at == "read" {
					resume = rig.hold(graphquery.OperationInfo)
				} else {
					gate := &graphBudgetGate{Delivery: rig.delivery, entered: make(chan struct{}), resume: make(chan struct{})}
					rig.arm.delivery = gate
					resume = func() { close(gate.resume) }
				}
				rig.settings.silence("p1", "busy", true)
				rig.ingest.SettingsChanged()
				rig.settleState()
				rig.refuseConnectionTo(reader.owner, "busy")
				resume()
				synctest.Wait()
				require.Greater(t, rig.readsOf(graphquery.OperationInfo, ""), reads, "the nudge reached the arm")
				assert.Equal(t, []string{viewdata.KindAnswer}, kindsOf(reader.window.told(opened.ViewID)), "not even a denial")

				rig.choseToRemoveOlderDetails("quiet", "keys")
				rig.settleState()
				assert.Equal(t, uint64(1), heardOf(t, lastTold(reader, opened)), "only the change of the connection the window still reads")
				assert.Equal(t, 1, rig.slotsHeld(reader.owner))
			})
		})
	}
}

// While a browser page has not pulled, a second nudge can arrive. Withholding the first must not lose the change that the page may still read.
func TestGraphInfoPendingNudgeDoesNotHideTheNextReadableChange(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newGraphArmRig(t)
		reader := rig.reader(11)
		rig.windows.windows[reader.owner] = &watchPage{watchWindow: newWatchWindow(11), client: "page"}
		rig.askedAboutOlderDetails("quiet", "keys", rig.quiet)
		opened := rig.open(reader, graphBindingText("info", map[string]any{}))
		pull := func(cursor string) viewdata.Batch {
			return rig.delivery.Pull(reader.owner, []string{opened.ViewID}, map[string]string{opened.ViewID: cursor})
		}
		first := pull(opened.PullCursor)
		require.Len(t, first.Events, 1)
		cursor := first.Cursors[opened.ViewID]
		require.Empty(t, pull(cursor).Events)

		rig.settings.silence("p1", "busy", true)
		rig.ingest.SettingsChanged()
		rig.settleState()
		rig.refuseConnectionTo(reader.owner, "busy")
		rig.choseToRemoveOlderDetails("quiet", "keys")
		rig.settleState()

		told := pull(cursor).Events
		if len(told) == 0 {
			synctest.Wait()
			told = pull(cursor).Events
		}
		require.Len(t, told, 1)
		assert.Equal(t, uint64(1), heardOf(t, told[0]))
		assert.Equal(t, "2", told[0].Sequence)
		assert.Equal(t, first.Events[0].ViewGeneration, told[0].ViewGeneration)
	})
}

// A question that makes a connection appear in Settings for the first time is itself news.
func TestGraphInfoHearsANewConnectionsFirstRecord(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newGraphArmRig(t)
		reader := rig.reader(11)
		rig.refuseConnectionTo(reader.owner, "busy")
		opened := rig.open(reader, graphBindingText("info", map[string]any{}))
		rig.askedAboutOlderDetails("previous", "keys", "previous-environment")
		rig.settleState()
		assert.Positive(t, heardOf(t, lastTold(reader, opened)))
	})
}

// An info that names a connection holds what changed in the answer itself: it carries no count.
func TestAnInfoThatNamesAConnectionCarriesNoCountOfWhatTheHubTold(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newGraphArmRig(t)
		reader := rig.reader(11)
		opened := rig.open(reader, graphBindingText("info", map[string]any{"pluginID": "p1", "route": map[string]any{"connection": "busy"}}))

		rig.ingest.watchFeed().upkeep.StateChanged("p1", "busy", graphquery.StateFlags{Recording: true, Record: true})
		rig.settle()

		assert.Zero(t, heardOf(t, lastTold(reader, opened)))
	})
}

// The rest of this file is what the arm tells of what the host says, with nothing put in the registry of the hub by hand: the details record, the settings and the history are changed as the host
// changes them, and the state feed of the ingest, the registry, the routing of the nudge to the upstream and the delivery do the rest.

// settleState lets what the host says of the history reach the arm: the feed of the state compares what the host says of its connections when its interval has passed, and the registry of the hub
// tells a watch of what it found when the watch's own interval has. Both clocks are the test's.
func (r *graphArmRig) settleState() {
	r.t.Helper()
	synctest.Wait()
	if clock, fake := r.ingest.clock.(*ingestFakeClock); fake {
		clock.move(graphquery.WatchInterval)
		clock.fire()
	}
	r.settle()
}

// connectionOf is the request of an info, and the target of a coverage, that name a connection of the plugin.
func connectionOf(connection string) map[string]any {
	return map[string]any{"pluginID": "p1", "route": map[string]any{"connection": connection}}
}

// askedAboutOlderDetails makes the host's record say that a connection recorded the details of one of its types and withholds them now: a question about the older details of the type awaits the
// person. It is what the record says of the connection, and what Info says of it too when the connection records the type itself.
func (r *graphArmRig) askedAboutOlderDetails(connection, typ string, environment graphhistory.Environment) {
	r.t.Helper()
	seen := func(mode GraphHistoryDetails) []detailsSeen {
		return []detailsSeen{{typ: typ, name: typ, environment: environment, mode: mode}}
	}
	now := r.ingest.clock.Now()
	r.details.observe("p1", connection, seen(GraphHistoryDetailsRecorded), now.Add(-time.Hour))
	r.details.observe("p1", connection, seen(GraphHistoryDetailsSensitive), now.Add(-time.Minute))
}

// choseToRemoveOlderDetails makes the person choose to remove the older details of a type of a connection, as the window that was shown the question does.
func (r *graphArmRig) choseToRemoveOlderDetails(connection, typ string) {
	r.t.Helper()
	require.NoError(r.t, decideAs(r.details, "p1", connection, []string{typ}, detailsRemove, r.ingest.clock.Now()))
}

// removalWent makes the removal of older details take a step that removed some, and finish when done says so.
func (r *graphArmRig) removalWent(removed int, done bool) {
	r.t.Helper()
	pass, found := r.details.nextRemoval(nil)
	require.True(r.t, found, "a removal is under way")
	require.True(r.t, stepWith(r.details, pass, removed, done, r.ingest.clock.Now()))
}

// A reset that the hub tells a feed says that what the feed follows may be stale in ways its first page does not hold, and the first page that is read after it often says what the reader held. It
// is told all the same, as a view built again: a reset, and the first page as the first event of a new generation. The first page is told a second time because a generation opens with an answer, and
// a reader that is told one opens with a status holds nothing of what it had.
func TestAResetFromTheHubThatLeavesTheFirstPageAsItWasIsToldAsAViewBuiltAgain(t *testing.T) {
	causes := map[string]func(*graphArmRig){
		"the clearing of a history": func(rig *graphArmRig) { rig.ingest.environmentCleared(rig.busy) },
		"the expiry of old history": func(rig *graphArmRig) { rig.ingest.historyMoved() },
	}
	feeds := map[string]func(*graphArmRig) string{
		"changes": func(rig *graphArmRig) string {
			return graphBindingText("changes", map[string]any{"target": rig.podTarget("busy"), "up": 0, "down": 0})
		},
		"history": func(rig *graphArmRig) string {
			return graphBindingText("history", map[string]any{"target": rig.podTarget("busy")})
		},
	}
	for feed, binding := range feeds {
		for cause, reset := range causes {
			t.Run(feed+" after "+cause, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					rig := newGraphArmRig(t)
					reader := rig.reader(11)
					opened := rig.open(reader, binding(rig))
					require.Equal(t, []string{viewdata.KindAnswer}, kindsOf(reader.window.told(opened.ViewID)))
					reads := rig.reads(operationWatchNext)

					reset(rig)
					rig.settle()

					assert.Greater(t, rig.reads(operationWatchNext), reads, "the watch of the hub was read, and said reset")
					told := reader.window.told(opened.ViewID)
					require.Equal(t, []string{viewdata.KindAnswer, viewdata.KindReset, viewdata.KindAnswer}, kindsOf(told), "the view is built again, though the first page says what it said")
					assert.Equal(t, "resync", told[1].Reset.Reason)
					assert.NotEqual(t, told[0].ViewGeneration, told[2].ViewGeneration)
					assert.Equal(t, "1", told[2].Sequence)
					assert.Equal(t, viewAnswerOf(t, told[0]), viewAnswerOf(t, told[2]))
				})
			})
		}
	}
}

// A reset is owed until a first page has been told for it: a first page that could not be read does not clear it, and the one that is read when the reader asks again is told as a view built again,
// though it says what the reader held.
func TestAResetThatIsOwedIsToldWhenTheFirstPageIsReadAfterAReadThatFailed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newGraphArmRig(t)
		reader := rig.reader(11)
		opened := rig.open(reader, graphBindingText("changes", map[string]any{"target": rig.podTarget("busy"), "up": 0, "down": 0}))

		rig.mu.Lock()
		rig.invalid = resourcev2.NewError("RESET_REQUIRED", "The authority of the route changed.")
		rig.mu.Unlock()
		rig.ingest.environmentCleared(rig.busy)
		rig.settle()
		failed := lastTold(reader, opened)
		require.Equal(t, viewdata.PhaseFailed, failed.State.Phase, "the first page could not be read")
		assert.NotContains(t, kindsOf(reader.window.told(opened.ViewID)), viewdata.KindReset, "and the reader is told nothing of the reset yet")

		rig.mu.Lock()
		rig.invalid = nil
		rig.mu.Unlock()
		require.NoError(t, rig.arm.Refresh(reader.ctx, opened.ViewID))
		synctest.Wait()

		told := reader.window.told(opened.ViewID)
		require.GreaterOrEqual(t, len(told), 3)
		tail := told[len(told)-2:]
		assert.Equal(t, []string{viewdata.KindReset, viewdata.KindAnswer}, kindsOf(tail), "the reset is told when the first page is")
		assert.NotEqual(t, told[0].ViewGeneration, tail[1].ViewGeneration)
		assert.Equal(t, "1", tail[1].Sequence)
		assert.Equal(t, viewdata.PhaseReady, tail[1].State.Phase)
		assert.Equal(t, viewAnswerOf(t, told[0]), viewAnswerOf(t, tail[1]))
	})
}

// What the host's record says of a connection is told to the watches that follow it by the feed of the state, and the arm reads again what holds it: the info of the connection and its coverage, and
// no read that follows the connection and holds nothing of it, and no other connection's. The record of a type that the connection does not record itself (a question about the older details of
// what it recorded before) is the record alone: what Info says of the connection does not move with it.
func TestTheRecordOfAConnectionWakesItsInfoAndItsCoverageAndNoOtherReadThroughTheFeedOfTheState(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newGraphArmRig(t)
		reader := rig.reader(11)
		rig.open(reader, graphBindingText("info", connectionOf("busy")))
		rig.open(reader, graphBindingText("coverage", map[string]any{"target": connectionOf("busy"), "type": "pods"}))
		rig.open(reader, rig.findPods("busy"))
		rig.open(reader, graphBindingText("info", connectionOf("quiet")))
		info, coverage, find, other := rig.readsOf(graphquery.OperationInfo, "busy"), rig.readsOf(graphquery.OperationCoverage, "busy"), rig.readsOf(graphquery.OperationFind, "busy"),
			rig.readsOf(graphquery.OperationInfo, "quiet")
		require.NotZero(t, info)
		require.NotZero(t, coverage)
		require.NotZero(t, find)
		require.NotZero(t, other)

		rig.askedAboutOlderDetails("busy", "keys", rig.busy)
		rig.settleState()

		assert.Greater(t, rig.readsOf(graphquery.OperationInfo, "busy"), info, "the info of the connection holds its record")
		assert.Greater(t, rig.readsOf(graphquery.OperationCoverage, "busy"), coverage, "and its coverage is read with it")
		assert.Equal(t, find, rig.readsOf(graphquery.OperationFind, "busy"), "a find holds nothing of it")
		assert.Equal(t, other, rig.readsOf(graphquery.OperationInfo, "quiet"), "and the info of another connection nothing of this one's")
	})
}

// What a connection records is what Info says of it. The person's choice to record no more of one, and to record it again, is told to the watches that follow it by the feed of the state: the info of
// the connection says that its history is off and then that it is not, its coverage is read again, and what another connection says is not.
func TestAConnectionWhoseRecordingChangesWakesItsInfoAndItsCoverageAndNoOtherConnectionsThroughTheFeedOfTheState(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newGraphArmRig(t)
		reader := rig.reader(11)
		opened := rig.open(reader, graphBindingText("info", connectionOf("busy")))
		rig.open(reader, graphBindingText("coverage", map[string]any{"target": connectionOf("busy"), "type": "pods"}))
		rig.open(reader, graphBindingText("info", connectionOf("quiet")))
		infoOf := func(event viewdata.Event) GraphQueryInfo {
			var info GraphQueryInfo
			require.NoError(t, json.Unmarshal([]byte(viewAnswerOf(t, event)), &info))
			return info
		}
		first := infoOf(firstTold(reader, opened))
		require.True(t, first.Available)
		require.NotNil(t, first.Recording)
		info, coverage, other := rig.readsOf(graphquery.OperationInfo, "busy"), rig.readsOf(graphquery.OperationCoverage, "busy"), rig.readsOf(graphquery.OperationInfo, "quiet")

		rig.settings.silence("p1", "busy", true)
		rig.ingest.SettingsChanged()
		rig.settleState()

		assert.Greater(t, rig.readsOf(graphquery.OperationInfo, "busy"), info, "the info of the connection is read again")
		assert.Greater(t, rig.readsOf(graphquery.OperationCoverage, "busy"), coverage, "and so is its coverage")
		assert.Equal(t, other, rig.readsOf(graphquery.OperationInfo, "quiet"), "the info of another connection is not")
		told := reader.window.told(opened.ViewID)
		require.Greater(t, len(told), 1, "and its reader is told what it says now")
		off := infoOf(told[len(told)-1])
		assert.False(t, off.Available, "the history of the connection is off")
		assert.Equal(t, graphquery.ReasonOff, off.Reason)

		info, toldBefore := rig.readsOf(graphquery.OperationInfo, "busy"), len(told)
		rig.settings.silence("p1", "busy", false)
		rig.ingest.SettingsChanged()
		rig.settleState()

		assert.Greater(t, rig.readsOf(graphquery.OperationInfo, "busy"), info, "the info of the connection is read again when it is recorded again")
		assert.Equal(t, other, rig.readsOf(graphquery.OperationInfo, "quiet"), "and the info of another connection is not")
		told = reader.window.told(opened.ViewID)
		require.Greater(t, len(told), toldBefore, "and its reader is told what it says now")
		assert.True(t, infoOf(told[len(told)-1]).Available, "the history of the connection is on")
	})
}

// The Settings views bind one info that names no connection, which holds neither what a connection records nor the host's record of it, and carries how many times the hub told the window that either
// changed. The window is told another answer, and stays live, for each of the things that a person does there: records a connection or stops, is asked about older details, chooses to remove them, and
// sees the removal go on and end. The older details are those of a type that the connection records itself (what Info says of the connection moves with them, and the record), and of a type that it
// recorded before and records no more (the record alone moves): the window is told of both.
func TestTheInfoOfEveryHistoryIsToldWhenAConnectionRecordsAndWhenItsOlderDetailsAreAskedAboutRemovedAndTheRemovalGoesOn(t *testing.T) {
	for name, typ := range map[string]string{"a type that the connection records": "pods", "a type that the connection no longer records": "keys"} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig := newGraphArmRig(t)
				reader := rig.reader(11)
				opened := rig.open(reader, graphBindingText("info", map[string]any{"pluginID": ""}))
				require.Equal(t, []string{viewdata.KindAnswer}, kindsOf(reader.window.told(opened.ViewID)))
				require.Equal(t, viewdata.FreshnessLive, lastTold(reader, opened).State.Freshness)
				heard := heardOf(t, lastTold(reader, opened))

				steps := []struct {
					name string
					do   func()
				}{
					{"a connection is no more recorded", func() {
						rig.settings.silence("p1", "busy", true)
						rig.ingest.SettingsChanged()
					}},
					{"a question about older details is asked", func() { rig.askedAboutOlderDetails("quiet", typ, rig.quiet) }},
					{"the person chooses to remove them", func() { rig.choseToRemoveOlderDetails("quiet", typ) }},
					{"the removal goes on", func() { rig.removalWent(3, false) }},
					{"the removal ends", func() { rig.removalWent(2, true) }},
				}
				for _, step := range steps {
					told := len(reader.window.told(opened.ViewID))
					step.do()
					rig.settleState()
					now := reader.window.told(opened.ViewID)
					require.Greater(t, len(now), told, step.name+": the reader is told another answer")
					last := now[len(now)-1]
					assert.Equal(t, viewdata.KindAnswer, last.Kind, step.name)
					assert.Greater(t, heardOf(t, last), heard, step.name+": and it says that the hub told the window of a change")
					assert.Equal(t, viewdata.FreshnessLive, last.State.Freshness, step.name+": the window stays live")
					heard = heardOf(t, last)
				}
			})
		})
	}
}

// The info of a connection carries what the host's record says of the older details of the types it records, so that the answer itself moves with each step of a removal: the reader is told the
// question, the choice, how far the removal has gone, and its end, and needs no count.
func TestTheInfoOfAConnectionIsToldHowFarTheRemovalOfItsOlderDetailsHasGone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newGraphArmRig(t)
		reader := rig.reader(11)
		opened := rig.open(reader, graphBindingText("info", connectionOf("busy")))
		olderOf := func() *GraphHistoryOlderDetails {
			var info GraphQueryInfo
			require.NoError(t, json.Unmarshal([]byte(viewAnswerOf(t, lastTold(reader, opened))), &info))
			require.NotNil(t, info.Recording)
			for _, recorded := range info.Recording.Types {
				if recorded.Type == "pods" {
					return recorded.OlderDetails
				}
			}
			return nil
		}
		require.Nil(t, olderOf(), "nothing is asked about the type yet")

		rig.askedAboutOlderDetails("busy", "pods", rig.busy)
		rig.settleState()
		require.NotNil(t, olderOf())
		assert.Equal(t, GraphHistoryOlderDetailsAwaiting, olderOf().State, "the question awaits the person")

		rig.choseToRemoveOlderDetails("busy", "pods")
		rig.settleState()
		assert.Equal(t, GraphHistoryOlderDetailsRemoving, olderOf().State, "the person chose to remove them")

		rig.removalWent(3, false)
		rig.settleState()
		assert.Equal(t, GraphHistoryOlderDetailsRemoving, olderOf().State)
		assert.Equal(t, 3, olderOf().Removed, "the removal has gone as far as three versions")

		rig.removalWent(2, true)
		rig.settleState()
		assert.Equal(t, GraphHistoryOlderDetailsRemoved, olderOf().State, "the removal ended")
		assert.Equal(t, 5, olderOf().Removed)
		assert.Equal(t, viewdata.FreshnessLive, lastTold(reader, opened).State.Freshness)
		assert.Equal(t, 1, rig.slotsHeld(reader.owner))
	})
}

// What the hub tells a window of the history is of the connections that the window may read: the info of every history that two windows follow is read through an upstream of each, and what
// changes in a connection that one of them may not read is counted for the other alone. A window that is told nothing of it holds the slot of its one view, as the other does.
func TestTheInfoOfEveryHistoryIsOneUpstreamForEachWindowAndCountsOnlyWhatItsWindowMayRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newGraphArmRig(t)
		wide, narrow := rig.reader(11), rig.reader(12)
		rig.refuseConnectionTo(narrow.owner, "busy")
		binding := graphBindingText("info", map[string]any{"pluginID": ""})
		fromWide, fromNarrow := rig.open(wide, binding), rig.open(narrow, binding)
		require.Len(t, rig.upstreamsOf(wide), 1)
		require.Len(t, rig.upstreamsOf(narrow), 1)
		require.NotSame(t, rig.upstreamOf(wide), rig.upstreamOf(narrow), "no upstream is shared by two windows")

		rig.settings.silence("p1", "busy", true)
		rig.ingest.SettingsChanged()
		rig.settleState()
		heardByWide := heardOf(t, lastTold(wide, fromWide))
		assert.NotZero(t, heardByWide, "the window that may read the connection is told that it changed")
		assert.Len(t, narrow.window.told(fromNarrow.ViewID), 1, "the window that may not is told nothing of it")

		rig.askedAboutOlderDetails("quiet", "keys", rig.quiet)
		rig.settleState()
		assert.Greater(t, heardOf(t, lastTold(wide, fromWide)), heardByWide, "a connection that both may read is told to both")
		require.Greater(t, len(narrow.window.told(fromNarrow.ViewID)), 1)
		assert.Less(t, heardOf(t, lastTold(narrow, fromNarrow)), heardOf(t, lastTold(wide, fromWide)), "and each is counted what its own window was told")
		assert.Equal(t, 1, rig.slotsHeld(wide.owner))
		assert.Equal(t, 1, rig.slotsHeld(narrow.owner))
	})
}

func availableOf(t *testing.T, event viewdata.Event) bool {
	t.Helper()
	var info GraphQueryInfo
	require.NoError(t, json.Unmarshal([]byte(viewAnswerOf(t, event)), &info))
	return info.Available
}

// A history that fails is a fact about no connection: with none connected nothing differs between two states of one, and the ingest holds none that is connected afterwards, so what is not told as it fails is never told.
func TestAHistoryThatFailsWithNoConnectionIsToldToAViewOfEveryHistory(t *testing.T) {
	for _, later := range []string{"the open view", "a connection and a view that come later"} {
		t.Run(later, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				host := newHostWindowRealm()
				rig := newGraphArmRigOver(t, &host)
				rig.ingest.connectionStopped("p1", "busy")
				rig.ingest.connectionStopped("p1", "quiet")
				synctest.Wait()
				reader := rig.hostReader(host)
				binding := graphBindingText("info", map[string]any{"pluginID": ""})
				opened := rig.open(reader, binding)
				require.True(t, availableOf(t, lastTold(reader, opened)))

				rig.historyFails()
				rig.settleState()
				if later == "the open view" {
					assert.False(t, availableOf(t, lastTold(reader, opened)))
					return
				}

				rig.ingest.connectionReady("p1", "busy")
				rig.settleState()
				second := rig.open(reader, binding)
				rig.settleState()
				assert.False(t, availableOf(t, lastTold(reader, second)), "a view opened beside the first is not given the answer from before")
				assert.False(t, availableOf(t, lastTold(reader, opened)))
			})
		})
	}
}
