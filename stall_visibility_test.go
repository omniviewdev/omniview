package main

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

type visibilityTestWindow struct {
	application.Window
	mu        sync.Mutex
	visible   bool
	minimised bool
	listeners map[events.WindowEventType][]func(*application.WindowEvent)
}

func (w *visibilityTestWindow) OnWindowEvent(event events.WindowEventType, fn func(*application.WindowEvent)) func() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.listeners == nil {
		w.listeners = map[events.WindowEventType][]func(*application.WindowEvent){}
	}
	w.listeners[event] = append(w.listeners[event], fn)
	return func() {}
}

func (w *visibilityTestWindow) IsVisible() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.visible
}

func (w *visibilityTestWindow) IsMinimised() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.minimised
}

// change sets the window's state and sends event, as Wails would.
func (w *visibilityTestWindow) change(event events.WindowEventType, visible, minimised bool) {
	w.mu.Lock()
	w.visible, w.minimised = visible, minimised
	listeners := w.listeners[event]
	w.mu.Unlock()
	for _, fn := range listeners {
		fn(nil)
	}
}

func TestWindowVisibilityFollowsTheWindows(t *testing.T) {
	main, settings := &visibilityTestWindow{}, &visibilityTestWindow{}
	seen := make(chan bool, 16)
	v := newWindowVisibility(func() []application.Window { return []application.Window{main, settings} },
		func(visible bool) { seen <- visible })
	v.watch(main)
	v.watch(settings)
	next := func() bool {
		t.Helper()
		select {
		case got := <-seen:
			return got
		case <-time.After(5 * time.Second):
			t.Fatal("no visibility read")
			return false
		}
	}

	// A show while the window is still hidden (Linux sends one from WindowLoadFinished) is
	// read before run starts, and as what the window says.
	main.change(events.Common.WindowShow, false, false)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go v.run(ctx)
	require.False(t, next(), "a show event for a hidden window is not a show")

	main.change(events.Common.WindowShow, true, false)
	require.True(t, next())
	main.change(events.Common.WindowMinimise, true, true)
	require.False(t, next(), "a minimised window is not on screen")
	settings.change(events.Common.WindowShow, true, false)
	require.True(t, next(), "another window on screen counts")
	settings.change(events.Common.WindowHide, false, false)
	require.False(t, next())
	main.change(events.Common.WindowRestore, true, false)
	require.True(t, next())
}

// The main window's own visibility, for the IPC heartbeat, comes from the same reads: another
// window on screen does not make the main window visible, and a main window no longer among the
// windows is not on screen.
func TestWindowVisibilityFollowsTheMainWindow(t *testing.T) {
	main, settings := &visibilityTestWindow{}, &visibilityTestWindow{}
	var listed sync.Mutex
	windows := []application.Window{main, settings}
	type read struct{ any, main bool }
	seen := make(chan read, 16)
	var anyVisible bool
	v := newWindowVisibility(func() []application.Window {
		listed.Lock()
		defer listed.Unlock()
		return append([]application.Window(nil), windows...)
	}, func(visible bool) { anyVisible = visible })
	v.followMain(main, func(visible bool) { seen <- read{any: anyVisible, main: visible} })
	v.watch(main)
	v.watch(settings)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go v.run(ctx)
	next := func() read {
		t.Helper()
		select {
		case got := <-seen:
			return got
		case <-time.After(5 * time.Second):
			t.Fatal("no visibility read")
			return read{}
		}
	}

	main.change(events.Common.WindowShow, true, false)
	require.Equal(t, read{any: true, main: true}, next())
	main.change(events.Common.WindowMinimise, true, true)
	require.Equal(t, read{any: false, main: false}, next())
	settings.change(events.Common.WindowShow, true, false)
	require.Equal(t, read{any: true, main: false}, next(), "another window on screen is not the main window")
	main.change(events.Common.WindowRestore, true, false)
	require.Equal(t, read{any: true, main: true}, next())

	// A main window Wails no longer lists is not on screen, whatever it says.
	listed.Lock()
	windows = []application.Window{settings}
	listed.Unlock()
	settings.change(events.Common.WindowShow, true, false)
	require.Equal(t, read{any: true, main: false}, next())
}
