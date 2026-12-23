package checks_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
)

// The floor is between the judgments the clock asks for and the one that started it: a clock that begins just before a
// minute does not step at it.
func TestAFlooredClockDoesNotStepRightAfterItStarts(t *testing.T) {
	inBubble(t, checks.Options{MinClockStep: time.Minute}, func(t *testing.T, r *rig) {
		clocked := widgetCheck()
		clocked.Clock = "5s"
		r.clock.Advance(59 * time.Second)
		r.load(t, clocked)
		r.observe(t, connA())
		r.inputs.Put(connA(), widgetType, objects("w", 1, failAll)...)
		r.settle()
		first := r.engine.Evaluations()
		require.Positive(t, first)

		r.clock.Advance(2 * time.Second)
		r.settle()
		assert.Equal(t, first, r.engine.Evaluations(), "a second after it was judged")

		r.clock.Advance(2 * time.Minute)
		r.settle()
		assert.Greater(t, r.engine.Evaluations(), first)
	})
}
