package telemetry

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/wailsapp/wails/v3/pkg/application"
)

// eventWindow is a Wails window that only takes page events.
type eventWindow struct {
	application.Window // nil: any other method panics

	dispatched []*application.CustomEvent
}

func (w *eventWindow) DispatchWailsEvent(e *application.CustomEvent) {
	w.dispatched = append(w.dispatched, e)
}

func TestWailsHeartbeatWindowPingsOnlyItsOwnPage(t *testing.T) {
	native := &eventWindow{Window: nil, dispatched: nil}
	NewWailsHeartbeatWindow(native).Ping(Ping{Seq: 7, HostMonoNs: 42})
	if assert.Len(t, native.dispatched, 1) {
		assert.Equal(t, PingEvent, native.dispatched[0].Name)
		assert.Equal(t, Ping{Seq: 7, HostMonoNs: 42}, native.dispatched[0].Data)
	}
}
