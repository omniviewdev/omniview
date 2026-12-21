package resource

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// idleMix is a window of 250 views, which leaves room under the cap of 256 for a window: 12 reads is under the 16 distinct read bindings that a window may hold for a plugin.
var idleMix = armsMix{resources: 60, objects: 59, graphs: 59, schemas: 60, reads: 12}

// settled opens the views of every reader and lets everything that they owe be told.
func (r *armsRig) settled(t *testing.T, readers []*armsReader, mix armsMix) {
	t.Helper()
	bindings := r.bindings(mix)
	want := 0
	for _, reader := range readers {
		r.open(reader, bindings)
		want += len(reader.views)
	}
	synctest.Wait()
	require.Equal(t, want, r.toldViews(), "every view was told something")
}

func TestNoArmSetsATimerForShownBindingsThatNothingChanges(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newArmsRig(t)
		var readers []*armsReader
		for range armsRealmWindows {
			readers = append(readers, r.window())
		}
		r.settled(t, readers, idleMix)
		views := 0
		for _, reader := range readers {
			views += len(reader.views)
		}
		require.Equal(t, 1000, views)
		// The graph hub of the rig has no history, so a graph binding answers `unavailable`; every other binding is ready. None is still waiting for its first answer.
		phases := r.phasesOf()
		assert.Equal(t, map[string]int{"ready": 1000 - 4*idleMix.graphs, "unavailable": 4 * idleMix.graphs}, phases)

		armed := r.armed.Load()
		time.Sleep(time.Hour)
		synctest.Wait()
		assert.Zero(t, r.armed.Load()-armed, "1,000 bindings of every arm set no timer in an hour of nothing")
		assert.Zero(t, r.timers(), "and the delivery holds none")
	})
}

// A count of zero timers is only worth something if the counter sees each arm: a hidden panel is the one case in which every arm sets a timer.
func TestEveryArmSetsOneTimerForAHiddenPanel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newArmsRig(t)
		reader := r.window()
		r.settled(t, []*armsReader{reader}, armsMix{resources: 1, objects: 1, graphs: 1, schemas: 1, reads: 1})
		require.Len(t, reader.views, 5)

		armed := r.armed.Load()
		for _, view := range reader.views {
			require.NoError(t, view.arm.Visible(reader.ctx, view.id, false))
		}
		assert.EqualValues(t, 5, r.armed.Load()-armed, "each of the five views set the timer of its pause, and no other timer was set")
		for _, view := range reader.views {
			require.NoError(t, view.arm.Visible(reader.ctx, view.id, true))
		}
		time.Sleep(time.Hour)
		synctest.Wait()
		for _, view := range reader.views {
			assert.NoError(t, view.arm.Sync(reader.ctx, view.id), "a panel that is shown again within the pause keeps its view")
		}
	})
}
