package window

import (
	"context"
	"runtime"
	"strconv"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

// A failed document must not strand an invisible desktop window. This only
// backs up the normal reply; a hidden webview need not run animation frames.
const firstPaintDeadline = 12 * time.Second

type nativeFirstPaint struct {
	appContext context.Context
	findWindow func(uint) (application.Window, bool)
	invoke     func(func())

	mu      sync.Mutex
	windows map[uint]*pendingFirstPaint
	started bool
}

type firstPaintPresentation uint8

const (
	firstPaintShow firstPaintPresentation = iota
	firstPaintHide
	firstPaintActivate
)

type pendingFirstPaint struct {
	gate   *nativeFirstPaint
	window application.Window
	// Accessed on the native thread, like visibility changes.
	ready, closed bool
	presentation  firstPaintPresentation
	timer         *time.Timer
}

func newNativeFirstPaint(app *application.App, enabled bool) *nativeFirstPaint {
	if !runsNativeWindows || !enabled {
		return nil
	}
	gate := newFirstPaintGate(app.Context(), app.Window.GetByID, application.InvokeSync)
	app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(_ *application.ApplicationEvent) {
		gate.start()
	})
	if runtime.GOOS == "darwin" {
		app.Event.RegisterApplicationEventHook(events.Mac.ApplicationShouldHandleReopen, func(e *application.ApplicationEvent) {
			gate.reopen(e.Context().HasVisibleWindows(), e.Cancel)
		})
	}
	return gate
}

func newFirstPaintGate(ctx context.Context, findWindow func(uint) (application.Window, bool), invoke func(func())) *nativeFirstPaint {
	return &nativeFirstPaint{
		appContext: ctx, findWindow: findWindow, invoke: invoke,
		mu: sync.Mutex{}, windows: make(map[uint]*pendingFirstPaint), started: false,
	}
}

func (g *nativeFirstPaint) start() {
	g.invoke(func() {
		g.mu.Lock()
		defer g.mu.Unlock()
		g.started = true
		for _, pending := range g.windows {
			pending.watch()
		}
	})
}

func (g *nativeFirstPaint) reopen(hasVisibleWindows bool, cancel func()) {
	if hasVisibleWindows {
		return
	}
	// Wails would unconditionally show every hidden window on a dock click.
	g.mu.Lock()
	hasPending := len(g.windows) != 0
	g.mu.Unlock()
	if hasPending {
		cancel()
	}
}

func (g *nativeFirstPaint) track(window application.Window) *pendingFirstPaint {
	if g == nil {
		return nil
	}
	p := &pendingFirstPaint{gate: g, window: window, ready: false, closed: false, presentation: firstPaintShow, timer: nil}
	g.mu.Lock()
	g.windows[window.ID()] = p
	started := g.started
	g.mu.Unlock()
	window.OnWindowEvent(events.Common.WindowClosing, func(_ *application.WindowEvent) {
		g.forget(p)
		g.invoke(p.close)
	})
	// Main is registered before app.Run starts the native dispatcher.
	if started {
		g.invoke(p.watch)
	}
	return p
}

func (g *nativeFirstPaint) forget(p *pendingFirstPaint) bool {
	id := p.window.ID()
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.windows[id] != p {
		return false
	}
	delete(g.windows, id)
	return true
}

func (p *pendingFirstPaint) watch() {
	if p.timer == nil && !p.ready && !p.closed {
		p.timer = time.AfterFunc(firstPaintDeadline, func() {
			if p.gate.appContext.Err() == nil {
				p.gate.invoke(func() { p.reveal(nil) })
			}
		})
	}
}

func (p *pendingFirstPaint) stopTimer() {
	if p.timer != nil {
		p.timer.Stop()
		p.timer = nil
	}
}

func (p *pendingFirstPaint) close() {
	p.closed = true
	p.stopTimer()
}

func (p *pendingFirstPaint) live() bool {
	if p.closed || p.gate.appContext.Err() != nil {
		return false
	}
	current, ok := p.gate.findWindow(p.window.ID())
	return ok && current == p.window
}

func (p *pendingFirstPaint) reveal(backdrop *application.RGBA) {
	if p.ready || p.closed || !p.gate.forget(p) {
		return
	}
	p.stopTimer()
	if !p.live() {
		return
	}
	p.ready = true
	if backdrop != nil {
		p.window.SetBackgroundColour(*backdrop)
	}
	switch p.presentation {
	case firstPaintShow:
		p.window.Show()
	case firstPaintActivate:
		activateWindow(p.window)
	case firstPaintHide:
		// Keep a hidden main or Settings window ready for its next activation.
	}
}

// FirstPaintReady releases the startup gate only for the calling native
// window. A stale reply cannot identify a replacement window by name.
func (s *Service) FirstPaintReady(ctx context.Context, backdrop string) {
	host, ok := s.host.(*wailsWindowHost)
	window, native := ctx.Value(application.WindowKey).(*application.WebviewWindow)
	if !ok || host.paint == nil || !native || window == nil {
		return
	}
	host.paint.handoff(window, backdrop)
}

func (g *nativeFirstPaint) handoff(window application.Window, backdrop string) {
	if len(backdrop) != 7 || backdrop[0] != '#' {
		return
	}
	rgb, err := strconv.ParseUint(backdrop[1:], 16, 24)
	if err != nil {
		return
	}
	g.mu.Lock()
	p := g.windows[window.ID()]
	g.mu.Unlock()
	if p == nil || p.window != window {
		return
	}
	const redShift, greenShift, componentMask = 16, 8, 0xff
	colour := application.NewRGBA(uint8(rgb>>redShift), uint8((rgb>>greenShift)&componentMask), uint8(rgb&componentMask), componentMask)
	g.invoke(func() { p.reveal(&colour) })
}
