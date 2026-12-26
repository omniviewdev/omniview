//go:build !server

package window

import (
	"context"
	"maps"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
	"unsafe"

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
	visible bool
}

func (w *paintTestWindow) ID() uint { return w.id }

// NativeWindow is none: there is no panel on it to end.
func (w *paintTestWindow) NativeWindow() unsafe.Pointer { return nil }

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
	w.visible = true
	return w
}

func (w *paintTestWindow) Hide() application.Window {
	w.actions = append(w.actions, "hide")
	w.visible = false
	return w
}

func (w *paintTestWindow) IsVisible() bool   { return w.visible }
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
	}, func() []application.Window {
		ui.Lock()
		defer ui.Unlock()
		all := make([]application.Window, 0, len(windows))
		for _, id := range slices.Sorted(maps.Keys(windows)) {
			all = append(all, windows[id])
		}
		return all
	}, func(fn func()) {
		ui.Lock()
		defer ui.Unlock()
		fn()
	})
	// The native hold needs a real window; recordHold stands one in.
	gate.hold = func(application.Window) {}
	return gate, windows
}

func (r paintTestRegistry) open(gate *nativeFirstPaint, id uint) (*paintTestWindow, wailsWindow) {
	return r.track(gate, id, false)
}

// openHeld opens a window that only its own opener presents: Settings.
func (r paintTestRegistry) openHeld(gate *nativeFirstPaint, id uint) (*paintTestWindow, wailsWindow) {
	return r.track(gate, id, true)
}

func (r paintTestRegistry) track(gate *nativeFirstPaint, id uint, held bool) (*paintTestWindow, wailsWindow) {
	w := &paintTestWindow{id: id}
	gate.invoke(func() { r[id] = w })
	return w, wailsWindow{window: w, paint: gate.track(w, held)}
}

// recordHold makes the gate log "hold" in the window's own actions, where the test
// reads that it came after the backdrop and before the window was ordered in.
func recordHold(gate *nativeFirstPaint) {
	gate.hold = func(w application.Window) {
		if held, ok := w.(*paintTestWindow); ok {
			held.actions = append(held.actions, "hold")
		}
	}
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

// What the user sees first is held back until the page has drawn: the gate asks
// for the hold once for a window, after the backdrop and before the window is
// ordered in, so that a window shown before keeps showing at once.
func TestNativeFirstPaintHoldsTheFirstOrderInOnly(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		gate, windows := newPaintTestGate(t.Context())
		recordHold(gate)
		gate.start()
		w, native := windows.open(gate, 1)
		gate.handoff(w, testBackdrop)
		first := []string{"backdrop", "hold", "show"}
		requirePaintActions(t, gate, w, first, "the first order-in is held, after the backdrop and before the show")

		native.Hide()
		native.Activate()
		requirePaintActions(t, gate, w, slices.Concat(first, []string{"hide", "show", "focus"}), "a window shown once is not held again")
	})
}

func TestNativeFirstPaintHoldsAHeldWindowAtItsFirstActivation(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		gate, windows := newPaintTestGate(t.Context())
		recordHold(gate)
		gate.start()
		w, settings := windows.openHeld(gate, 1)
		gate.handoff(w, testBackdrop)
		requirePaintActions(t, gate, w, []string{"backdrop"}, "a prewarmed window is released hidden: nothing is ordered in, so nothing is held")

		settings.Activate()
		first := []string{"backdrop", "hold", "show", "focus"}
		requirePaintActions(t, gate, w, first, "its first activation is held before the show")

		settings.Hide()
		settings.Activate()
		requirePaintActions(t, gate, w, slices.Concat(first, []string{"hide", "show", "focus"}), "the next ones are not")
	})
}

func TestNativeFirstPaintHoldsAnActivationThatWaitedForThePage(t *testing.T) {
	t.Parallel()
	for _, release := range []string{"ready", "deadline"} {
		t.Run(release, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				gate, windows := newPaintTestGate(t.Context())
				recordHold(gate)
				gate.start()
				w, settings := windows.openHeld(gate, 1)
				settings.Activate()
				requirePaintActions(t, gate, w, nil, "a window that is still loading is neither held nor shown")

				if release == "ready" {
					gate.handoff(w, testBackdrop)
					requirePaintActions(t, gate, w, []string{"backdrop", "hold", "show", "focus"}, "held once the page is ready")
				} else {
					advanceFirstPaint(firstPaintDeadline)
					requirePaintActions(t, gate, w, []string{"hold", "show", "focus"}, "held when the deadline released it too")
				}
			})
		})
	}
}

func TestNativeFirstPaintClosedWindowCannotReappear(t *testing.T) {
	t.Parallel()
	for _, closeFrom := range []string{"service", "native event"} {
		t.Run(closeFrom, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				gate, windows := newPaintTestGate(t.Context())
				recordHold(gate)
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
		recordHold(gate)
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
		requirePaintActions(t, gate, current, []string{"backdrop", "hold", "show"}, "a replacement can release its own gate")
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

func TestNativeFirstPaintHeldWindowIsPresentedOnlyByActivation(t *testing.T) {
	t.Parallel()
	for _, release := range []string{"ready", "deadline"} {
		t.Run(release, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				gate, windows := newPaintTestGate(t.Context())
				gate.start()
				w, settings := windows.openHeld(gate, 1)
				var want []string
				if release == "ready" {
					gate.handoff(w, testBackdrop)
					want = []string{"backdrop"}
				} else {
					advanceFirstPaint(firstPaintDeadline)
				}
				requirePaintActions(t, gate, w, want, "a held window is released hidden: no show and no focus")
				advanceFirstPaint(firstPaintDeadline)
				requirePaintActions(t, gate, w, want, "the watchdog leaves it hidden")

				settings.Activate()
				requirePaintActions(t, gate, w, slices.Concat(want, []string{"show", "focus"}), "an activation presents it at once")
			})
		})
	}
}

func TestNativeFirstPaintHeldWindowActivatedBeforeReadyIsPresentedWhenReady(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		gate, windows := newPaintTestGate(t.Context())
		gate.start()
		w, settings := windows.openHeld(gate, 1)
		settings.Activate()
		requirePaintActions(t, gate, w, nil, "a window that is still loading is not shown")
		gate.handoff(w, testBackdrop)
		requirePaintActions(t, gate, w, []string{"backdrop", "show", "focus"}, "it is presented once its page is ready")
	})
}

func TestNativeFirstPaintAfterHandoffRunsOnlyForThePagesReply(t *testing.T) {
	t.Parallel()
	for _, release := range []string{"reply", "deadline", "closed"} {
		t.Run(release, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				gate, windows := newPaintTestGate(t.Context())
				gate.start()
				w, native := windows.open(gate, 1)
				calls := 0
				native.paint.afterHandoff = func() { calls++ }
				gate.handoff(w, "#nothex")
				gate.handoff(&paintTestWindow{id: w.id}, testBackdrop)
				require.Zero(t, calls, "a bad reply, or one from another window, releases nothing")

				switch release {
				case "reply":
					gate.handoff(w, testBackdrop)
					require.Equal(t, 1, calls, "the page's reply runs it")
					gate.handoff(w, testBackdrop)
					require.Equal(t, 1, calls, "a second reply releases nothing")
				case "deadline":
					advanceFirstPaint(firstPaintDeadline)
					gate.handoff(w, testBackdrop)
					require.Zero(t, calls, "a window the deadline released had no first paint to wait for")
				case "closed":
					w.closing(application.NewWindowEvent())
					gate.handoff(w, testBackdrop)
					require.Zero(t, calls, "a closed window runs nothing")
				}
			})
		})
	}
}

func TestNativeFirstPaintDockReopenLeavesHeldWindowHidden(t *testing.T) {
	t.Parallel()
	gate, windows := newPaintTestGate(t.Context())
	cancelled := func(visible bool) bool {
		e := new(application.ApplicationEvent)
		gate.reopen(visible, e.Cancel)
		return e.IsCancelled()
	}
	main, mainNative := windows.open(gate, 1)
	settings, settingsNative := windows.openHeld(gate, 2)
	require.True(t, cancelled(false), "main awaits its first paint: Wails shows nothing")
	requirePaintActions(t, gate, main, nil, "main is not shown early")
	requirePaintActions(t, gate, settings, nil, "Settings is not shown")

	gate.handoff(main, testBackdrop)
	require.False(t, cancelled(true), "Wails only reopens hidden windows when none are visible")
	mainNative.Hide()
	shown := []string{"backdrop", "show", "hide"}
	require.True(t, cancelled(false), "Settings is still loading and held: Wails must not show it")
	requirePaintActions(t, gate, main, append(shown, "show"), "a click on the Dock shows the hidden main window")
	requirePaintActions(t, gate, settings, nil, "and not Settings, which is still loading")

	gate.handoff(settings, testBackdrop)
	mainNative.Hide()
	require.True(t, cancelled(false), "a ready Settings window is hidden on purpose: Wails must not show it")
	requirePaintActions(t, gate, settings, []string{"backdrop"}, "the prewarmed Settings window stays hidden")
	requirePaintActions(t, gate, main, append(shown, "show", "hide", "show"), "main is shown again")

	settingsNative.Activate()
	settingsNative.Hide()
	mainNative.Hide()
	require.True(t, cancelled(false), "Settings hidden after use is not shown by a Dock click either")
	requirePaintActions(t, gate, settings, []string{"backdrop", "show", "focus", "hide"}, "only its opener shows Settings")

	settings.closing(application.NewWindowEvent())
	mainNative.Hide()
	require.False(t, cancelled(false), "a Settings window that is gone holds nothing back: Wails shows what is hidden")
}

func TestNativeFirstPaintDockReopenStillWaitsForTornOffWindow(t *testing.T) {
	t.Parallel()
	gate, windows := newPaintTestGate(t.Context())
	cancelled := func() bool {
		e := new(application.ApplicationEvent)
		gate.reopen(false, e.Cancel)
		return e.IsCancelled()
	}
	main, mainNative := windows.open(gate, 1)
	settings, _ := windows.openHeld(gate, 2)
	torn, tornNative := windows.open(gate, 3)
	gate.handoff(main, testBackdrop)
	gate.handoff(settings, testBackdrop)
	mainNative.Hide()
	require.True(t, cancelled(), "a torn-off window awaiting its first paint is not shown")
	requirePaintActions(t, gate, main, []string{"backdrop", "show", "hide"}, "and nothing else is shown meanwhile")

	gate.handoff(torn, testBackdrop)
	tornNative.Hide()
	require.True(t, cancelled(), "Settings is held")
	requirePaintActions(t, gate, main, []string{"backdrop", "show", "hide", "show"}, "main is shown")
	requirePaintActions(t, gate, torn, []string{"backdrop", "show", "hide", "show"}, "the torn-off window is shown")
	requirePaintActions(t, gate, settings, []string{"backdrop"}, "Settings is not")
}

// closeSink records what a window's close hook tells the service.
type closeSink struct {
	shutdown atomic.Bool
	hidden   chan string
}

func (s *closeSink) windowFocused(string)               {}
func (s *closeSink) windowLoaded(string)                {}
func (s *closeSink) windowBoundsChanged(string, Bounds) {}
func (s *closeSink) windowClosed(string)                {}
func (s *closeSink) keeps(string) bool                  { return false }
func (s *closeSink) holdClose(string) bool              { return false }
func (s *closeSink) closeQuits(string) bool             { return false }
func (s *closeSink) windowShut(string)                  {}
func (s *closeSink) windowPutAway(string, bool)         {}
func (s *closeSink) applicationPutAway(bool)            {}
func (s *closeSink) shutdownStarted() bool              { return s.shutdown.Load() }
func (s *closeSink) windowVisibilityChanged(name string, visible bool) {
	if !visible {
		s.hidden <- name
	}
}

func TestHideOnCloseKeepsAPrewarmedWindowUntilShutdown(t *testing.T) {
	t.Parallel()
	gate, windows := newPaintTestGate(t.Context())
	gate.start()
	w, settings := windows.openHeld(gate, 1)
	gate.handoff(w, testBackdrop)
	sink := &closeSink{hidden: make(chan string, 1)}
	closing := hideOnClose(settings, SettingsWindowName, sink)

	event := application.NewWindowEvent()
	closing(event)
	require.True(t, event.IsCancelled(), "closing Settings hides it and keeps it")
	require.Equal(t, SettingsWindowName, <-sink.hidden, "the service is told it is hidden")
	requirePaintActions(t, gate, w, []string{"backdrop", "hide"}, "the window is hidden, not closed")

	sink.shutdown.Store(true)
	event = application.NewWindowEvent()
	closing(event)
	require.False(t, event.IsCancelled(), "shutdown closes the window with the application")
	requirePaintActions(t, gate, w, []string{"backdrop", "hide"}, "and hides nothing more")
}

func TestNativeFirstPaintShutdown(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		gate, windows := newPaintTestGate(ctx)
		recordHold(gate)
		gate.start()
		w, native := windows.open(gate, 1)
		native.Activate()
		cancel()
		gate.handoff(w, testBackdrop)
		advanceFirstPaint(firstPaintDeadline)
		requirePaintActions(t, gate, w, nil, "no native presentation after application shutdown")
	})
}

// The main window's first show is the gate's first order-in, whether the page's
// reply or the deadline released it, or an activation after it was released
// hidden: never before it, and once.
func TestNativeFirstPaintReportsTheFirstShowOnce(t *testing.T) {
	t.Parallel()
	for _, release := range []string{"ready", "deadline", "hidden then activated"} {
		t.Run(release, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				gate, windows := newPaintTestGate(t.Context())
				gate.start()
				w, native := windows.open(gate, 1)
				begin := time.Now()
				var mu sync.Mutex
				var shown []time.Time
				// Set as NewService sets it for main: on the native thread, before the window is released.
				gate.invoke(func() {
					native.paint.firstShown = func(at time.Time) {
						mu.Lock()
						defer mu.Unlock()
						shown = append(shown, at)
					}
				})
				count := func() int {
					synctest.Wait()
					mu.Lock()
					defer mu.Unlock()
					return len(shown)
				}
				if release == "hidden then activated" {
					native.Hide()
				}
				advanceFirstPaint(time.Second)
				require.Equal(t, 0, count(), "not shown while the page has not replied")

				releasedAt := time.Now()
				switch release {
				case "ready":
					gate.handoff(w, testBackdrop)
				case "deadline":
					releasedAt = begin.Add(firstPaintDeadline)
					advanceFirstPaint(firstPaintDeadline)
				case "hidden then activated":
					gate.handoff(w, testBackdrop)
					require.Equal(t, 0, count(), "a window released hidden is not shown")
					native.Activate()
				}
				require.Equal(t, 1, count(), "the first order-in is the first show")
				mu.Lock()
				require.Equal(t, releasedAt, shown[0], "the time of the order-in")
				mu.Unlock()

				native.Hide()
				native.Activate()
				require.Equal(t, 1, count(), "later shows are not reported")
			})
		})
	}
}
