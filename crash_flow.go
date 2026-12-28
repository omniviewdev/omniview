package main

import (
	"os"

	"github.com/omniviewdev/omniview/internal/telemetry"
	"github.com/omniviewdev/omniview/internal/telemetry/crashsend"
	telemetryidentity "github.com/omniviewdev/omniview/internal/telemetry/hub/identity"
	"github.com/omniviewdev/omniview/internal/telemetry/sent"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/privacy"
)

// crashGateway is where crash reports go: the build's address, or OMNIVIEW_INGEST_URL for a local run; empty where nothing is uploaded.
// Nothing is when the machine policy says never, names a collector of its own (uploads go there and nowhere else), or cannot be read.
func crashGateway(policy *telemetry.Policy, policyErr error) string {
	if p := policy.Get(); policyErr != nil || p.Endpoint != "" || p.CrashAutoSend == telemetry.CrashAutoSendNever {
		return ""
	}
	if gateway := os.Getenv(crashsend.GatewayEnv); gateway != "" {
		return gateway
	}
	return crashsend.DefaultGatewayURL
}

// newCrashFlow builds the next-start crash flow (plans/05 section 2.5) over the host's telemetry service. telemetryDir is
// <state>/telemetry and crashDir the host's crash directory. gateway is [crashGateway]; without one nothing is uploaded.
func newCrashFlow(svc *telemetry.Service, telemetryDir, crashDir, gateway string) *crashsend.Service {
	var store crashsend.Identity
	if s, err := svc.Identity(); err == nil {
		store = s
	} else {
		// No identity, no upload: the flow keeps announcing, and never sends.
		gateway = ""
	}
	return crashsend.New(crashsend.Options{
		CrashDir: crashDir,
		Dir:      telemetryDir,
		Session:  telemetryidentity.SessionID(),
		Gateway:  gateway,
		Identity: store,
		Settings: func() crashsend.Settings {
			cfg := svc.Config()
			state := cfg.Level()
			never, auto := cfg.CrashSend()
			return crashsend.Settings{Level: privacy.Level(state.Level), Source: levelSource(state.Source), AutoSend: auto, Never: never}
		},
		Ledger:  func() *sent.Ledger { return svc.SentLedger() },
		WebView: telemetry.WebviewEngine(),
		Client:  nil,
		Now:     nil,
		Collect: nil,
		Remove:  nil,
	})
}

// levelSource maps what decided the effective level to the identity state's name for it.
func levelSource(source string) telemetryidentity.LevelSource {
	switch source {
	case telemetry.LevelSourcePolicy:
		return telemetryidentity.SourcePolicy
	case telemetry.LevelSourceEnv:
		return telemetryidentity.SourceEnv
	default:
		return telemetryidentity.SourceUser
	}
}
