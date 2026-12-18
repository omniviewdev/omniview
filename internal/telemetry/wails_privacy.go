package telemetry

import (
	"errors"
	"fmt"
	"os"

	hostregistry "github.com/omniviewdev/omniview/telemetry"
)

// The two buttons of Settings › Privacy & diagnostics that need nothing but the host (plan 01 §2.3): what is collected, and the
// folder where diagnostics are kept. What has been sent and the deletion of shared data come with the sent ledger and the
// gateway's delete endpoint.

// diagnosticsDirMode is the mode the diagnostics folder is made with when it is not there yet: the hub's own (store, identity).
const diagnosticsDirMode = 0o700

// errNoDiagnosticsFolder: the host runs without a telemetry hub, so there is no diagnostics folder to show.
var errNoDiagnosticsFolder = errors.New("this Omniview keeps no diagnostics folder")

// Catalog returns the telemetry catalogue, in Markdown: the generated list of everything Omniview may record about itself and
// what each level uploads (telemetry/gen/CATALOG.md, embedded in the binary). It is the text `omniview --telemetry-catalog`
// prints.
func (b *TelemetryBinding) Catalog() string {
	return hostregistry.Catalog()
}

// OpenDiagnosticsFolder shows the diagnostics folder (<state>/telemetry, where the hub keeps its local store) in the file
// manager, making it first when it is not there yet. It takes no path: the folder is the host's own, so no page can use it to
// show another.
func (b *TelemetryBinding) OpenDiagnosticsFolder() error {
	dir := b.svc.HubDir()
	if dir == "" {
		return errNoDiagnosticsFolder
	}
	if err := os.MkdirAll(dir, diagnosticsDirMode); err != nil {
		return fmt.Errorf("the diagnostics folder could not be made: %w", err)
	}
	if result := b.revealer.Reveal(dir); !result.Revealed {
		return fmt.Errorf("the diagnostics folder was not shown: %s", result.Reason)
	}
	return nil
}
