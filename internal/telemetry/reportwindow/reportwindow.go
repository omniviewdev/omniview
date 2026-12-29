// Package reportwindow makes what the host gives the Report a problem window: its service, whether this build and this
// machine's policy send a report, and the options of the bundle, which the diagnostics endpoint shares. It is not part of
// fieldgateway: internal/telemetry imports that, and this reads the machine policy of internal/telemetry.
package reportwindow

import (
	"context"
	"errors"
	"sync"
	"time"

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

// Host is what the report window needs of the running host.
type Host struct {
	StateRoot, Channel string
	// Gateway is the origin reports are sent to; empty where this build sends none.
	Gateway   string
	Telemetry *telemetry.Service
	// Settings reads the live values of a settings category, for the settings summary.
	Settings func(category string) map[string]any
	// Literals are the texts running plugins have seen, to hide in a report.
	Literals func(ctx context.Context) []string
	// SaveDialog asks where to save a bundle with the given file name.
	SaveDialog func(name string) (string, error)
	Slowness   *capture.Service
}

// New makes the service of the Report a problem window (plan 05 section 2.8). It reads the same state directory as
// `omniview diagnostics bundle`, and the live settings for the settings summary.
//
// It refuses a host that gives no Literals: a bundle would leave the names the plugins have seen unhidden.
func New(host Host) (*report.Service, error) {
	if host.Literals == nil {
		return nil, errors.New("the report window needs the texts the plugins have seen, to hide them")
	}
	// What connections that were removed long ago were known by is dropped here, also of a plugin that lists none any more.
	knownnames.Prune(host.StateRoot, time.Now())
	unavailable := func() string {
		return reportUnavailable(telemetry.MachinePolicyPath(), host.Channel, host.Gateway)
	}
	client := sync.OnceValues(func() (*fieldgateway.Client, error) {
		ids, err := host.Telemetry.Identity()
		if err != nil {
			return nil, errors.New("local reporting identity unavailable; save a bundle instead")
		}
		return fieldgateway.New(host.Gateway, ids, nil), nil
	})
	shared := bundleOptions(host.StateRoot, host.Channel, host.Settings)
	return report.New(report.Config{
		StateDir:    host.StateRoot,
		Unavailable: unavailable,
		Send: func(ctx context.Context, upload report.Upload) (string, error) {
			if reason := unavailable(); reason != "" {
				return "", errors.New(reason)
			}
			gateway, err := client()
			if err != nil {
				return "", err
			}
			return gateway.SendBundle(ctx, upload, version.Version, host.Channel)
		},
		App:      shared.App,
		Settings: shared.Settings,
		// The host's own crash session is never reported by the window that reports the earlier ones.
		CurrentCrashSession: shared.CurrentCrashSession,
		// Context names, server addresses and namespaces the plugins have seen are hidden too; the window never shows them.
		LiteralSource: host.Literals,
		SaveDialog:    host.SaveDialog,
		// The slowness capture the window took, and the report.created event of a report that leaves.
		Capture:       host.Slowness.Capture,
		ReportCreated: host.Slowness.ReportCreated,
		Now:           nil,
	}), nil
}

// bundleOptions are what the bundle of the report window and of the diagnostics endpoint have in common.
//
//nolint:exhaustruct // the options that are not set here stay unset
func bundleOptions(stateRoot, channel string, settings func(string) map[string]any) bundle.Options {
	return bundle.Options{
		StateDir: stateRoot,
		App:      bundle.AppInfo{Version: version.Version, Commit: version.GitCommit, Channel: channel},
		Settings: &bundle.SettingsSource{
			Categories: coresettings.Definitions(version.IsDevelopment()),
			Values:     func(id string) (map[string]any, error) { return settings(id), nil },
		},
		CurrentCrashSession: telemetryidentity.SessionID(),
	}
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

// LocalBundleOptions gives the diagnostics endpoint's bundle route the options of the report window's bundle: the same state
// directory, app, settings and crash session, and the latest slowness capture. The route sets the category and the plugin.
func LocalBundleOptions(stateRoot, channel string, settings func(string) map[string]any, slowness *capture.Service) func() bundle.Options {
	return func() bundle.Options {
		options := bundleOptions(stateRoot, channel, settings)
		options.Capture = slowness.Capture()
		return options
	}
}
