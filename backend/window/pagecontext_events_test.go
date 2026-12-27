package window

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"github.com/omniviewdev/omniview/backend/pkg/agentcontext"
)

// eventWindow is a window that the test tells what Wails would.
type eventWindow struct {
	application.Window
	handlers map[events.WindowEventType][]func(*application.WindowEvent)
}

func (w *eventWindow) OnWindowEvent(event events.WindowEventType, fn func(*application.WindowEvent)) func() {
	w.handlers[event] = append(w.handlers[event], fn)
	return func() {}
}

func (w *eventWindow) emit(event events.WindowEventType) {
	for _, fn := range w.handlers[event] {
		fn(nil)
	}
}

func wiredMain(t *testing.T) (*testHarness, *eventWindow, func() []agentcontext.Workspace) {
	t.Helper()
	h := newTestHarness(t, "", time.Second)
	window := &eventWindow{handlers: map[events.WindowEventType][]func(*application.WindowEvent){}}
	wireFocusAndVisibility(window, MainWindowName, h.service)
	return h, window, Workspaces(h.service).Workspaces
}

// macOS tells a window that another one covers, or that is on another Space, the same as one that was ordered out: the
// person still has the page open, and reads it beside a terminal in front of it.
func TestAWindowThatIsOnlyCoveredIsStillTheOneThePersonHasOpen(t *testing.T) {
	_, window, workspaces := wiredMain(t)

	window.emit(events.Common.WindowHide)

	require.Equal(t, []agentcontext.Workspace{shown(MainWindowName)}, workspaces())
}

func TestAWindowThatThePersonPutsAwayIsNotVisible(t *testing.T) {
	away := []agentcontext.Workspace{{Name: MainWindowName, Visible: false}}
	for name, c := range map[string]struct{ put, back events.WindowEventType }{
		"minimised":                {events.Common.WindowMinimise, events.Common.WindowUnMinimise},
		"minimised, then restored": {events.Common.WindowMinimise, events.Common.WindowRestore},
		"hidden on Windows":        {events.Windows.WindowHide, events.Common.WindowShow},
		"minimised, then focused":  {events.Common.WindowMinimise, events.Common.WindowFocus},
	} {
		t.Run(name, func(t *testing.T) {
			_, window, workspaces := wiredMain(t)

			window.emit(c.put)
			require.Equal(t, away, workspaces())
			// What covers and uncovers it meanwhile says nothing.
			window.emit(events.Common.WindowHide)
			require.Equal(t, away, workspaces())
			window.emit(c.back)
			require.Equal(t, []agentcontext.Workspace{shown(MainWindowName)}, workspaces())
		})
	}
}

// Command H hides every window of the application and tells no window that it was put away.
func TestAnApplicationThatThePersonHidesHasNoVisibleWindow(t *testing.T) {
	h, window, workspaces := wiredMain(t)
	listeners := map[events.ApplicationEventType]func(*application.ApplicationEvent){}
	watchApplicationHide(func(event events.ApplicationEventType, fn func(*application.ApplicationEvent)) func() {
		listeners[event] = fn
		return func() {}
	}, h.service)
	changes := 0
	Observe(h.service, func() { changes++ }, func(string) {})
	second, err := h.service.Open(OpenRequest{Kind: KindWorkspace})
	require.NoError(t, err)
	changes = 0

	listeners[events.Mac.ApplicationDidHide](nil)
	require.Positive(t, changes)
	require.Equal(t, []agentcontext.Workspace{{Name: second}, {Name: MainWindowName}}, workspaces())
	listeners[events.Mac.ApplicationDidUnhide](nil)
	require.Equal(t, []agentcontext.Workspace{shown(second), shown(MainWindowName)}, workspaces())

	// A window that was put away before stays so.
	window.emit(events.Common.WindowMinimise)
	listeners[events.Mac.ApplicationDidHide](nil)
	listeners[events.Mac.ApplicationDidUnhide](nil)
	require.Equal(t, []agentcontext.Workspace{shown(second), {Name: MainWindowName}}, workspaces())
}
