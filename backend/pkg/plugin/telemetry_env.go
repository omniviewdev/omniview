package plugin

import (
	"github.com/omniviewdev/omniview/internal/telemetry"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/privacy"
)

// TelemetryEnv is what a plugin process is told about telemetry: the level, and where to send when it may send.
func TelemetryEnv(svc *telemetry.Service, id string) (TelemetryEnvConfig, error) {
	cfg := svc.Config()
	level := cfg.Level().Level
	logLevel := ""
	if cfg.Exporting() && cfg.LogsShip {
		logLevel = cfg.LogsShipLevel
	}
	var disabled TelemetryEnvConfig
	disabled.Level = level
	disabled.LogLevel = logLevel
	// A plugin sends its telemetry to the host's loopback receiver only; the hub there applies
	// consent and the upload policy. Without a hub, or at level off, the plugin sends nothing.
	if svc.Hub() == nil || privacy.Level(level) == privacy.LevelOff {
		return disabled, nil
	}
	receiver, err := svc.StartPluginReceiver(id)
	if err != nil {
		var failed TelemetryEnvConfig
		return failed, err
	}
	env := TelemetryEnvConfig{
		Level:        level,
		Enabled:      true,
		OTLPEndpoint: receiver.TracesEndpoint,
		AuthToken:    receiver.Token,
		ClientID:     svc.ClientID(),
		Profiling:    cfg.Profiling,
		Cleanup:      receiver.Close,
		LogLevel:     logLevel,

		PyroscopeEndpoint: "",
	}
	if cfg.Profiling {
		env.PyroscopeEndpoint = receiver.ProfilesEndpoint
	}
	return env, nil
}
