package resource

import (
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
)

// A plugin page's graph binding is a snapshot: it is never followed. It holds no watch (no changes watch, no live interest, no tick entry), is told that it is not followed, is not woken by a
// change, and is read again when a reader asks (`refresh`). The window's own binding of the same read is followed and woken as before.

func countBinding(connection string, types ...string) string {
	return graphBindingText("find", map[string]any{"target": map[string]any{"pluginID": "p1", "route": map[string]any{"connection": connection}}, "count": map[string]any{"types": types}})
}

func coverageBinding(connection string) string {
	return graphBindingText("coverage", map[string]any{"target": map[string]any{"pluginID": "p1", "route": map[string]any{"connection": connection}}, "type": "pods"})
}

func infoBinding(connection string) string {
	return graphBindingText("info", map[string]any{"pluginID": "p1", "route": map[string]any{"connection": connection}})
}

func TestEveryReadOfAPageIsASnapshotThatTakesNoWatchAndIsReadAgainOnRefresh(t *testing.T) {
	reads := map[string]struct {
		binding   func(*graphArmRig) string
		operation string
	}{
		"find":          {func(r *graphArmRig) string { return r.findPods("busy") }, graphquery.OperationFind},
		"count":         {func(*graphArmRig) string { return countBinding("busy", "pods") }, graphquery.OperationFind},
		"coverage":      {func(*graphArmRig) string { return coverageBinding("busy") }, graphquery.OperationCoverage},
		"info":          {func(*graphArmRig) string { return infoBinding("busy") }, graphquery.OperationInfo},
		"neighbourhood": {func(r *graphArmRig) string { return r.podNeighbourhood("busy", "", "") }, graphquery.OperationNeighbourhood},
	}
	for name, read := range reads {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig := newGraphArmRig(t)
				reader := rig.reader(11)
				opened := rig.open(reader, asPage(read.binding(rig), "p1"))
				assert.Equal(t, viewdata.FreshnessStale, lastTold(reader, opened).State.Freshness, "it is not followed")
				assert.Empty(t, rig.upstreamOf(reader).token(), "and holds no watch")
				assert.Zero(t, rig.reads(graphquery.OperationWatch), "the hub is not asked for a watch")

				before, told := rig.reads(read.operation), len(reader.window.told(opened.ViewID))
				rig.addPod("busy", rig.busy, "pod-busy-2")
				rig.settle()
				assert.Equal(t, before, rig.reads(read.operation), "a change wakes nothing")
				assert.Len(t, reader.window.told(opened.ViewID), told, "and tells nothing")

				require.NoError(t, rig.arm.Refresh(reader.ctx, opened.ViewID))
				synctest.Wait()
				assert.Greater(t, rig.reads(read.operation), before, "a refresh reads it again")
				assert.Zero(t, rig.reads(graphquery.OperationWatch), "still no watch")
			})
		})
	}
}

// A find that a refresh reads again tells the answer that holds the new pod.
func TestARefreshOfAPageFindTellsTheNewAnswer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newGraphArmRig(t)
		reader := rig.reader(11)
		opened := rig.open(reader, asPage(rig.findPods("busy"), "p1"))
		assert.NotContains(t, viewAnswerOf(t, lastTold(reader, opened)), "pod-busy-2")
		rig.addPod("busy", rig.busy, "pod-busy-2")
		rig.settle()
		assert.NotContains(t, viewAnswerOf(t, lastTold(reader, opened)), "pod-busy-2")
		require.NoError(t, rig.arm.Refresh(reader.ctx, opened.ViewID))
		synctest.Wait()
		assert.Contains(t, viewAnswerOf(t, lastTold(reader, opened)), "pod-busy-2")
	})
}

// Opening many page bindings asks the hub for no watch; the window's own binding of the same read does, is live, and is woken.
func TestOpeningPageBindingsTakesNoWatchAndTheWindowsOwnBindingIsStillFollowed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newGraphArmRig(t)
		page, window := rig.reader(11), rig.reader(12)
		for _, connection := range []string{"busy", "quiet", "busy", "quiet"} {
			rig.open(page, asPage(countBinding(connection, "pods"), "p1"))
			rig.open(page, asPage(rig.findPods(connection), "p1"))
		}
		assert.Zero(t, rig.reads(graphquery.OperationWatch), "no watch was asked of the hub for any page binding")

		opened := rig.open(window, rig.findPods("busy"))
		assert.Equal(t, viewdata.FreshnessLive, lastTold(window, opened).State.Freshness)
		assert.Positive(t, rig.reads(graphquery.OperationWatch))
		reads := rig.reads(graphquery.OperationFind)
		rig.addPod("busy", rig.busy, "pod-busy-2")
		rig.settle()
		assert.Greater(t, rig.reads(graphquery.OperationFind), reads, "the window's own binding is woken")
		assert.Contains(t, viewAnswerOf(t, lastTold(window, opened)), "pod-busy-2")
	})
}
