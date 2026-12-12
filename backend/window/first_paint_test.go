//go:build !server

package window

import (
	"context"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

const testBackdrop = "#1234ab"

type paintTestWindow struct {
	application.Window
	id      uint
	closing func(*application.WindowEvent)
	actions []string
	colour  application.RGBA
}

func (w *paintTestWindow) ID() uint { return w.id }

func (w *paintTestWindow) OnWindowEvent(event events.WindowEventType, fn func(*application.WindowEvent)) func() {
	if event == events.Common.WindowClosing {
		w.closing = fn
	}
	return func() { w.closing = nil }
}

func (w *paintTestWindow) SetBackgroundColour(colour application.RGBA) application.Window {
	w.colour = colour
	w.actions = append(w.actions, "backdrop")
	return w
}

func (w *paintTestWindow) Show() application.Window {
	w.actions = append(w.actions, "show")
	return w
}

func (w *paintTestWindow) Hide() application.Window {
	w.actions = append(w.actions, "hide")
	return w
}

func (w *paintTestWindow) IsMinimised() bool { return false }
func (w *paintTestWindow) Focus()            { w.actions = append(w.actions, "focus") }
func (w *paintTestWindow) Close()            { w.actions = append(w.actions, "close") }

type paintTestRegistry map[uint]*paintTestWindow

func newPaintTestGate(ctx context.Context) (*nativeFirstPaint, paintTestRegistry) {
	var ui sync.Mutex
	windows := make(paintTestRegistry)
	gate := newFirstPaintGate(ctx, func(id uint) (application.Window, bool) {
		w, ok := windows[id]
		return w, ok
	}, func(fn func()) {
		ui.Lock()
		defer ui.Unlock()
		fn()
	})
	return gate, windows
}

func (r paintTestRegistry) open(gate *nativeFirstPaint, id uint) (*paintTestWindow, wailsWindow) {
	w := &paintTestWindow{id: id}
	gate.invoke(func() { r[id] = w })
	return w, wailsWindow{window: w, paint: gate.track(w)}
}

func requirePaintActions(t *testing.T, gate *nativeFirstPaint, w *paintTestWindow, want []string, message string) {
	t.Helper()
	gate.invoke(func() { require.Equal(t, want, w.actions, message) })
}

func advanceFirstPaint(d time.Duration) {
	time.Sleep(d)
	synctest.Wait()
}

func TestNativeFirstPaintWatchdog(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"main before start", "secondary after start"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				gate, windows := newPaintTestGate(t.Context())
				if name == "secondary after start" {
					gate.start()
				}
				w, _ := windows.open(gate, 1)
				if name == "main before start" {
					advanceFirstPaint(firstPaintDeadline)
					requirePaintActions(t, gate, w, nil, "no watchdog before the native dispatcher starts")
					gate.start()
				}

				advanceFirstPaint(firstPaintDeadline - time.Nanosecond)
				requirePaintActions(t, gate, w, nil, "remain hidden before the deadline")
				advanceFirstPaint(time.Nanosecond)
				requirePaintActions(t, gate, w, []string{"show"}, "reveal once with the native backdrop")

				gate.handoff(w, testBackdrop)
				requirePaintActions(t, gate, w, []string{"show"}, "a late reply cannot repaint the revealed window")
			})
		})
	}
}

func TestNativeFirstPaintDefersActivation(t *testing.T) {
	t.Parallel()
	for _, release := range []string{"ready", "deadline"} {
		t.Run(release, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				gate, windows := newPaintTestGate(t.Context())
				gate.start()
				w, native := windows.open(gate, 1)
				native.Hide()
				native.Activate()
				gate.handoff(w, "#nothex")
				gate.handoff(&paintTestWindow{id: w.id}, testBackdrop)
				requirePaintActions(t, gate, w, []string{"hide"}, "no early show, focus or colour from activation or a bad reply")

				if release == "ready" {
					gate.handoff(w, testBackdrop)
					gate.invoke(func() { require.Equal(t, application.NewRGBA(0x12, 0x34, 0xab, 0xff), w.colour) })
					want := []string{"hide", "backdrop", "show", "focus"}
					requirePaintActions(t, gate, w, want, "set the backdrop before showing and focusing")
					advanceFirstPaint(firstPaintDeadline)
					requirePaintActions(t, gate, w, want, "the watchdog must not show again")
				} else {
					advanceFirstPaint(firstPaintDeadline)
					requirePaintActions(t, gate, w, []string{"hide", "show", "focus"}, "focus a pending activation on timeout")
				}
			})
		})
	}
}

func TestNativeFirstPaintHideOverridesActivation(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		gate, windows := newPaintTestGate(t.Context())
		gate.start()
		w, settings := windows.open(gate, 1)
		settings.Activate()
		settings.Hide()
		advanceFirstPaint(firstPaintDeadline)
		requirePaintActions(t, gate, w, []string{"hide"}, "the watchdog must not reopen hidden Settings")

		settings.Activate()
		requirePaintActions(t, gate, w, []string{"hide", "show", "focus"}, "Settings can reopen without another reply")
	})
}

func TestNativeFirstPaintClosedWindowCannotReappear(t *testing.T) {
	t.Parallel()
	for _, closeFrom := range []string{"service", "native event"} {
		t.Run(closeFrom, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				gate, windows := newPaintTestGate(t.Context())
				gate.start()
				w, native := windows.open(gate, 1)
				native.Activate()
				var expected []string
				if closeFrom == "service" {
					native.Close()
					expected = []string{"close"}
				} else {
					w.closing(application.NewWindowEvent())
				}
				// The Wails registry removal is asynchronous. Keep returning the
				// closing window to catch a reveal queued before removal.
				native.Activate()
				gate.handoff(w, testBackdrop)
				advanceFirstPaint(firstPaintDeadline)
				requirePaintActions(t, gate, w, expected, "no presentation after close")
			})
		})
	}
}

func TestNativeFirstPaintStaleWindowCannotReappear(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		gate, windows := newPaintTestGate(t.Context())
		gate.start()
		old, oldNative := windows.open(gate, 1)
		advanceFirstPaint(firstPaintDeadline / 2)
		gate.invoke(func() { delete(windows, old.ID()) })
		current, _ := windows.open(gate, 2)

		oldNative.Activate()
		advanceFirstPaint(firstPaintDeadline / 2)
		requirePaintActions(t, gate, old, nil, "the old deadline cannot revive a removed window")
		gate.handoff(old, testBackdrop)
		requirePaintActions(t, gate, current, nil, "the replacement must wait for its own handoff")

		gate.handoff(current, testBackdrop)
		requirePaintActions(t, gate, current, []string{"backdrop", "show"}, "a replacement can release its own gate")
		requirePaintActions(t, gate, old, nil, "the stale reply cannot paint the removed window")
	})
}

func TestNativeFirstPaintDockReopen(t *testing.T) {
	t.Parallel()
	gate, windows := newPaintTestGate(t.Context())
	cancelled := func(visible bool) bool {
		e := new(application.ApplicationEvent)
		gate.reopen(visible, e.Cancel)
		return e.IsCancelled()
	}
	require.False(t, cancelled(false), "an ordinary dock click must still work")

	main, _ := windows.open(gate, 1)
	other, _ := windows.open(gate, 2)
	require.True(t, cancelled(false), "Wails must not show any awaiting first paint")
	require.False(t, cancelled(true), "Wails only reopens hidden windows when none are visible")

	gate.handoff(main, testBackdrop)
	require.True(t, cancelled(false), "another window still awaits first paint")
	other.closing(application.NewWindowEvent())
	require.False(t, cancelled(false), "ready and closed windows do not block dock reopen")
}

func TestNativeFirstPaintShutdown(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		gate, windows := newPaintTestGate(ctx)
		gate.start()
		w, native := windows.open(gate, 1)
		native.Activate()
		cancel()
		gate.handoff(w, testBackdrop)
		advanceFirstPaint(firstPaintDeadline)
		requirePaintActions(t, gate, w, nil, "no native presentation after application shutdown")
	})
}
