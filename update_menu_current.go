//go:build !ui_next

package main

import (
	"errors"
	"fmt"
)

// checkForUpdatesFromMenu runs the "Check for Updates…" menu item: it opens the update settings and checks.
func checkForUpdatesFromMenu(updates *UpdateService, openSettings func(target string) (string, error)) error {
	_, openErr := openSettings("/settings?section=core&category=updates")
	if openErr != nil {
		openErr = fmt.Errorf("open update settings: %w", openErr)
	}
	return errors.Join(openErr, updates.Check())
}
