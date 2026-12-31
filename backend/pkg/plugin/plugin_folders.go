package plugin

import "github.com/omniviewdev/omniview/internal/appstate"

// pluginFolders are the two folders of the host that hold its plugins and what it keeps about them. The manager has one, and its modules point
// to it.
type pluginFolders struct {
	// stateRoot is ~/.omniview, with the state files. The package variable stateMu guards the file of the records: take it before recordsMu.
	stateRoot *appstate.ScopedRoot
	// pluginsRoot is ~/.omniview/plugins, with a folder for each plugin.
	pluginsRoot *appstate.ScopedRoot
}
