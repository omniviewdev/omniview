package window

import (
	"context"
	"maps"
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
	allWindows func() []application.Window
	invoke     func(func())
	// hold keeps a window out of sight from the moment it is ordered in until
	// its page has drawn in it; see holdUntilPainted. It runs on the native
	// thread, before the window is shown.
	hold func(application.Window)

	mu      sync.Mutex
	windows map[uint]*pendingFirstPaint
	// held are the windows that only their own opener presents (Settings): they
	// start hidden and stay hidden when ready, and a Dock click leaves them be.
	held    map[uint]struct{}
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
	// ordered is set when the gate first orders the window in.
	ordered      bool
	presentation firstPaintPresentation
	timer        *time.Timer
	// afterHandoff runs once, on the goroutine of the page's reply, when that
	// reply released the window. The deadline does not run it. Set before the
	// application runs.
	afterHandoff func()
	// firstShown is told when the gate first orders the window in, the moment
	// it shows the window to the user, on a goroutine of its own. Set before
	// the application runs.
	firstShown func(at time.Time)
}

func newNativeFirstPaint(app *application.App, enabled bool) *nativeFirstPaint {
	if !runsNativeWindows || !enabled {
		return nil
	}
	gate := newFirstPaintGate(app.Context(), app.Window.GetByID, app.Window.GetAll, application.InvokeSync)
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

func newFirstPaintGate(
	ctx context.Context,
	findWindow func(uint) (application.Window, bool),
	allWindows func() []application.Window,
	invoke func(func()),
) *nativeFirstPaint {
	return &nativeFirstPaint{
		appContext: ctx, findWindow: findWindow, allWindows: allWindows, invoke: invoke, hold: holdUntilPainted,
		mu: sync.Mutex{}, windows: make(map[uint]*pendingFirstPaint), held: make(map[uint]struct{}), started: false,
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
	awaiting := false
	for id := range g.windows {
		if _, held := g.held[id]; !held {
			awaiting = true
			break
		}
	}
	held := maps.Clone(g.held)
	g.mu.Unlock()
	switch {
	case awaiting:
		cancel()
	case len(held) != 0:
		// The Settings window waits hidden for its own opener. Show what Wails
		// would have shown, without it.
		cancel()
		g.showHiddenExcept(held)
	}
}

func (g *nativeFirstPaint) showHiddenExcept(held map[uint]struct{}) {
	for _, window := range g.allWindows() {
		if _, kept := held[window.ID()]; !kept && !window.IsVisible() {
			window.Show()
		}
	}
}

// track puts a window under the gate. A held window starts hidden and stays
// hidden when ready, until an activation asks for it.
func (g *nativeFirstPaint) track(window application.Window, held bool) *pendingFirstPaint {
	if g == nil {
		return nil
	}
	presentation := firstPaintShow
	if held {
		presentation = firstPaintHide
	}
	p := &pendingFirstPaint{
		gate: g, window: window, ready: false, closed: false, ordered: false, presentation: presentation, timer: nil,
		afterHandoff: nil, firstShown: nil,
	}
	g.mu.Lock()
	g.windows[window.ID()] = p
	if held {
		g.held[window.ID()] = struct{}{}
	}
	started := g.started
	g.mu.Unlock()
	window.OnWindowEvent(events.Common.WindowClosing, func(_ *application.WindowEvent) {
		g.forget(p)
		g.mu.Lock()
		delete(g.held, window.ID())
		g.mu.Unlock()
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

// orderIn runs show, which orders the window in. The first time, the window is
// held (see holdUntilPainted) from before show until its page has drawn in the
// visible window: WebKit paints nothing for a window it never showed, so what
// the user would see first is the empty web view, not the page.
//
// The first time also tells firstShown: the window was hidden until now,
// whether the page's reply released it or the deadline did.
func (p *pendingFirstPaint) orderIn(show func()) {
	first := !p.ordered
	if first {
		p.ordered = true
		p.gate.hold(p.window)
	}
	show()
	if first && p.firstShown != nil {
		at, shown := time.Now(), p.firstShown
		go shown(at)
	}
}

// reveal releases the window and reports whether it did: a window that is
// ready, closed, forgotten or no longer live is left as it is.
func (p *pendingFirstPaint) reveal(backdrop *application.RGBA) bool {
	if p.ready || p.closed || !p.gate.forget(p) {
		return false
	}
	p.stopTimer()
	if !p.live() {
		return false
	}
	p.ready = true
	if backdrop != nil {
		p.window.SetBackgroundColour(*backdrop)
	}
	switch p.presentation {
	case firstPaintShow:
		p.orderIn(func() { p.window.Show() })
	case firstPaintActivate:
		p.orderIn(func() { activateWindow(p.window) })
	case firstPaintHide:
		// Keep a hidden main or Settings window ready for its next activation.
	}
	return true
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
	released := false
	g.invoke(func() { released = p.reveal(&colour) })
	if released && p.afterHandoff != nil {
		p.afterHandoff()
	}
}
