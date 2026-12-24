package main

import (
	"context"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

// closeSettle is how long after a window starts closing its visibility is read again, once
// Wails has destroyed it.
const closeSettle = time.Second

// windowVisibility tells the stall detectors whether any window is on screen (plans/06 section
// 2.4): they pause while none is. It reads each window's visibility from the window itself
// after any show, hide, minimise or restore, so an event a hidden window gets (Linux maps
// WindowLoadFinished to WindowShow) does not count as a show. It can also tell one window's own
// visibility, the main window's for the IPC heartbeat (plans/04 section 2.4), from the same
// reads.
type windowVisibility struct {
	all func() []application.Window
	set func(visible bool)
	// main is the window whose own visibility setMain hears after each read; nil when none is
	// followed. followMain sets both before run starts.
	main    application.Window
	setMain func(visible bool)
	poke    chan struct{}
}

func newWindowVisibility(all func() []application.Window, set func(visible bool)) *windowVisibility {
	return &windowVisibility{all: all, set: set, main: nil, setMain: nil, poke: make(chan struct{}, 1)}
}

// followMain also tells set, after each read, whether window is on screen: it is one of the
// windows and neither hidden nor minimised. Call it before run, with a window that watch
// follows.
func (v *windowVisibility) followMain(window application.Window, set func(visible bool)) {
	v.main, v.setMain = window, set
}

// watch follows a window's visibility changes.
func (v *windowVisibility) watch(window application.Window) {
	for _, event := range []events.WindowEventType{
		events.Common.WindowShow, events.Common.WindowHide, events.Common.WindowMinimise,
		events.Common.WindowUnMinimise, events.Common.WindowRestore,
	} {
		window.OnWindowEvent(event, func(_ *application.WindowEvent) { v.changed() })
	}
	window.OnWindowEvent(events.Common.WindowClosing, func(_ *application.WindowEvent) {
		time.AfterFunc(closeSettle, v.changed)
	})
}

func (v *windowVisibility) changed() {
	select {
	case v.poke <- struct{}{}:
	default: // a read is already due
	}
}

// run reads the windows' visibility after each change until ctx ends. A change before run
// starts is read when it starts.
func (v *windowVisibility) run(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-v.poke:
			windows := v.all()
			v.set(anyWindowVisible(windows))
			if v.setMain != nil {
				v.setMain(windowOnScreen(v.main, windows))
			}
		}
	}
}

func anyWindowVisible(windows []application.Window) bool {
	for _, window := range windows {
		if onScreen(window) {
			return true
		}
	}
	return false
}

// windowOnScreen reports whether window is one of windows (a window Wails has destroyed is not)
// and on screen.
func windowOnScreen(window application.Window, windows []application.Window) bool {
	for _, w := range windows {
		if w == window {
			return onScreen(w)
		}
	}
	return false
}

func onScreen(window application.Window) bool {
	return window.IsVisible() && !window.IsMinimised()
}
