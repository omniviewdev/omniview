package resource

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// An answer that equals the last is told to nobody while the readers hold it and nothing happened to it, a refresh that the host takes included. After a failure of the read the next answer is
// told even if it equals the last: a reader that saw the state leave `ready` has no other way to know that what it holds is current again.
func TestAnEqualAnswerIsToldAfterAFailureAndNotWhileSteadyARefreshIncluded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newGraphArmRig(t)
		reader := rig.reader(11)
		opened := rig.open(reader, rig.podNeighbourhood("busy", "uid-busy", ""))
		up := rig.upstreamOf(reader)
		answers := func() int {
			count := 0
			for _, kind := range kindsOf(reader.window.told(opened.ViewID)) {
				if kind == viewdata.KindAnswer {
					count++
				}
			}
			return count
		}
		require.Equal(t, 1, answers())

		up.nudge()
		synctest.Wait()
		assert.Equal(t, 1, answers(), "the same answer again, while the readers hold it and nothing happened: told to nobody")

		rig.mu.Lock()
		rig.invalid = resourcev2.NewError("RESET_REQUIRED", "The authority of the route changed.")
		rig.mu.Unlock()
		up.nudge()
		synctest.Wait()
		require.Equal(t, viewdata.PhaseFailed, lastTold(reader, opened).State.Phase)
		assert.Equal(t, 1, answers(), "a failure tells a state, and no answer")

		rig.mu.Lock()
		rig.invalid = nil
		rig.mu.Unlock()
		require.NoError(t, rig.arm.Refresh(reader.ctx, opened.ViewID))
		synctest.Wait()
		assert.Equal(t, viewdata.PhaseReady, lastTold(reader, opened).State.Phase)
		assert.Equal(t, 2, answers(), "after a failure the next answer is told, equal as it is")

		up.nudge()
		synctest.Wait()
		assert.Equal(t, 2, answers(), "and steady again")

		time.Sleep(graphRefreshInterval)
		require.NoError(t, rig.arm.Refresh(reader.ctx, opened.ViewID))
		synctest.Wait()
		assert.Equal(t, 2, answers(), "a refresh that the host takes, in steady state, tells an equal answer to nobody")
	})
}
