//go:build server || mcp || ios || android || (darwin && (!cgo || purego || private_mac_apis)) || (linux && (!cgo || purego)) || (!darwin && !linux && !windows)

package consent

import (
	"embed"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
)

// NewPresenter refuses builds without the private native surface. This includes
// the optional Wails mcp tag, which starts a renderer-debugging HTTP server.
func NewPresenter(*application.App) actions.Presenter { return nil }

// RunChild intercepts and refuses child launches without starting the host.
func RunChild(args []string, _ embed.FS) (bool, int) {
	if isChild(args) {
		return true, exitFailure
	}
	return false, 0
}
