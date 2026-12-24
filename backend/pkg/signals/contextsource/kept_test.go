package contextsource

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/omniviewdev/omniview/backend/pkg/agentcontext"
	hub "github.com/omniviewdev/omniview/backend/pkg/signals"
)

// What is kept for a step are gone when it ends, also when nothing is read again, and a read that ends after
// its step keeps nothing.
func TestWhatIsKeptIsDroppedAtTheEndOfItsStep(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		source := New(Config{Now: time.Now, AfterFunc: func(wait time.Duration, run func()) { time.AfterFunc(wait, run) }})
		held := func() int {
			synctest.Wait()
			source.mu.Lock()
			defer source.mu.Unlock()
			return len(source.kept)
		}
		var taken read
		taken.facts.Events = []agentcontext.SignalEvent{{Message: "kept"}}
		time.Sleep(time.Second)
		step := time.Now().Truncate(hub.CurrentStep)

		source.keep(object{address: "one"}, step, taken)
		time.Sleep(time.Second)
		source.keep(object{address: "two"}, step, taken)
		time.Sleep(hub.CurrentStep - 3*time.Second)
		assert.Equal(t, 2, held(), "kept while the step lasts")

		time.Sleep(time.Second)
		assert.Zero(t, held(), "dropped when the step ends")

		source.keep(object{address: "late"}, step, taken)
		assert.Zero(t, held(), "a read of a step that has ended")
	})
}
