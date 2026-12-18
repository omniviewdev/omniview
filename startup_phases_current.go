//go:build !ui_next

package main

import "github.com/omniviewdev/omniview/internal/telemetry/startup"

// startupPhases lists the startup phases this build reports (plans/06 section 2.3). The shell in
// ui/ sends no page marks, so the join waits only for the phases the host sees.
func startupPhases() []startup.Phase {
	return []startup.Phase{startup.RuntimeReady, startup.WindowShown, startup.PluginsReady}
}
