//go:build unix

package mcprelay

import (
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

const relayIdleWindow = 65 * time.Second

// processCPU is the process's user and system CPU time so far.
func processCPU(tb testing.TB) time.Duration {
	tb.Helper()
	var usage syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &usage); err != nil {
		tb.Fatal(err)
	}
	return time.Duration(usage.Utime.Nano() + usage.Stime.Nano())
}

// BenchmarkRelayIdleCPU measures the CPU a loaded relay spends over 65 seconds with nothing changing, the window the idle host CPU record of
// docs/ui-next/optimisations.md (HGO-45) uses, and the discoveries that the relay runs in it. It is the relay alone, over newCatalogBenchmarkRelay's
// catalog: no host, no plugins, no windows. The relay has no timer that reads the host again (discovery.go), so nothing runs in the window and the
// fixture repeats nothing. The process CPU time is the whole test process, so the fixture's own cost counts. Run it once, by hand:
// -test.bench=RelayIdleCPU -test.benchtime=3x, which is 195 seconds of idle; the metrics are the mean of a window.
func BenchmarkRelayIdleCPU(b *testing.B) {
	relay, _, _, _ := newCatalogBenchmarkRelay(b)
	connections, ok := relay.connections.(*fakeConnections)
	require.True(b, ok)
	var discoveries atomic.Int32
	connections.stateHook = func() { discoveries.Add(1) }

	var spent time.Duration
	windows := 0
	for b.Loop() {
		before := processCPU(b)
		time.Sleep(relayIdleWindow)
		spent += processCPU(b) - before
		windows++
	}
	b.ReportMetric(spent.Seconds()/float64(windows), "cpu-s/65s")
	b.ReportMetric(float64(discoveries.Load())/float64(windows), "discoveries/65s")
}
