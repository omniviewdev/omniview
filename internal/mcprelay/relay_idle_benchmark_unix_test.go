//go:build unix

package mcprelay

import (
	"syscall"
	"testing"
	"time"
)

const (
	relayIdleWindow = 65 * time.Second
	relayIdleTick   = 30 * time.Second
)

// processCPU is the process's user and system CPU time so far.
func processCPU(tb testing.TB) time.Duration {
	tb.Helper()
	var usage syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &usage); err != nil {
		tb.Fatal(err)
	}
	return time.Duration(usage.Utime.Nano() + usage.Stime.Nano())
}

// BenchmarkRelayIdleCPU measures the CPU a loaded relay spends over 65 seconds
// with nothing changing, the window the idle host CPU record of
// docs/ui-next/optimisations.md (HGO-45) uses. It is the relay alone, over
// newCatalogBenchmarkRelay's catalog: no host, no plugins, no windows. The
// 30 second rediscovery tick of Relay.ServiceStartup is repeated here, since the
// fixture does not start the service. The process CPU time is the whole test
// process, so the fixture's own cost counts. Run it once, by hand:
// -test.bench=RelayIdleCPU -test.benchtime=1x.
func BenchmarkRelayIdleCPU(b *testing.B) {
	relay, _, _, _ := newCatalogBenchmarkRelay(b)
	ticker := time.NewTicker(relayIdleTick)
	defer ticker.Stop()
	done := make(chan struct{})
	defer close(done)
	go func() {
		for {
			select {
			case <-done:
				return
			case <-ticker.C:
				relay.requestDiscovery()
			}
		}
	}()

	var spent time.Duration
	for b.Loop() {
		before := processCPU(b)
		time.Sleep(relayIdleWindow)
		spent = processCPU(b) - before
	}
	b.ReportMetric(spent.Seconds(), "cpu-s/65s")
}
