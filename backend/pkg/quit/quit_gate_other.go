//go:build server || (!windows && (!darwin || !cgo || ios || purego))

package quit

import "github.com/wailsapp/wails/v3/pkg/application"

// InstallGate installs none in a server build, which has no quit of a person. A Linux session that ends sends SIGTERM.
func InstallGate(options *application.Options) *Gate {
	if application.System.IsServer() {
		return nil
	}
	gate := newQuitGate(options.ShouldQuit)
	gate.takeSignals(options)
	options.ShouldQuit = func() bool { return gate.shouldQuit(false) }
	return gate
}
