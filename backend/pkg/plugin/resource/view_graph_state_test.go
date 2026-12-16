package resource

import (
	"encoding/json"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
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
		up.keep(delta, nil)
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
