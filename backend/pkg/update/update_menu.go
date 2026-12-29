package update

// CheckForUpdatesFromMenu runs the "Check for Updates…" menu item: the page shows updates and runs the check.
func CheckForUpdatesFromMenu(updates *UpdateService) error {
	return updates.ShowUpdates(true)
}
