package main

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/plugin"
	settingsservice "github.com/omniviewdev/omniview/backend/pkg/settings"
	"github.com/omniviewdev/omniview/backend/window"
	"github.com/omniviewdev/omniview/internal/knownnames"
	coresettings "github.com/omniviewdev/omniview/internal/settings"
	"github.com/omniviewdev/omniview/internal/telemetry"
	"github.com/omniviewdev/omniview/internal/telemetry/capture"
	"github.com/omniviewdev/omniview/internal/telemetry/fieldgateway"
	"github.com/omniviewdev/omniview/internal/telemetry/hub/bundle"
	telemetryidentity "github.com/omniviewdev/omniview/internal/telemetry/hub/identity"
	"github.com/omniviewdev/omniview/internal/telemetry/hub/report"
	"github.com/omniviewdev/omniview/internal/version"
)

// Set only in next releases after durable intake and operator access are enabled.
var reportGateway string //nolint:gochecknoglobals // set at link time

// newReportService makes the binding of the Report a problem window (plan 05 section 2.8). It reads the same
// state directory as `omniview diagnostics bundle`, and the live settings for the settings summary.
//
//nolint:exhaustruct // the options and dialog fields that are not set here keep their defaults
func newReportService(stateRoot, channel string, svc *telemetry.Service, core *settingsservice.Service, saves *window.SaveService, plugins plugin.Manager, slowness *capture.Service) *report.Service {
	// What connections that were removed long ago were known by is dropped here, also of a plugin that lists none any more.
	knownnames.Prune(stateRoot, time.Now())
	unavailable := func() string {
		return reportUnavailable(telemetry.MachinePolicyPath(), channel, reportGateway)
	}
	client := sync.OnceValues(func() (*fieldgateway.Client, error) {
		ids, err := svc.Identity()
		if err != nil {
			return nil, errors.New("local reporting identity unavailable; save a bundle instead")
		}
		return fieldgateway.New(reportGateway, ids, nil), nil
	})
	return report.New(report.Config{
		StateDir:    stateRoot,
		Unavailable: unavailable,
		Send: func(ctx context.Context, upload report.Upload) (string, error) {
			if reason := unavailable(); reason != "" {
				return "", errors.New(reason)
			}
			gateway, err := client()
			if err != nil {
				return "", err
			}
			return gateway.SendBundle(ctx, upload, version.Version, channel)
		},
		App: bundle.AppInfo{Version: version.Version, Commit: version.GitCommit, Channel: channel},
		Settings: &bundle.SettingsSource{
			Categories: coresettings.Definitions(version.IsDevelopment()),
			Values:     func(id string) (map[string]any, error) { return core.CategoryValues(id), nil },
		},
		// The host's own crash session is never reported by the window that reports the earlier ones.
		CurrentCrashSession: telemetryidentity.SessionID(),
		// Context names, server addresses and namespaces the plugins have seen are hidden too; the window never shows them.
		LiteralSource: plugins.SensitiveLiterals,
		SaveDialog: func(name string) (string, error) {
			return saves.SaveFileDialog(window.FileDialogOptions{
				Title:                "Save the diagnostics bundle",
				DefaultFilename:      name,
				Filters:              []window.FileFilter{{DisplayName: "Zip archive (*.zip)", Pattern: "*.zip"}},
				CanCreateDirectories: true,
			})
		},
		// The slowness capture the window took, and the report.created event of a report that leaves.
		Capture:       slowness.Capture,
		ReportCreated: slowness.ReportCreated,
		Now:           nil,
	})
}

// Use the feature build's pinned origin. Never forward support data or install
// credentials to a tracker, an OTLP endpoint, or an environment override.
func reportUnavailable(policyPath, channel, gateway string) string {
	p, err := telemetry.LoadPolicy(policyPath)
	if err != nil {
		return "The machine policy could not be read. Save a bundle instead."
	}
	policy := p.Get()
	if !policy.AllowReportUpload || policy.ReportIssueURL != "" || policy.Endpoint != "" {
		return "Machine policy disables sending reports. You can still save a bundle."
	}
	if gateway != "https://ingest.omniview.dev" || channel != "feature-ui-next" {
		return "Sending reports is unavailable in this build. You can still save a bundle."
	}
	return ""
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
