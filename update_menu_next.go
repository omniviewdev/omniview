//go:build ui_next

package main

// checkForUpdatesFromMenu runs the "Check for Updates…" menu item: the page shows updates and runs the check.
func checkForUpdatesFromMenu(updates *UpdateService, _ func(target string) (string, error)) error {
	return updates.ShowUpdates(true)
}
