package window

import (
	"context"
	"runtime"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

// A failed document must not strand an invisible desktop window. This only
// backs up the normal reply; a hidden webview need not run animation frames.
const firstPaintDeadline = 12 * time.Second

type nativeFirstPaint struct {
	app     *application.App
	windows sync.Map // window ID -> *pendingFirstPaint
	started atomic.Bool
}

type pendingFirstPaint struct {
	gate   *nativeFirstPaint
	window *application.WebviewWindow
	// Accessed on the native thread, like visibility changes.
	ready, visible bool
	timer          *time.Timer
}

func newNativeFirstPaint(app *application.App, enabled bool) *nativeFirstPaint {
	if !runsNativeWindows || !enabled {
		return nil
	}
	gate := &nativeFirstPaint{app: app}
	app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(_ *application.ApplicationEvent) {
		application.InvokeSync(func() {
			gate.started.Store(true)
			gate.windows.Range(func(_, value any) bool {
				value.(*pendingFirstPaint).watch()
				return true
			})
		})
	})
	if runtime.GOOS == "darwin" {
		app.Event.RegisterApplicationEventHook(events.Mac.ApplicationShouldHandleReopen, func(e *application.ApplicationEvent) {
			// Wails would unconditionally show every hidden window on a dock click.
			if !e.Context().HasVisibleWindows() {
				gate.windows.Range(func(_, _ any) bool { e.Cancel(); return false })
			}
		})
	}
	return gate
}

func (g *nativeFirstPaint) track(window *application.WebviewWindow) *pendingFirstPaint {
	if g == nil {
		return nil
	}
	p := &pendingFirstPaint{gate: g, window: window, visible: true}
	g.windows.Store(window.ID(), p)
	window.OnWindowEvent(events.Common.WindowClosing, func(_ *application.WindowEvent) {
		g.windows.Delete(window.ID())
		application.InvokeSync(func() {
			p.visible = false
			if p.timer != nil {
				p.timer.Stop()
			}
		})
	})
	// Main is registered before app.Run starts the native dispatcher.
	if g.started.Load() {
		application.InvokeSync(p.watch)
	}
	return p
}

func (p *pendingFirstPaint) watch() {
	if p.timer == nil && !p.ready {
		p.timer = time.AfterFunc(firstPaintDeadline, func() {
			if p.gate.app.Context().Err() == nil {
				application.InvokeSync(func() { p.reveal(nil) })
			}
		})
	}
}

func (p *pendingFirstPaint) reveal(backdrop *application.RGBA) {
	current, live := p.gate.app.Window.GetByID(p.window.ID())
	if p.ready || !live || current != p.window || p.gate.app.Context().Err() != nil {
		return
	}
	p.ready = true
	p.gate.windows.Delete(p.window.ID())
	if p.timer != nil {
		p.timer.Stop()
	}
	if backdrop != nil {
		p.window.SetBackgroundColour(*backdrop)
	}
	if p.visible {
		p.window.Show()
	}
}

// FirstPaintReady releases the startup gate only for the calling native
// window. A stale reply cannot identify a replacement window by name.
func (s *Service) FirstPaintReady(ctx context.Context, backdrop string) {
	host, ok := s.host.(*wailsWindowHost)
	window, native := ctx.Value(application.WindowKey).(*application.WebviewWindow)
	if !ok || host.paint == nil || !native || window == nil || len(backdrop) != 7 || backdrop[0] != '#' {
		return
	}
	rgb, err := strconv.ParseUint(backdrop[1:], 16, 24)
	if err != nil {
		return
	}
	value, pending := host.paint.windows.Load(window.ID())
	if !pending {
		return
	}
	p := value.(*pendingFirstPaint)
	if p.window != window {
		return
	}
	colour := application.NewRGBA(uint8(rgb>>16), uint8(rgb>>8), uint8(rgb), 255)
	application.InvokeSync(func() { p.reveal(&colour) })
}
