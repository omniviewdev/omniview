package categories

import (
	"strings"

	"github.com/omniviewdev/omniview/internal/telemetry"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/privacy"
	"github.com/omniviewdev/plugin-sdk/settings"
)

// Telemetry setting ids (plan 01 §2.3).
const (
	telemetryLevel          = "level"
	telemetryEndpoint       = "endpoint"
	telemetryEndpointHeader = "endpoint_header"
	telemetryProfiling      = "profiling"
	telemetryCrashAutoSend  = "crash_auto_send"
	telemetryDeploymentTag  = "deployment_tag"
)

// levelOptions are the choices of telemetry.level, least shared first.
func levelOptions() []settings.SettingOption {
	return []settings.SettingOption{
		{Value: string(privacy.LevelOff), Label: "Off", Description: "Don't record diagnostics."},
		{Value: string(privacy.LevelLocal), Label: "This computer only", Description: "Record diagnostics on this computer and share none of them."},
		{Value: string(privacy.LevelCrash), Label: "Crash reports", Description: "Share crash reports."},
		{Value: string(privacy.LevelError), Label: "Crashes and errors", Description: "Share crash reports and errors."},
		{Value: string(privacy.LevelAll), Label: "Crashes, errors and performance", Description: "Share crash reports, errors and performance data."},
	}
}

// buildTelemetrySettings derives the UI and runtime defaults from the same
// mode-specific telemetry configuration.
func buildTelemetrySettings(isDev bool) map[string]settings.Setting {
	defaults := telemetry.DefaultConfig(isDev)

	return arrange(map[string]settings.Setting{
		telemetryLevel: {
			ID:    telemetryLevel,
			Label: "What Omniview shares",
			Description: "Omniview records diagnostics on this computer and shares them only as you choose here. " +
				"Your organization's policy can lower this. " +
				"Requests for updates, release notes and plugins always name the app version, system and processor type. " +
				"“What’s new” loads its pictures from our update server; if you check for updates manually, only after you do. " +
				"Checks for plugin updates list the plugins you installed from a registry. " +
				"Our update and plugin servers log the IP address of each request.",
			Type:    settings.Text,
			Default: string(defaults.UserLevel),
			Options: levelOptions(),
			Validator: func(value any) settings.ValidationResult {
				text, ok := value.(string)
				if !ok {
					return settings.ValidationResult{Valid: false, Code: "level_type", Message: "Choose what Omniview shares from the list."}
				}
				if !privacy.Level(text).Valid() {
					return settings.ValidationResult{Valid: false, Code: "level_invalid", Message: "Choose what Omniview shares from the list."}
				}
				return settings.ValidationResult{Valid: true, Code: "level_valid", Message: "Level is valid."}
			},
		},
		telemetryEndpoint: {
			ID:    telemetryEndpoint,
			Label: "OTLP endpoint",
			Description: "Your own OTLP HTTP endpoint (for example localhost:4318). " +
				"Traces, metrics and logs go to its standard paths when the level is set to share performance data.",
			Type:    settings.Text,
			Default: defaults.OTLPEndpoint,
		},
		telemetryEndpointHeader: {
			ID:    telemetryEndpointHeader,
			Label: "Auth header",
			Description: "One HTTP header sent to your endpoint, written as Name: value " +
				"(for example Authorization: Bearer token).",
			Type:      settings.Password,
			Default:   telemetry.FormatEndpointHeader(defaults.AuthHeader, defaults.AuthValue),
			Sensitive: true,
			Validator: func(value any) settings.ValidationResult {
				text, ok := value.(string)
				if !ok {
					return settings.ValidationResult{Valid: false, Code: "endpoint_header_type", Message: "Enter the header as Name: value."}
				}
				if _, _, err := telemetry.ParseEndpointHeader(text); err != nil {
					return settings.ValidationResult{Valid: false, Code: "endpoint_header_invalid", Message: "Enter the header as Name: value, using a valid HTTP header."}
				}
				return settings.ValidationResult{Valid: true, Code: "endpoint_header_valid", Message: "Endpoint header is valid."}
			},
		},
		telemetryProfiling: {
			ID:          telemetryProfiling,
			Label:       "Continuous profiling",
			Description: "Allow CPU and memory profiles when Omniview shares performance data.",
			Type:        settings.Toggle,
			Default:     defaults.Profiling,
		},
		telemetryCrashAutoSend: {
			ID:    telemetryCrashAutoSend,
			Label: "Send crash reports without asking",
			Description: "Send a short crash summary after a crash, with no prompt. " +
				"Applies when Omniview shares crash reports or more. At most one report an hour and five a day are sent, and the crash text is never included.",
			Type:    settings.Toggle,
			Default: false,
		},
		telemetryDeploymentTag: {
			ID:    telemetryDeploymentTag,
			Label: "Deployment tag",
			Description: "A label for this installation, sent only to your own endpoint. " +
				"Up to 32 lower-case letters, digits and hyphens. Changes require restart.",
			Type:            settings.Text,
			Default:         defaults.ClientID,
			RequiresRestart: true,
			Validator: func(value any) settings.ValidationResult {
				tag, ok := value.(string)
				if !ok || !telemetry.IsValidDeploymentTag(tag) {
					return settings.ValidationResult{
						Valid:   false,
						Code:    "deployment_tag_invalid",
						Message: "Use up to 32 lower-case letters, digits and hyphens.",
					}
				}
				return settings.ValidationResult{Valid: true, Code: "deployment_tag_valid", Message: "Deployment tag is valid."}
			},
		},
	}, telemetryRows()...)
}

//nolint:gochecknoglobals // we're providing this as a package level variable
var Telemetry = settings.Category{
	ID:          "telemetry",
	Label:       "Privacy & Diagnostics",
	Description: "Choose what Omniview shares to help find crashes, errors and slow spots",
	Icon:        "LuActivity",
	Order:       orderTelemetry,
	Groups:      telemetryGroups(),
	Settings:    buildTelemetrySettings(false),
}

// legacyTelemetryKeys are the telemetry settings before the level model (plan 01 §2.3).
var legacyTelemetryKeys = []string{ //nolint:gochecknoglobals // a fixed list, read only
	"enabled", "client_id", "traces", "metrics", "logs_ship", "logs_format", "logs_ship_level",
	"endpoint_otlp", "endpoint_otlp_logs", "otlp_logs_tenant_id", "otlp_logs_auth_header",
	"otlp_logs_auth_value", "endpoint_loki", "loki_tenant_id", "loki_auth_header", "loki_auth_value",
	"endpoint_pyroscope", "auth_header", "auth_value",
}

// MigrateTelemetryValues moves the stored telemetry settings to the level model once
// (plan 01 §2.3), and drops every old key, secrets included:
//
//   - enabled off, or never set, records locally and shares nothing (level local);
//   - enabled on with an OTLP endpoint the user set shares everything with it (level all,
//     the endpoint, and its auth header and value as one "Name: value" header);
//   - enabled on with only a Loki endpoint, or none, becomes local: the hub exports OTLP only;
//   - client_id becomes deployment_tag when it is a valid tag in lower case, and is dropped
//     otherwise; profiling is kept.
//
// A level the user already chose is never changed.
func MigrateTelemetryValues(values map[string]any) (map[string]any, bool) {
	if !hasLegacyTelemetryKey(values) {
		return values, false
	}

	migrated := make(map[string]any, len(values))
	for key, value := range values {
		migrated[key] = value
	}
	for _, key := range legacyTelemetryKeys {
		delete(migrated, key)
	}
	if _, chosen := values[telemetryLevel]; !chosen {
		migrateTelemetryLevel(values, migrated)
	}
	if _, set := values[telemetryDeploymentTag]; !set {
		id, _ := values["client_id"].(string)
		if tag := strings.ToLower(id); tag != "" && telemetry.IsValidDeploymentTag(tag) {
			migrated[telemetryDeploymentTag] = tag
		}
	}
	return migrated, true
}

func hasLegacyTelemetryKey(values map[string]any) bool {
	for _, key := range legacyTelemetryKeys {
		if _, ok := values[key]; ok {
			return true
		}
	}
	return false
}

// migrateTelemetryLevel sets the level, and with level all the endpoint and its header,
// from the old master switch and OTLP settings.
func migrateTelemetryLevel(values, migrated map[string]any) {
	enabled, _ := values["enabled"].(bool)
	endpoint, _ := values["endpoint_otlp"].(string)
	if !enabled || endpoint == "" {
		migrated[telemetryLevel] = string(privacy.LevelLocal)
		return
	}
	migrated[telemetryLevel] = string(privacy.LevelAll)
	if _, set := values[telemetryEndpoint]; !set {
		migrated[telemetryEndpoint] = endpoint
	}
	header, _ := values["auth_header"].(string)
	value, _ := values["auth_value"].(string)
	formatted := telemetry.FormatEndpointHeader(header, value)
	if _, set := values[telemetryEndpointHeader]; set || formatted == "" {
		return
	}
	if _, _, err := telemetry.ParseEndpointHeader(formatted); err == nil {
		migrated[telemetryEndpointHeader] = formatted
	}
}

// RetiredCredentials are the stored credentials of settings that are no longer
// defined, by category. The settings store scrubs their bytes when the migration
// drops them.
func RetiredCredentials() map[string][]string {
	return map[string][]string{
		Telemetry.ID: {"auth_value", "otlp_logs_auth_value", "loki_auth_value"},
	}
}
