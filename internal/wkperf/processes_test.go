//go:build wkperf

package wkperf

import (
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestTheHostAndItsPluginsAreReadEverySecondAndTheirListOnlyEveryFive(t *testing.T) {
	var listed int
	plugins := []PluginProcess{{ID: "kube", PID: 201}, {ID: "aws", PID: 202}}
	reads := map[int]int{}
	source := &ProcessSource{
		Read: func(pid int) (uint64, uint64, bool) {
			reads[pid]++
			return uint64(pid) * 1000, uint64(pid) << 20, pid != 202 // the aws plugin cannot be read
		},
		Plugins: func() []PluginProcess {
			listed++
			return plugins
		},
	}
	start := time.Now()
	workers := []ProcessSample{{Key: "webcontent", Role: "webcontent", PID: 300}}

	first := source.Samples(start, workers)
	require.Equal(t, []string{"host", "plugin:kube", "webcontent"}, keysOf(first), "the host first, the plugins that could be read, then the workers as given")
	require.Equal(t, os.Getpid(), first[0].PID)
	require.Equal(t, "kube", first[1].Name)
	require.Equal(t, uint64(201_000), first[1].CPUNS)
	require.Equal(t, uint64(201)<<20, first[1].RSS)
	require.Equal(t, start, first[1].At)

	// The next four seconds read the counters again and not the list; then the list is asked for again, and a plugin that stopped is gone from it.
	for second := 1; second <= 4; second++ {
		source.Samples(start.Add(time.Duration(second)*time.Second), nil)
	}
	require.Equal(t, 1, listed)
	require.Equal(t, 5, reads[201])

	plugins = plugins[:0]
	after := source.Samples(start.Add(5*time.Second), nil)
	require.Equal(t, 2, listed)
	require.Equal(t, []string{"host"}, keysOf(after))
}

func keysOf(samples []ProcessSample) []string {
	keys := make([]string, 0, len(samples))
	for _, sample := range samples {
		keys = append(keys, sample.Key)
	}
	return keys
}
