package startup

// Reported lists the startup phases this build reports (plans/06 section 2.3). The window's
// page reports ui_interactive through IngestFrontend (ui-next/telemetry/startup.ts).
func Reported() []Phase {
	return []Phase{RuntimeReady, WindowShown, UIInteractive, PluginsReady}
}
