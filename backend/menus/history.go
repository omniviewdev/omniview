package menus

import (
	"sync"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	windowservice "github.com/omniviewdev/omniview/backend/window"
)

// EventHistory is what a page says of the tab it shows, when it starts and at each change (ui-next/plugins/host/PluginHost.tsx).
const EventHistory = "window/history"

// History is where the tab that a window shows can go.
type History struct {
	Back    bool `json:"back"`
	Forward bool `json:"forward"`
}

const (
	commandBack    = "host.tab.back"
	commandForward = "host.tab.forward"
)

// goCommands: no accelerator, so the menu shows no key. The page is given a key first and the menu gets what it leaves: with an
// accelerator, Cmd+[ in a terminal would go back.
func goCommands() []commandRow {
	return []commandRow{
		{label: "Back", id: commandBack, legacy: ""},
		{label: "Forward", id: commandForward, legacy: ""},
	}
}

// histories is what every window said last.
type histories struct {
	mu      sync.Mutex
	windows map[string]History
}

func newHistories() *histories {
	return &histories{mu: sync.Mutex{}, windows: map[string]History{}}
}

func (h *histories) said(window string, history History) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.windows[window] = history
}

// show dims Back and Forward by what the window in front said: a window that said nothing (Settings, or none) goes nowhere.
func (h *histories) show(follow *follower, front string) {
	h.mu.Lock()
	history := h.windows[front]
	h.mu.Unlock()
	for _, followed := range follow.items {
		switch followed.command {
		case commandBack:
			followed.item.SetEnabled(history.Back)
		case commandForward:
			followed.item.SetEnabled(history.Forward)
		}
	}
}

// followHistory runs show, on the main thread, each time a window says where it can go or another comes to the front. It is for
// macOS, whose one menu bar is that of the window in front.
func followHistory(app *application.App, mainWindow *application.WebviewWindow, all *histories, show func()) {
	later := func() { application.InvokeAsync(show) }
	app.Event.On(EventHistory, func(event *application.CustomEvent) {
		if history, ok := event.Data.(History); ok {
			all.said(event.Sender, history)
			later()
		}
	})
	watch := func(window application.Window) {
		window.OnWindowEvent(events.Common.WindowFocus, func(*application.WindowEvent) { later() })
		window.OnWindowEvent(events.Common.WindowLostFocus, func(*application.WindowEvent) { later() })
	}
	watch(mainWindow)
	app.Window.OnCreate(watch)
}

// frontName is the name of the window in front, or "" with none.
func frontName(app *application.App) string {
	if window := windowservice.InFront(app); window != nil {
		return window.Name()
	}
	return ""
}
