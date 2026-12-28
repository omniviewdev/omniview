package main

// checkForUpdatesFromMenu runs the "Check for Updates…" menu item: the page shows updates and runs the check.
func checkForUpdatesFromMenu(updates *UpdateService) error {
	return updates.ShowUpdates(true)
}
