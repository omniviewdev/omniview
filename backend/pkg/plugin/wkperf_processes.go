package plugin

import (
	"github.com/omniviewdev/omniview/internal/wkperf"
)

// wkperfPluginProcesses is what the profiling build's process sampler needs of the plugin manager: the processes of the plugins that run. The sampler takes the list that WkperfProcesses makes of it.
type wkperfPluginProcesses interface {
	GetPluginProcesses() []PluginProcessInfo
}

// WkperfProcesses lists the running plugins' processes that the host verified as its own.
func WkperfProcesses(manager wkperfPluginProcesses) func() []wkperf.PluginProcess {
	return func() []wkperf.PluginProcess {
		var plugins []wkperf.PluginProcess
		for _, entry := range manager.GetPluginProcesses() {
			if entry.Ownership == "verified" && entry.Identity != nil {
				plugins = append(plugins, wkperf.PluginProcess{ID: entry.PluginID, PID: entry.Identity.PID})
			}
		}
		return plugins
	}
}
