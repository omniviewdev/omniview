package contextsource

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/omniviewdev/omniview/backend/pkg/agentcontext"
	hub "github.com/omniviewdev/omniview/backend/pkg/signals"
)

// The events that are kept for a step are gone when it ends, also when nothing is read again, and a read that ends after
// its step keeps nothing.
func TestKeptEventsAreDroppedAtTheEndOfTheirStep(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		source := New(Config{Now: time.Now, AfterFunc: func(wait time.Duration, run func()) { time.AfterFunc(wait, run) }})
		held := func() int {
			synctest.Wait()
			source.mu.Lock()
			defer source.mu.Unlock()
			return len(source.rows)
		}
		var read agentcontext.SignalFacts
		read.Events = []agentcontext.SignalEvent{{Message: "kept"}}
		time.Sleep(time.Second)
		step := time.Now().Truncate(hub.CurrentStep)

		source.keep(rowsKey{signal: "one"}, step, read)
		time.Sleep(time.Second)
		source.keep(rowsKey{signal: "two"}, step, read)
		time.Sleep(hub.CurrentStep - 3*time.Second)
		assert.Equal(t, 2, held(), "kept while the step lasts")

		time.Sleep(time.Second)
		assert.Zero(t, held(), "dropped when the step ends")

		source.keep(rowsKey{signal: "late"}, step, read)
		assert.Zero(t, held(), "a read of a step that has ended")
	})
}
