package telemetry

import (
	"slices"

	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/privacy"
)

// Accepted log level names.
const (
	levelDebug = "debug"
	levelInfo  = "info"
	levelWarn  = "warn"
	levelError = "error"
)

// validLogLevels returns the single canonical, ordered list of accepted log levels.
func validLogLevels() []string {
	return []string{levelDebug, levelInfo, levelWarn, levelError}
}

// GetValidLogLevels returns a copy of the accepted log level strings.
func GetValidLogLevels() []string {
	return validLogLevels()
}

// IsValidLogLevel reports whether s is a recognized log level.
func IsValidLogLevel(s string) bool {
	return slices.Contains(validLogLevels(), s)
}

// Config holds all telemetry-related configuration.
// AuthHeader/AuthValue are set at runtime via the settings UI, never at build time.
type Config struct {
	// UserLevel is the consent level from the user's settings; empty means
	// [privacy.DefaultLevel]. Level gives the effective level.
	UserLevel privacy.Level
	// LevelInputs are the environment and machine policy the effective level is
	// resolved with; the zero value has neither.
	LevelInputs       LevelInputs
	ClientID          string
	Traces            bool
	Metrics           bool
	LogsShip          bool
	LogsShipLevel     string
	Profiling         bool
	OTLPEndpoint      string
	LogFormat         string
	OTLPLogEndpoint   string
	OTLPLogAuthHeader string
	OTLPLogAuthValue  string
	OTLPLogTenantID   string
	LokiEndpoint      string
	LokiTenantID      string
	LokiAuthHeader    string
	LokiAuthValue     string
	PyroscopeEndpoint string
	AuthHeader        string
	AuthValue         string
}

// DefaultConfig returns sensible defaults based on whether the app is running
// in development mode or production mode.
//
// Release builds carry no collector or Pyroscope endpoint. Nothing is sent
// anywhere unless the user sets an endpoint themselves; the hosted path comes
// back through the ingest gateway.
func DefaultConfig(isDev bool) Config {
	if isDev {
		return Config{
			UserLevel:         privacy.DefaultLevel,
			Traces:            true,
			Metrics:           true,
			LogsShip:          true,
			LogsShipLevel:     levelDebug,
			LogFormat:         "otlp",
			Profiling:         true,
			OTLPEndpoint:      "localhost:4318",
			PyroscopeEndpoint: "localhost:4040",
			AuthHeader:        "",
			AuthValue:         "",
		}
	}
	return Config{
		UserLevel:         privacy.DefaultLevel,
		Traces:            true,
		Metrics:           true,
		LogsShip:          true,
		LogsShipLevel:     levelWarn,
		LogFormat:         "otlp",
		Profiling:         false,
		OTLPEndpoint:      "",
		PyroscopeEndpoint: "",
		AuthHeader:        "",
		AuthValue:         "",
	}
}

// WithSettings returns a copy of c with the values of the "telemetry" settings
// category overlaid. Keys that are missing or have the wrong type are ignored.
func (c Config) WithSettings(vals map[string]any) Config {
	if v, ok := vals["client_id"].(string); ok {
		c.ClientID = v
	}
	if v, ok := vals["enabled"].(bool); ok {
		c.UserLevel = levelFromEnabled(v)
	}
	if v, ok := vals["traces"].(bool); ok {
		c.Traces = v
	}
	if v, ok := vals["metrics"].(bool); ok {
		c.Metrics = v
	}
	if v, ok := vals["logs_ship"].(bool); ok {
		c.LogsShip = v
	}
	if v, ok := vals["logs_ship_level"].(string); ok {
		c.LogsShipLevel = v
	}
	if v, ok := vals["profiling"].(bool); ok {
		c.Profiling = v
	}
	if v, ok := vals["endpoint_otlp"].(string); ok {
		c.OTLPEndpoint = v
	}
	if v, ok := vals["logs_format"].(string); ok {
		c.LogFormat = v
	}
	if v, ok := vals["endpoint_otlp_logs"].(string); ok {
		c.OTLPLogEndpoint = v
	}
	if v, ok := vals["otlp_logs_auth_header"].(string); ok {
		c.OTLPLogAuthHeader = v
	}
	if v, ok := vals["otlp_logs_auth_value"].(string); ok {
		c.OTLPLogAuthValue = v
	}
	if v, ok := vals["otlp_logs_tenant_id"].(string); ok {
		c.OTLPLogTenantID = v
	}
	if v, ok := vals["endpoint_loki"].(string); ok {
		c.LokiEndpoint = v
	}
	if v, ok := vals["loki_tenant_id"].(string); ok {
		c.LokiTenantID = v
	}
	if v, ok := vals["loki_auth_header"].(string); ok {
		c.LokiAuthHeader = v
	}
	if v, ok := vals["loki_auth_value"].(string); ok {
		c.LokiAuthValue = v
	}
	if v, ok := vals["endpoint_pyroscope"].(string); ok {
		c.PyroscopeEndpoint = v
	}
	if v, ok := vals["auth_header"].(string); ok {
		c.AuthHeader = v
	}
	if v, ok := vals["auth_value"].(string); ok {
		c.AuthValue = v
	}
	return c
}

// levelFromEnabled maps the old master switch to a consent level until the
// settings carry a level (plan 01 §2.3): on keeps the user's exporters at all,
// off records locally and uploads nothing.
func levelFromEnabled(enabled bool) privacy.Level {
	if enabled {
		return privacy.LevelAll
	}
	return privacy.LevelLocal
}

// Level resolves the effective consent level.
func (c Config) Level() LevelState {
	return ResolveLevel(c.UserLevel, c.LevelInputs)
}

// Exporting reports whether the exporters configured in settings may send. They
// send to endpoints the user set, so they need the user's own choice of all as
// well as an effective level of all: a policy that locks the level never turns
// them on.
func (c Config) Exporting() bool {
	return c.UserLevel.AtLeast(privacy.LevelAll) && privacy.Level(c.Level().Level).AtLeast(privacy.LevelAll)
}
