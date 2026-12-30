package crashsend

import (
	"context"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// NoticeEvent is the page event that carries a [Notice] to the main window.
const NoticeEvent = "crash/notice"

// The kinds of [Notice] (plans/05 section 2.5). The page words each one.
const (
	// NoticeQuit: the level shares nothing (off, local), or this build has nowhere to send it. "Omniview quit unexpectedly last
	// time." [Report a problem…] [Dismiss].
	NoticeQuit = "quit"
	// NoticeAsk: crash reports may be shared and auto-send is off. "Send a crash report?" [Review…] [Send] [Don't send].
	NoticeAsk = "ask"
	// NoticeLoop: three host crashes within ten minutes of their start. [Start without plugins] [Report a problem…] [Dismiss]. It
	// shows at every level, and is the only notice auto-send leaves.
	NoticeLoop = "loop"
)

// Notice is what the host tells the page about the crash reports of earlier launches. It carries the kind, how many reports,
// and their ids, newest first, and no text of a report; the page words the notice.
type Notice struct {
	Kind  string   `json:"kind"`
	Count int      `json:"count"`
	IDs   []string `json:"ids"`
}

//nolint:gochecknoinits // Wails discovers event types only from direct RegisterEvent calls, which it asks to be made in init functions.
func init() {
	application.RegisterEvent[Notice](NoticeEvent)
}

// sendTimeout bounds one Send from the page: a registration and an upload.
const sendTimeout = 2 * requestTimeout

// Binding is the part of the service the page calls. It is the one value registered as a Wails service, so that the
// service's own start-up methods stay out of the bindings.
type Binding struct{ svc *Service }

// NewBinding wraps svc.
func NewBinding(svc *Service) *Binding { return &Binding{svc: svc} }

// Pending returns the open notice, or one with an empty kind. A page that loaded after the event asks for it.
func (b *Binding) Pending() Notice { return b.svc.Pending() }

// Send uploads the summaries of the reports the open notice names and ids lists, within the client limits.
func (b *Binding) Send(ids []string) (Result, error) {
	ctx, cancel := context.WithTimeout(context.Background(), sendTimeout)
	defer cancel()
	return b.svc.Send(ctx, ids)
}

// Dismiss removes the reports the open notice names and ids lists, unsent.
func (b *Binding) Dismiss(ids []string) error { return b.svc.Dismiss(ids) }

// Acknowledge closes the open notice and keeps its reports.
func (b *Binding) Acknowledge() { b.svc.Acknowledge() }

// StartWithoutPlugins makes the next launch start with no plugins, once.
func (b *Binding) StartWithoutPlugins() error { return b.svc.StartWithoutPlugins() }
