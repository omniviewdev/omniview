package resource

import (
	"sync"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

// graphPageWindow is a server-mode window as Wails builds it: it names its page, and its close event never fires.
type graphPageWindow struct {
	application.Window
	id     uint
	client string
}

func (w *graphPageWindow) ID() uint         { return w.id }
func (w *graphPageWindow) ClientID() string { return w.client }
func (w *graphPageWindow) OnWindowEvent(events.WindowEventType, func(*application.WindowEvent)) func() {
	return func() {}
}

type graphPages struct {
	mu   sync.Mutex
	open map[string]application.Window
}

func (p *graphPages) set(client string, window application.Window) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.open[client] = window
}
func (p *graphPages) window(client string) application.Window {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.open[client]
}
