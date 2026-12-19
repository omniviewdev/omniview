package main

import (
	"fmt"

	"github.com/omniviewdev/omniview/backend/pkg/plugin"
	settingsservice "github.com/omniviewdev/omniview/backend/pkg/settings"
	coresettings "github.com/omniviewdev/omniview/internal/settings"
	"github.com/omniviewdev/omniview/internal/telemetry/hub/bundle"
	telemetryidentity "github.com/omniviewdev/omniview/internal/telemetry/hub/identity"
	"github.com/omniviewdev/omniview/internal/telemetry/hub/report"
	"github.com/omniviewdev/omniview/internal/version"
)

// newReportService makes the binding of the Report a problem window (plan 05 section 2.8). It reads the same
// state directory as `omniview diagnostics bundle`, and the live settings for the settings summary. A machine policy
// `reportIssueUrl` is not read: the host has no policy loader yet.
//
//nolint:exhaustruct // the options and dialog fields that are not set here keep their defaults
func newReportService(stateRoot, channel string, core *settingsservice.Service, app *AppService, plugins plugin.Manager) *report.Service {
	return report.New(report.Config{
		StateDir: stateRoot,
		App:      bundle.AppInfo{Version: version.Version, Commit: version.GitCommit, Channel: channel},
		Settings: &bundle.SettingsSource{
			Categories: coresettings.Definitions(version.IsDevelopment()),
			Values:     func(id string) (map[string]any, error) { return core.CategoryValues(id), nil },
		},
		// The host's own crash session is never reported by the window that reports the earlier ones.
		CurrentCrashSession: telemetryidentity.SessionID(),
		// Context names, server addresses and namespaces the plugins have seen are hidden too; the window never shows them.
		LiteralSource: plugins.SensitiveLiterals,
		SaveDialog: func(name string) (string, error) {
			return app.SaveFileDialog(FileDialogOptions{
				Title:                "Save the diagnostics bundle",
				DefaultFilename:      name,
				Filters:              []FileFilter{{DisplayName: "Zip archive (*.zip)", Pattern: "*.zip"}},
				CanCreateDirectories: true,
			})
		},
		// The issue address carries text, so it is longer than the page's opener allows. The same checks apply.
		OpenURL: func(address string, maxBytes int) error {
			result, err := app.opener.OpenExternalURLMax(address, maxBytes)
			if err != nil {
				return err
			}
			if !result.Opened {
				return fmt.Errorf("the issue address was refused (%s)", result.Reason)
			}
			return nil
		},
		Now: nil,
	})
}
