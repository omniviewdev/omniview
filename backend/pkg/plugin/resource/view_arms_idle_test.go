package resource

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
)

// settled opens the views of every reader and moves the virtual clock through the host's own delivery until every view has been told the phase that it settles in. The delivery
// is the host's, with its batch interval, so it tells through timers that the rig counts: a rig that told at once would never set one, and could not show that a quiet host sets none.
func (r *armsRig) settled(t *testing.T, readers []*armsReader, mix armsMix) {
	t.Helper()
	bindings := r.bindings(mix)
	for _, reader := range readers {
		r.open(reader, bindings)
	}
	synctest.Wait()
	for range 100 {
		if r.allSettled(readers) {
			break
		}
		time.Sleep(viewdata.BatchInterval)
		synctest.Wait()
	}
	require.True(t, r.allSettled(readers), "every view was told the phase it settles in")
}

func TestNoArmSetsATimerForShownBindingsThatNothingChanges(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newArmsRig(t)
		var readers []*armsReader
		for range armsRealmWindows {
			readers = append(readers, r.window())
		}
		opening := r.armed.Load()
		r.settled(t, readers, idleWindowMix())
		// Of so many views some are told in a later batch, which a timer starts. A few may all be told in the first one, at once and without a timer.
		assert.Positive(t, r.armed.Load()-opening, "the host's delivery told through timers of its own, which the rig counted")
		views := 0
		for _, reader := range readers {
			views += len(reader.views)
		}
		require.Equal(t, 1000, views)
		// The graph hub of the rig has no history, so a graph binding answers `unavailable`; every other binding is ready.
		assert.Equal(t, map[string]int{"ready": 1000 - 4*idleWindowMix().graphs, "unavailable": 4 * idleWindowMix().graphs}, r.phasesOf())

		armed := r.armed.Load()
		time.Sleep(time.Hour)
		synctest.Wait()
		assert.Zero(t, r.armed.Load()-armed, "1,000 bindings of every arm set no timer in an hour of nothing")
		assert.Zero(t, r.timers(), "and the delivery holds none")
	})
}

// A count of zero timers is only worth something if the counter sees each arm: a hidden panel is the one case in which every arm sets a timer, and it sets one.
func TestEveryArmSetsOneTimerForAHiddenPanel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newArmsRig(t)
		reader := r.window()
		r.settled(t, []*armsReader{reader}, armsMix{resources: 1, objects: 1, graphs: 1, schemas: 1, reads: 1})
		require.Len(t, reader.views, 5)

		for _, view := range reader.views {
			armed := r.armed.Load()
			require.NoError(t, view.arm.Visible(reader.ctx, view.id, false))
			assert.EqualValues(t, 1, r.armed.Load()-armed, "hiding a view of the %s arm sets the timer of its pause and no other", view.name)
		}
		for _, view := range reader.views {
			armed := r.armed.Load()
			require.NoError(t, view.arm.Visible(reader.ctx, view.id, true))
			assert.Zero(t, r.armed.Load()-armed, "showing a view of the %s arm sets no timer", view.name)
		}
		time.Sleep(time.Hour)
		synctest.Wait()
		for _, view := range reader.views {
			assert.NoError(t, view.arm.Sync(reader.ctx, view.id), "a panel of the %s arm that is shown again within the pause keeps its view", view.name)
		}
	})
}
