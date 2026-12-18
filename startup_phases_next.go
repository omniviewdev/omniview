//go:build ui_next

package main

import "github.com/omniviewdev/omniview/internal/telemetry/startup"

// startupPhases lists the startup phases this build reports (plans/06 section 2.3). ui-next's
// page reports ui_interactive through IngestFrontend (ui-next/telemetry/startup.ts).
func startupPhases() []startup.Phase {
	return []startup.Phase{startup.RuntimeReady, startup.WindowShown, startup.UIInteractive, startup.PluginsReady}
}
