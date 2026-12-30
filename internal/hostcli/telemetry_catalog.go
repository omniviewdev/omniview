package hostcli

import (
	"fmt"
	"io"

	hostregistry "github.com/omniviewdev/omniview/telemetry"
)

// telemetryCatalogFlag makes the host print the telemetry catalogue (telemetry/gen/CATALOG.md, the generated list of everything
// Omniview may record and what each level uploads) and end before it starts anything (plan 01 §2.9).
const telemetryCatalogFlag = "--telemetry-catalog"

// Exit codes of the flag besides 0: the catalogue could not be written, or the flag was not given alone.
const (
	telemetryCatalogWriteFailed = 1
	telemetryCatalogUsage       = 2
)

// TelemetryCatalog answers `omniview --telemetry-catalog`: whether the arguments asked for it, and the exit code. The flag stands
// alone: anything after it is a usage error.
func TelemetryCatalog(args []string, out, errOut io.Writer) (bool, int) {
	if len(args) == 0 || args[0] != telemetryCatalogFlag {
		return false, 0
	}
	if len(args) != 1 {
		_, _ = fmt.Fprintf(errOut, "usage: omniview %s (takes no arguments)\n", telemetryCatalogFlag)
		return true, telemetryCatalogUsage
	}
	if _, err := io.WriteString(out, hostregistry.Catalog()); err != nil {
		_, _ = fmt.Fprintf(errOut, "omniview: cannot print the telemetry catalogue: %v\n", err)
		return true, telemetryCatalogWriteFailed
	}
	return true, 0
}
