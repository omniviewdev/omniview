package plugin

import "sync"

// pluginLocks are the locks that keep the operations on one plugin apart: one for each plugin that is loaded, reloaded or unloaded (two changes
// of a file can ask for a reload at once), and one for each that is installed, updated or uninstalled. Who needs both takes the install lock
// first.
type pluginLocks struct {
	// pluginOpsMu guards both maps. It is held only while a lock is looked up.
	pluginOpsMu     sync.Mutex
	pluginOpsLocks  map[string]*sync.Mutex
	installOpsLocks map[string]*sync.Mutex
}
