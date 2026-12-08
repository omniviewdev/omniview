//go:build wkperf

package wkperf

import (
	"os"
	"time"
)

// pluginListInterval is how often the list of the running plugins' processes is asked for again. The list changes when a plugin starts, stops or crashes, and asking for it is not free: the host checks each process's
// identity twice. Their counters are read every time.
const pluginListInterval = 5 * time.Second

// PluginProcess is the process of one running plugin.
type PluginProcess struct {
	ID  string
	PID int
}

// ProcessSource reads the host's processes for the recorder: the host itself and its plugins' processes through the platform's reader, and the window's WebKit workers as the host's native sampler read them.
type ProcessSource struct {
	// Read is the counters of one process: the CPU time it has used and the memory it holds. It says false when the process cannot be read.
	Read func(pid int) (cpuNS, rss uint64, ok bool)
	// Plugins lists the running plugins' processes.
	Plugins func() []PluginProcess

	listed time.Time
	list   []PluginProcess
}

// Samples is one reading of every process, as of now: the host, the plugins that are running, then the workers, which the caller has already read.
func (s *ProcessSource) Samples(now time.Time, workers []ProcessSample) []ProcessSample {
	if s.Plugins != nil && (s.listed.IsZero() || now.Sub(s.listed) >= pluginListInterval) {
		s.list, s.listed = s.Plugins(), now
	}
	samples := make([]ProcessSample, 0, 1+len(s.list)+len(workers))
	if cpu, rss, ok := s.Read(os.Getpid()); ok {
		samples = append(samples, ProcessSample{Key: "host", Role: "host", PID: os.Getpid(), CPUNS: cpu, RSS: rss, At: now})
	}
	for _, plugin := range s.list {
		if cpu, rss, ok := s.Read(plugin.PID); ok {
			samples = append(samples, ProcessSample{Key: "plugin:" + plugin.ID, Role: "plugin", Name: plugin.ID, PID: plugin.PID, CPUNS: cpu, RSS: rss, At: now})
		}
	}
	return append(samples, workers...)
}
