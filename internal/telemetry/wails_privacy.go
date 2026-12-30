package telemetry

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/omniviewdev/omniview/internal/telemetry/sent"
	hostregistry "github.com/omniviewdev/omniview/telemetry"
)

// The buttons of Settings › Privacy & diagnostics that need nothing but the host (plan 01 §2.3, §2.9): what is collected, the
// folder where diagnostics are kept, and what has been sent. The deletion of shared data comes with the gateway's delete endpoint.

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

// sentWindow and sentMaxEntries bound what the Privacy page's "What's been sent" list asks of the ledger: the last week, and no
// more than this many payloads, newest kept.
const (
	sentWindow     = 7 * 24 * time.Hour
	sentMaxEntries = 200
)

// Sent returns the sent ledger of the last week as JSON lines, oldest first: one {signal, time, body} object per payload the
// upload endpoint accepted, with the body as OTLP/JSON. It is empty when nothing was sent. It takes no arguments, so no page can
// point it at another folder.
func (b *TelemetryBinding) Sent() (string, error) {
	dir := b.svc.HubDir()
	if dir == "" {
		return "", errNoDiagnosticsFolder
	}
	entries, err := sent.Read(filepath.Join(dir, SentDirName), sent.Query{Since: time.Now().Add(-sentWindow), Signal: ""}, sentMaxEntries)
	if err != nil {
		return "", fmt.Errorf("the sent ledger could not be read: %w", err)
	}
	var out strings.Builder
	for _, e := range entries {
		line, merr := json.Marshal(e)
		if merr != nil {
			return "", fmt.Errorf("the sent ledger could not be read: %w", merr)
		}
		out.Write(line)
		out.WriteByte('\n')
	}
	return out.String(), nil
}
