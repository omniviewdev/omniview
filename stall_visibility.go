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
// WindowLoadFinished to WindowShow) does not count as a show.
type windowVisibility struct {
	all  func() []application.Window
	set  func(visible bool)
	poke chan struct{}
}

func newWindowVisibility(all func() []application.Window, set func(visible bool)) *windowVisibility {
	return &windowVisibility{all: all, set: set, poke: make(chan struct{}, 1)}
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
			v.set(anyWindowVisible(v.all()))
		}
	}
}

func anyWindowVisible(windows []application.Window) bool {
	for _, window := range windows {
		if window.IsVisible() && !window.IsMinimised() {
			return true
		}
	}
	return false
}
