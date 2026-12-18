package telemetry

import (
	"sync"

	"github.com/wailsapp/wails/v3/pkg/application"
	"go.opentelemetry.io/otel/sdk/resource"

	"github.com/omniviewdev/omniview/backend/pkg/reveal"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/registry"
)

//nolint:gochecknoinits // Wails discovers event types only from direct RegisterEvent calls, which it asks to be made in init functions.
func init() {
	application.RegisterEvent[LevelState](LevelEvent)
}

// TelemetryBinding exposes telemetry operations to the Wails frontend.
type TelemetryBinding struct {
	svc *Service
	// ingestSlots bounds concurrent IngestFrontend calls; the page keeps one batch in flight
	// per window.
	ingestSlots chan struct{}

	resMu sync.Mutex
	// resFor is the host resource frontendRes was derived from.
	resFor      *resource.Resource
	frontendRes *resource.Resource
	// revealer shows the diagnostics folder in the file manager (OpenDiagnosticsFolder).
	revealer *reveal.Revealer
	// pageName says which declared metric and event names the page may record; nil means
	// frontendPageName. Tests set it to use the host's declarations.
	pageName func(sig registry.Signal, name string) bool
}

// NewTelemetryBinding creates a binding backed by the given telemetry Service.
func NewTelemetryBinding(svc *Service) *TelemetryBinding {
	return &TelemetryBinding{
		svc:         svc,
		ingestSlots: make(chan struct{}, maxConcurrentFrontendIngest),
		resMu:       sync.Mutex{},
		resFor:      nil,
		frontendRes: nil,
		revealer:    reveal.New(),
		pageName:    frontendPageName,
	}
}

// Level returns the effective consent level, which LevelEvent carries again on
// each change, for a page that loads after the level was first published.
func (b *TelemetryBinding) Level() LevelState {
	return b.svc.Config().Level()
}
