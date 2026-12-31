package plugin

// unfinishedChanges knows which plugins have an install or an uninstall that has begun and is not settled: it still runs, or it was cut off.
// Whoever loads, changes or removes a plugin asks it first, and it refuses while that is so. It reads the markers in stateRoot and the folders
// in pluginsRoot that they name. It settles nothing: the manager does.
//
// Where to look: archive_recovery.go for an install, uninstall_recovery.go for an uninstall, and archive_transaction.go for how an install that
// still runs gets past its own marker.
type unfinishedChanges struct {
	*pluginFolders
	// isBuiltin says whether a plugin is part of the app.
	isBuiltin func(id string) bool
}
