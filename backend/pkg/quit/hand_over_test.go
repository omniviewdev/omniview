package quit

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A start that finds the state held ends, whatever the running app does: it never goes on to write.
func TestAHandOverThatNobodyTakesEndsTheStartAndSaysWhy(t *testing.T) {
	for name, running := range map[string]struct {
		hangs bool
		said  string
	}{
		"the running app does not answer": {true, "Omniview is already running and does not answer. End its process, then start it again."},
		"the running app ended meanwhile": {false, "Omniview is already running and did not take this start. Start it again."},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				release := make(chan struct{})
				var said []string
				exits := make(chan int, 2)
				began := time.Now()
				done := make(chan struct{})
				go func() {
					defer close(done)
					HandOver(func() {
						if running.hangs {
							<-release
						}
					}, func(line string) { said = append(said, line) }, func(code int) { exits <- code })
				}()

				require.Equal(t, 1, <-exits)

				if running.hangs {
					assert.Equal(t, handOverLimit, time.Since(began))
				}
				assert.Equal(t, running.said, said[0])
				close(release)
				<-done
			})
		})
	}
}
