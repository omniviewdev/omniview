// Command omniview is the desktop application. Everything it composes is in backend/host; what stays here is what only
// package main can hold: the embedded files, which cannot be reached from below, and the values the release sets with
// the linker's -X main.* flags, which it silently ignores for a symbol that is not there.
package main

import (
	"embed"

	"github.com/omniviewdev/omniview/backend/host"
	"github.com/omniviewdev/omniview/internal/shellenv"
)

//go:embed all:dist
var assets embed.FS

//go:embed build/appicon.png
var icon []byte

// Only the packaged UI Next desktop sets this linker value. Neither a development
// flag nor a channel selected through the environment can turn on hosted delivery.
var fieldGateway string //nolint:gochecknoglobals // set at link time

// Set only in next releases after durable intake and operator access are enabled.
var reportGateway string //nolint:gochecknoglobals // set at link time

func main() {
	// The environment the host was launched with, before the host adds to it: a terminal's shell starts from it. The first statement of main (internal/repolayout).
	shellenv.RememberLaunchEnvironment()
	host.Run(host.Config{Assets: assets, Icon: icon, FieldGateway: fieldGateway, ReportGateway: reportGateway})
}
