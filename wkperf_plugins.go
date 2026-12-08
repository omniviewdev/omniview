package main

import "github.com/omniviewdev/omniview/backend/pkg/plugin"

// wkperfPluginProcesses is what the profiling build's process sampler needs of the plugin manager: the processes of the plugins that run. Every build names it, as the sampler's stand-in does.
type wkperfPluginProcesses interface {
	GetPluginProcesses() []plugin.PluginProcessInfo
}
