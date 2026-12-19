package telemetry

import (
	"sync"
	"sync/atomic"

	"github.com/wailsapp/wails/v3/pkg/application"
	"go.opentelemetry.io/otel/sdk/resource"

	"github.com/omniviewdev/omniview/backend/pkg/reveal"
	"github.com/omniviewdev/omniview/internal/telemetry/capture"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/registry"
)

//nolint:gochecknoinits // Wails discovers event types only from direct RegisterEvent calls, which it asks to be made in init functions.
func init() {
	application.RegisterEvent[LevelState](LevelEvent)
	application.RegisterEvent[Ping](PingEvent)
	application.RegisterEvent[WebviewNotice](WebviewNoticeEvent)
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
	// plugins is the host's view of what each loaded plugin's manifest lets its page record
	// (WirePluginUITelemetry).
	plugins pluginCache
	// slowness takes the captures of Report slowness (WireSlowness); nil until set.
	slowness atomic.Pointer[capture.Service]
	// consent is the identity store the consent sheet records its answer in (wails_consent.go).
	consent consentStore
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
		plugins:     pluginCache{source: nil, mu: sync.Mutex{}, entries: nil},
		slowness:    atomic.Pointer[capture.Service]{},
		consent:     consentStore{mu: sync.Mutex{}, store: nil},
	}
}

// Pong answers the heartbeat's ping numbered seq (PingEvent); pageVisible says whether the
// page was visible when it answered. The host records the round trip; a pong of an unknown or
// too old ping, or while the level is off, is discarded (heartbeat.go).
func (b *TelemetryBinding) Pong(seq uint64, pageVisible bool) {
	b.svc.heartbeat.Load().Pong(seq, pageVisible)
}

// Level returns the effective consent level, which LevelEvent carries again on
// each change, for a page that loads after the level was first published.
func (b *TelemetryBinding) Level() LevelState {
	return b.svc.Config().Level()
}
