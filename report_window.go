package main

import (
	"fmt"

	"github.com/omniviewdev/omniview/backend/pkg/plugin"
	settingsservice "github.com/omniviewdev/omniview/backend/pkg/settings"
	coresettings "github.com/omniviewdev/omniview/internal/settings"
	"github.com/omniviewdev/omniview/internal/telemetry/capture"
	"github.com/omniviewdev/omniview/internal/telemetry/hub/bundle"
	telemetryidentity "github.com/omniviewdev/omniview/internal/telemetry/hub/identity"
	"github.com/omniviewdev/omniview/internal/telemetry/hub/report"
	"github.com/omniviewdev/omniview/internal/version"
)

// newReportService makes the binding of the Report a problem window (plan 05 section 2.8). It reads the same
// state directory as `omniview diagnostics bundle`, and the live settings for the settings summary. issueURL is the machine
// policy's `reportIssueUrl`: when set, every report goes to that tracker.
//
//nolint:exhaustruct // the options and dialog fields that are not set here keep their defaults
func newReportService(stateRoot, channel, issueURL string, core *settingsservice.Service, app *AppService, plugins plugin.Manager, slowness *capture.Service) *report.Service {
	return report.New(report.Config{
		StateDir: stateRoot,
		IssueURL: issueURL,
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
		// The slowness capture the window took, and the report.created event of a report that leaves.
		Capture:       slowness.Capture,
		ReportCreated: slowness.ReportCreated,
		Now:           nil,
	})
}

// localBundleOptions gives the diagnostics endpoint's bundle route the options of the report window's bundle: the same state
// directory, app, settings and crash session, and the latest slowness capture. The route sets the category and the plugin.
//
//nolint:exhaustruct // the options the window leaves unset stay unset here
func localBundleOptions(stateRoot, channel string, core *settingsservice.Service, slowness *capture.Service) func() bundle.Options {
	return func() bundle.Options {
		return bundle.Options{
			StateDir: stateRoot,
			App:      bundle.AppInfo{Version: version.Version, Commit: version.GitCommit, Channel: channel},
			Settings: &bundle.SettingsSource{
				Categories: coresettings.Definitions(version.IsDevelopment()),
				Values:     func(id string) (map[string]any, error) { return core.CategoryValues(id), nil },
			},
			CurrentCrashSession: telemetryidentity.SessionID(),
			Capture:             slowness.Capture(),
		}
	}
}
