package resource

import (
	"strconv"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
)

// A page's read is told it is followed (live) only when the history records everything it depends on, for the scope it asks. Otherwise it is a snapshot, stale, and holds the watch of the
// state of its connection alone: it takes no live interest, and it learns when recording changes, in both directions. A window's own binding is not held to this.

func countBinding(connection string, types ...string) string {
	return graphBindingText("find", map[string]any{"target": map[string]any{"pluginID": "p1", "route": map[string]any{"connection": connection}}, "count": map[string]any{"types": types}})
}

func freshnessOf(r *graphReader, opened viewdata.Opened) viewdata.Freshness {
	return lastTold(r, opened).State.Freshness
}

// A find of a recorded type is live, and a pod that appears changes the answer it tells.
func TestAPageFindOfARecordedTypeIsLiveAndToldWhatChanges(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newGraphArmRig(t)
		reader := rig.reader(11)
		opened := rig.open(reader, asPage(rig.findPods("busy"), "p1"))
		require.Equal(t, viewdata.FreshnessLive, freshnessOf(reader, opened))
		assert.NotContains(t, viewAnswerOf(t, lastTold(reader, opened)), "pod-busy-2")

		rig.addPod("busy", rig.busy, "pod-busy-2")
		rig.settle()
		assert.Contains(t, viewAnswerOf(t, lastTold(reader, opened)), "pod-busy-2", "the answer changed")
		assert.Equal(t, viewdata.FreshnessLive, freshnessOf(reader, opened))
	})
}

// A count of a recorded type is live. A count that names a type nothing records is a snapshot: stale, with the watch of the state alone, whatever the window would be told of the same binding.
func TestAPageCountIsLiveOnlyForRecordedTypesAndTheWindowsOwnIsNotHeldToIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newGraphArmRig(t)
		page, window := rig.reader(11), rig.reader(12)
		recorded := rig.open(page, asPage(countBinding("busy", "pods"), "p1"))
		assert.Equal(t, viewdata.FreshnessLive, freshnessOf(page, recorded))

		other := rig.reader(13)
		unrecorded := rig.open(other, asPage(countBinding("busy", "pods", "ghosts"), "p1"))
		assert.Equal(t, viewdata.PhaseReady, lastTold(other, unrecorded).State.Phase, "it is read")
		assert.Equal(t, viewdata.FreshnessStale, freshnessOf(other, unrecorded), "and is a snapshot")
		assert.NotEmpty(t, rig.upstreamOf(other).token(), "the watch of the state is held, so that it learns when recording changes")

		control := rig.open(window, countBinding("busy", "pods", "ghosts"))
		assert.Equal(t, viewdata.FreshnessLive, freshnessOf(window, control), "the window's own binding is as it was")
	})
}

// A count of 32 types or more cannot be shown recorded: it is a snapshot.
func TestAPageCountOfManyTypesIsASnapshot(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newGraphArmRig(t)
		reader := rig.reader(11)
		types := make([]string, graphquery.MaxCountTypes)
		for i := range types {
			types[i] = "pods"
			if i > 0 {
				types[i] = "type" + strconv.Itoa(i)
			}
		}
		opened, err := rig.openOnly(reader, asPage(countBinding("busy", types...), "p1"))
		if err != nil {
			t.Skipf("the hub refuses a count of that many types before any watch: %v", err)
		}
		require.NoError(t, rig.arm.Sync(reader.ctx, opened.ViewID))
		synctest.Wait()
		assert.Equal(t, viewdata.FreshnessStale, freshnessOf(reader, opened))
	})
}

// What is recorded can be lost and found again, and the binding says so in both directions.
func TestAPageFollowsWhatRecordingSaysInBothDirections(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newGraphArmRig(t)
		reader := rig.reader(11)
		opened := rig.open(reader, asPage(rig.findPods("busy"), "p1"))
		require.Equal(t, viewdata.FreshnessLive, freshnessOf(reader, opened))

		rig.settings.silence("p1", "busy", true)
		rig.ingest.SettingsChanged()
		rig.settleState()
		assert.Equal(t, viewdata.FreshnessStale, freshnessOf(reader, opened), "a recording that was lost leaves no binding live")

		rig.settings.silence("p1", "busy", false)
		rig.ingest.SettingsChanged()
		rig.settleState()
		assert.Equal(t, viewdata.FreshnessLive, freshnessOf(reader, opened), "and one that begins again makes it live after its read")
	})
}

// A neighbourhood whose connection records every type is live and is told what changes around it.
func TestAPageNeighbourhoodOfARecordedConnectionIsLive(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newGraphArmRig(t)
		reader := rig.reader(11)
		binding := graphBindingText("neighbourhood", map[string]any{"target": rig.podTarget("busy"), "up": 1, "down": 1})
		opened := rig.open(reader, asPage(binding, "p1"))
		assert.Equal(t, viewdata.FreshnessLive, freshnessOf(reader, opened))
		assert.Equal(t, 1, rig.reads(graphquery.OperationNeighbourhood), "one read: the watch is not taken again with more")
	})
}
