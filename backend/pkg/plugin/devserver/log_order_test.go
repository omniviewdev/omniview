package devserver

import (
	"runtime"
	"slices"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	logging "github.com/omniviewdev/plugin-sdk/log"
)

// Lines are told in the order they are numbered. A reader that follows the numbers (the window's output) reads a line told early as a gap, and the same line
// told again as a repeat; and the writers of one plugin's output (the dev server's two streams, the build) write at once.
func TestInstanceTellsItsLinesInTheOrderItNumbersThem(t *testing.T) {
	var mu sync.Mutex
	var told []uint64
	inst := NewDevServerInstance(t.Context(), logging.NewNop(), "plugin", viteSource, 0, BuildOpts{}, nil, nil,
		func(string, DevServerState) {},
		func(_ string, entries []LogEntry) {
			runtime.Gosched() // a line numbered first may be told last, unless the instance keeps the order
			mu.Lock()
			defer mu.Unlock()
			for _, entry := range entries {
				told = append(told, entry.Seq)
			}
		},
		func(string, []Problem) {})

	var writers sync.WaitGroup
	for range 8 {
		writers.Add(1)
		go func() {
			defer writers.Done()
			for range 150 {
				inst.appendLog(newLogEntry(logSourceGoBuild, logLevelInfo, "line"))
			}
		}()
	}
	writers.Wait()

	require.Len(t, told, 8*150)
	assert.True(t, slices.IsSorted(told), "every line was told after the lines numbered before it")
}
