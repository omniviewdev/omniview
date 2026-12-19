package telemetry

import (
	"maps"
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
	// CrashAutoSend is telemetry.crash_auto_send: send crash summaries after a crash without asking, at level crash and above.
	CrashAutoSend bool
	// EndpointHeaders are the headers the machine policy sends with every request to its endpoint.
	EndpointHeaders map[string]string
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
// category overlaid (plan 01 §2.3). Keys that are missing or have the wrong type
// are ignored, and so is a level or header the settings would not accept. The
// consent level decides which signals may leave the machine; the per-signal
// fields keep their defaults.
func (c Config) WithSettings(vals map[string]any) Config {
	if v, ok := vals["level"].(string); ok {
		if level, err := privacy.ParseLevel(v); err == nil {
			c.UserLevel = level
		}
	}
	if v, ok := vals["deployment_tag"].(string); ok {
		c.ClientID = v
	}
	if v, ok := vals["profiling"].(bool); ok {
		c.Profiling = v
	}
	if v, ok := vals["crash_auto_send"].(bool); ok {
		c.CrashAutoSend = v
	}
	if v, ok := vals["endpoint"].(string); ok {
		c.OTLPEndpoint = v
	}
	if v, ok := vals["endpoint_header"].(string); ok {
		if name, value, err := ParseEndpointHeader(v); err == nil {
			c.AuthHeader, c.AuthValue = name, value
		}
	}
	return c.withPolicy()
}

// WithInputs returns a copy of c resolved with the given environment and machine policy.
func (c Config) WithInputs(in LevelInputs) Config {
	c.LevelInputs = in
	return c.withPolicy()
}

// withPolicy applies what the machine policy fixes outside the level (plan 01 §2.1). A policy endpoint replaces every
// other upload destination, with its own headers, so nothing the user or a build default set can receive data. A policy
// that turns profiling off turns it off. Settings overlay the config first, so the policy has the last word.
func (c Config) withPolicy() Config {
	p := c.LevelInputs.Policy
	if p == nil {
		return c
	}
	if !p.Profiling {
		c.Profiling = false
	}
	if p.Endpoint != "" {
		c.OTLPEndpoint, c.AuthHeader, c.AuthValue, c.EndpointHeaders = p.Endpoint, "", "", p.EndpointHeaders
		c.OTLPLogEndpoint, c.OTLPLogAuthHeader, c.OTLPLogAuthValue, c.OTLPLogTenantID = "", "", "", ""
		c.LogFormat, c.LokiEndpoint, c.LokiTenantID, c.LokiAuthHeader, c.LokiAuthValue = "otlp", "", "", "", ""
		c.PyroscopeEndpoint = ""
	}
	return c
}

// CrashSend resolves how crash summaries leave the machine. The machine policy's crashAutoSend wins over the person's
// telemetry.crash_auto_send. It returns (never, auto): never means no upload and no Send button, always means upload without asking, ask means
// the person is asked. Without a policy value the setting decides.
func (c Config) CrashSend() (bool, bool) {
	if p := c.LevelInputs.Policy; p != nil {
		switch p.CrashAutoSend {
		case CrashAutoSendNever:
			return true, false
		case CrashAutoSendAlways:
			return false, true
		case CrashAutoSendAsk:
			return false, false
		}
	}
	return false, c.CrashAutoSend
}

// policyEndpoint reports whether the machine policy sets the upload endpoint.
func (c Config) policyEndpoint() bool {
	return c.LevelInputs.Policy != nil && c.LevelInputs.Policy.Endpoint != ""
}

// endpointHeaders are the headers sent with every request to OTLPEndpoint.
func (c Config) endpointHeaders() map[string]string {
	headers := authHeaders(c.AuthHeader, c.AuthValue)
	if len(c.EndpointHeaders) == 0 {
		return headers
	}
	if headers == nil {
		headers = make(map[string]string, len(c.EndpointHeaders))
	}
	maps.Copy(headers, c.EndpointHeaders)
	return headers
}

// authHeaders is the one header of a name and value setting, or nil when either is empty.
func authHeaders(name, value string) map[string]string {
	if name == "" || value == "" {
		return nil
	}
	return map[string]string{name: value}
}

// sharesPerformance reports whether the effective level allows performance data, which is the level all.
func (c Config) sharesPerformance() bool {
	return privacy.Level(c.Level().Level).AtLeast(privacy.LevelAll)
}

func (c Config) metricsOn() bool { return c.Metrics && c.sharesPerformance() }
func (c Config) logsOn() bool    { return c.LogsShip && c.sharesPerformance() }

// Level resolves the effective consent level.
func (c Config) Level() LevelState {
	return ResolveLevel(c.UserLevel, c.LevelInputs)
}

// Exporting reports whether the exporters configured in settings may send. They
// send to endpoints the user set, so they need the user's own choice of all as
// well as an effective level of all: a policy that locks the level never turns
// them on. The endpoint of a machine policy is the administrator's own, so it
// needs only an effective level of error or more; metrics and logs wait for all.
func (c Config) Exporting() bool {
	if c.policyEndpoint() {
		return privacy.Level(c.Level().Level).AtLeast(privacy.LevelError)
	}
	return c.UserLevel.AtLeast(privacy.LevelAll) && privacy.Level(c.Level().Level).AtLeast(privacy.LevelAll)
}
