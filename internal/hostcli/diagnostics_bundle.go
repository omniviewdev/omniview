// Package hostcli holds the commands of the host binary that print or write something and end before the app starts.
package hostcli

import (
	"io"
	"path/filepath"

	"github.com/omniviewdev/omniview/internal/instance"
	coresettings "github.com/omniviewdev/omniview/internal/settings"
	"github.com/omniviewdev/omniview/internal/telemetry/hub/bundle"
	"github.com/omniviewdev/omniview/internal/version"
)

// The words that ask for `omniview diagnostics bundle`.
const (
	diagnosticsWord = "diagnostics"
	bundleWord      = "bundle"
	// bundleWords is how many leading arguments name the command.
	bundleWords = 2
)

// DiagnosticsBundle answers `omniview diagnostics bundle`: whether the arguments asked for it,
// and the exit code. It reads the state directory of the selected profile (or --state-dir), works
// while the app is not running, and uses no network (internal/telemetry/hub/bundle).
//
//nolint:exhaustruct // OTLP and SDK structs are built field by field; unset fields keep their zero value
func DiagnosticsBundle(args []string, out, errOut io.Writer) (bool, int) {
	if len(args) < bundleWords || args[0] != diagnosticsWord || args[1] != bundleWord {
		return false, 0
	}
	env := bundle.CLIEnv{
		App: bundle.AppInfo{Version: version.Version, Commit: version.GitCommit},
		// Resolving the profile reads the environment and the profile binding, and starts nothing.
		StateDir: func() (string, error) {
			profile, err := instance.ResolveEnvironment(version.Version, version.GitCommit)
			if err != nil {
				return "", err
			}
			return profile.Descriptor.StateRoot, nil
		},
		Settings: func(stateDir string) (*bundle.SettingsSource, func(), error) {
			values, closeFn, err := bundle.OpenSettingsFile(filepath.Join(stateDir, "settings.db"))
			if err != nil {
				return nil, nil, err
			}
			return &bundle.SettingsSource{Categories: coresettings.Definitions(version.IsDevelopment()), Values: values}, closeFn, nil
		},
	}
	return true, bundle.RunCLI(args[bundleWords:], out, errOut, env)
}
