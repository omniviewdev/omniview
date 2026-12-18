package telemetry

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/reveal"
)

//nolint:gochecknoinits // Wails discovers event types only from direct RegisterEvent calls, which it asks to be made in init functions.
func init() {
	application.RegisterEvent[LevelState](LevelEvent)
}

const maxConcurrentFrontendExports = 16

// TelemetryBinding exposes telemetry operations to the Wails frontend.
type TelemetryBinding struct {
	svc             *Service
	frontendExports chan struct{}
	frontendHTTP    *http.Client
	// revealer shows the diagnostics folder in the file manager (OpenDiagnosticsFolder).
	revealer *reveal.Revealer
}

// NewTelemetryBinding creates a binding backed by the given telemetry Service.
func NewTelemetryBinding(svc *Service) *TelemetryBinding {
	return &TelemetryBinding{
		svc:             svc,
		frontendExports: make(chan struct{}, maxConcurrentFrontendExports),
		frontendHTTP: &http.Client{CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		}},
		revealer: reveal.New(),
	}
}

// errFrontendSpansRequired rejects payloads that are not a span batch. The old
// envelope with free-text logs, errors and measurements is no longer accepted:
// page script could use it to write arbitrary text to the shipping logger and
// raw error text and stack traces to spans.
var errFrontendSpansRequired = errors.New("frontend telemetry payload must contain spans")

// IngestFrontendSignals accepts a JSON payload from the frontend containing a
// batch of spans, validated against the frontend span schema.
func (b *TelemetryBinding) IngestFrontendSignals(payload string) error {
	if len(payload) > maxFrontendPayload {
		return errors.New("frontend telemetry payload too large")
	}
	var envelope struct {
		Spans json.RawMessage `json:"spans"`
	}
	if err := json.Unmarshal([]byte(payload), &envelope); err != nil {
		return err
	}
	if envelope.Spans == nil {
		return errFrontendSpansRequired
	}
	return b.ingestFrontendSpans(envelope.Spans)
}

// Level returns the effective consent level, which LevelEvent carries again on
// each change, for a page that loads after the level was first published.
func (b *TelemetryBinding) Level() LevelState {
	return b.svc.Config().Level()
}
