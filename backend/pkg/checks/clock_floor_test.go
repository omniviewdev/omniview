package checks_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
)

// A clock takes its first step at the next boundary of its step, and at the one after only when the next is less than
// the floor away: what started it has just judged.
func TestTheFirstStepOfAFlooredClock(t *testing.T) {
	for name, table := range map[string]struct {
		clock string
		step  time.Duration
		// before is how long before a boundary of the step the clock starts.
		before time.Duration
		// after is how long after the start the first step is due.
		after time.Duration
	}{
		"5s, at the boundary":   {"5s", time.Minute, time.Second, time.Second + time.Minute},
		"5s, away from it":      {"5s", time.Minute, time.Minute, time.Minute},
		"1m, at the boundary":   {"1m", time.Minute, time.Second, time.Second + time.Minute},
		"1h, a second before":   {"1h", time.Hour, time.Second, time.Second + time.Hour},
		"1h, two floors before": {"1h", time.Hour, 2 * time.Minute, 2 * time.Minute},
		"24h, a second before":  {"24h", 24 * time.Hour, time.Second, time.Second + 24*time.Hour},
		"24h, hours before":     {"24h", 24 * time.Hour, 5 * time.Hour, 5 * time.Hour},
	} {
		t.Run(name, func(t *testing.T) {
			inBubble(t, checks.Options{MinClockStep: time.Minute}, func(t *testing.T, r *rig) {
				clocked := widgetCheck()
				clocked.Clock = table.clock
				now := r.clock.Now()
				r.clock.Advance(now.Truncate(table.step).Add(2*table.step - table.before).Sub(now))
				r.load(t, clocked)
				r.observe(t, connA())
				r.inputs.Put(connA(), widgetType, objects("w", 1, failAll)...)
				r.settle()
				first := r.engine.Evaluations()
				require.Positive(t, first)

				r.clock.Advance(table.after - time.Second)
				r.settle()
				assert.Equal(t, first, r.engine.Evaluations(), "before the first step")

				r.clock.Advance(time.Second)
				r.settle()
				assert.Greater(t, r.engine.Evaluations(), first, "at the first step")
			})
		})
	}
}
