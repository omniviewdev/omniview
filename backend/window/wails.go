package window

import (
	"context"
	"runtime"
	"sync/atomic"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	logging "github.com/omniviewdev/plugin-sdk/log"
)

// Minimum size of non-main windows.
const (
	secondaryWindowMinWidth  = 640
	secondaryWindowMinHeight = 400
)

// ServiceOptions configures NewService.
type ServiceOptions struct {
	// WindowTemplate carries the options every window shares with the main
	// window (title, background colour, platform options). Name, URL, size,
	// minimum size and initial position are set per window.
	WindowTemplate application.WebviewWindowOptions
	// SessionPath is the session file, normally <stateRoot>/windows.json.
	SessionPath string
	Log         logging.Logger
	// MainWindowShown is called once, on a goroutine of its own, with the time
	// the main window was first shown to the user. Under the first paint gate
	// that is when the gate reveals the window (its page replied, or the
	// deadline passed), not when Wails reports a show or a ready runtime for
	// the window it keeps hidden. Without the gate it is the window's first
	// show, or its runtime becoming ready where the platform sends no show for
	// the first window. Nil is not called.
	MainWindowShown func(at time.Time)
	// ReportClosed is called when the Report a problem window has closed, so
	// that the draft it held is dropped. Nil is not called.
	ReportClosed func()
	// Quit ends the app as a person's quit does, and is called at the close of the last window on screen. It is set where nothing can
	// bring a hidden window back (Linux, Windows) and nil elsewhere, where the main window hides.
	Quit func()
	// PageStarted is called with a native window whose new page has begun, before
	// that page asks for anything that the one before it could hold too: what the
	// earlier page held ends in it. began is the time the page began, its mark.
	// Nil is not called.
	PageStarted func(window application.Window, began float64)
}

// NewService creates the window service around the existing main window:
// main hides instead of closing, the persisted session is loaded and its
// non-main windows are recreated. Register the result with
// app.RegisterService so it is bound and flushed on shutdown.
func NewService(
	app *application.App,
	mainWindow *application.WebviewWindow,
	options ServiceOptions,
) *Service {
	host := &wailsWindowHost{app: app, template: options.WindowTemplate, paint: newNativeFirstPaint(app, options.WindowTemplate.Hidden)}
	main := wailsWindow{window: mainWindow, paint: host.paint.track(mainWindow, false)}
	deps := serviceDependencies{
		host:          host,
		emitter:       wailsEmitter{app: app},
		log:           options.Log,
		mainWindow:    main,
		sessionPath:   options.SessionPath,
		saveDelay:     sessionSaveDelay,
		dropTimeout:   dropResponseTimeout,
		settingsGrace: 0,
		reportClosed:  options.ReportClosed,
		quit:          options.Quit,
		pageStarted:   options.PageStarted,
	}
	if host.paint != nil {
		// Only the new UI has a first paint gate, and only its Settings page says
		// when it has drawn a request.
		deps.settingsGrace = settingsRenderGrace
	}
	service := newService(deps)
	if main.paint != nil {
		// Settings is created hidden once the main window has painted, so that its
		// first open waits for no page to boot.
		main.paint.afterHandoff = func() { go service.prewarmSettings() }
		main.paint.firstShown = options.MainWindowShown
	} else if options.MainWindowShown != nil {
		watchFirstShow(mainWindow, options.MainWindowShown)
	}
	attachMainWindow(main, service)
	watchApplicationHide(app.Event.OnApplicationEvent, service)
	return service
}

// watchFirstShow tells shown when a window that no first paint gate holds is
// first shown: its first show, or its runtime becoming ready where the platform
// sends no show event for the first window. Such a window is created visible,
// so either event comes once it is on screen.
func watchFirstShow(window application.Window, shown func(at time.Time)) {
	var once atomic.Bool
	mark := func(_ *application.WindowEvent) {
		if once.CompareAndSwap(false, true) {
			at := time.Now()
			go shown(at)
		}
	}
	window.OnWindowEvent(events.Common.WindowShow, mark)
	window.OnWindowEvent(events.Common.WindowRuntimeReady, mark)
}

// wailsWindowHost creates Wails webview windows.
type wailsWindowHost struct {
	app      *application.App
	template application.WebviewWindowOptions
	paint    *nativeFirstPaint
	// ownMenu makes the menu of a window, where windows cannot show the application's; ownMenus lets each go. The map
	// is used on the main thread alone.
	ownMenu  func() (*application.Menu, func())
	ownMenus map[application.Window]func()
}

// SetWindowMenus has each window that s creates shown with a menu of its own, which add makes; what add answers beside
// it lets the menu go once the window is closed. Call it before the application runs.
func SetWindowMenus(s *Service, add func() (*application.Menu, func())) {
	if host, ok := s.host.(*wailsWindowHost); ok && runsNativeWindows {
		host.ownMenu, host.ownMenus = add, map[application.Window]func(){}
	}
}

// releaseClosed lets go of the menu of each window that is not open.
func releaseClosed[W comparable](menus map[W]func(), open []W) {
	live := make(map[W]bool, len(open))
	for _, window := range open {
		live[window] = true
	}
	for window, release := range menus {
		if !live[window] {
			release()
			delete(menus, window)
		}
	}
}

// optionsOf is what a window of spec is made with.
func (h *wailsWindowHost) optionsOf(spec windowSpec) application.WebviewWindowOptions {
	options := h.template
	options.Name = spec.Name
	// The frontend asks Wails for its window name; a URL query would be lost
	// when the window reloads.
	options.URL = "/#/"
	options.Width = spec.Width
	options.Height = spec.Height
	options.MinWidth = secondaryWindowMinWidth
	options.MinHeight = secondaryWindowMinHeight
	options.UseApplicationMenu = true
	if spec.Kind == KindReport {
		options.Title = "Report a problem"
		options.EnableFileDrop = false
		// The page draws a caption behind the system's buttons on a Mac, as Settings does; elsewhere the window has the system's own frame.
		// Where the shell's windows are frameless no window shows the menu bar, this one with its native title bar included.
		options.UseApplicationMenu = !options.Frameless
		options.Frameless = false
		options.Mac.TitleBar = MacTitleBar()
	}
	if spec.Kind == KindSettings {
		options.Title = "Settings"
		options.Frameless = true
		// Auxiliary: the window cannot go full screen itself, and opens over a full screen window instead of on the desktop behind it.
		options.Mac.CollectionBehavior = application.MacWindowCollectionBehaviorMoveToActiveSpace |
			application.MacWindowCollectionBehaviorFullScreenAuxiliary
		if runtime.GOOS == "darwin" {
			// Wails skips native titles for frameless macOS windows. Retain the
			// native frame for accessibility, but draw content behind its chrome.
			options.Frameless = false
			// The system draws the buttons in the caption, as in the main window. This window is put away, not minimised or zoomed.
			options.Mac.TitleBar = MacTitleBar()
			options.MinimiseButtonState = application.ButtonDisabled
			options.MaximiseButtonState = application.ButtonDisabled
		}
		options.MinWidth = min(960, spec.Width)
		options.MinHeight = min(600, spec.Height)
		options.EnableFileDrop = false
	}
	options.InitialPosition = application.WindowCentered
	options.X, options.Y = 0, 0
	if spec.Position != nil {
		options.InitialPosition = application.WindowXY
		options.X, options.Y = spec.Position.X, spec.Position.Y
	}
	return options
}

func (h *wailsWindowHost) createWindow(spec windowSpec, sink windowEventSink) nativeWindow {
	options := h.optionsOf(spec)
	var release func()
	if h.ownMenu != nil {
		// A change of bindings writes the menus on the main thread.
		application.InvokeSync(func() {
			releaseClosed(h.ownMenus, h.app.Window.GetAll())
			options.Linux.Menu, release = h.ownMenu()
		})
	}
	window := NewWebviewWindow(h.app, options)
	if release != nil {
		application.InvokeSync(func() { h.ownMenus[window] = release })
	}
	if !runsNativeWindows {
		return newRegistryWindow(h.app, window, spec, sink)
	}
	native := wailsWindow{window: window, paint: h.paint.track(window, spec.Kind == KindSettings)}
	wireFocusAndVisibility(window, spec.Name, sink)
	wireBoundsTracking(window, spec.Name, sink)
	if spec.Kind == KindSettings {
		window.RegisterHook(events.Common.WindowClosing, hideOnClose(native, spec.Name, sink))
	} else {
		native.kept = func() bool { return sink.keeps(spec.Name) }
		// A hook runs before the listeners that close the window, and a close it cancels does not reach them.
		window.RegisterHook(events.Common.WindowClosing, func(event *application.WindowEvent) {
			// A quit comes first: its question names the unsaved changes of every window.
			if sink.closeQuits(spec.Name) || sink.holdClose(spec.Name) {
				event.Cancel()
			}
		})
		// After the hook above: a close it holds does not reach this one.
		window.RegisterHook(events.Common.WindowClosing, func(_ *application.WindowEvent) { endPageWithWindow(window) })
		window.OnWindowEvent(events.Common.WindowClosing, func(_ *application.WindowEvent) {
			sink.windowClosed(spec.Name)
		})
	}
	return native
}

func (h *wailsWindowHost) workAreaNear(x, y int) (Bounds, bool) {
	screen := h.app.Screen.ScreenNearestDipPoint(application.Point{X: x, Y: y})
	if screen == nil || screen.WorkArea.Width <= 0 || screen.WorkArea.Height <= 0 {
		return Bounds{}, false
	}
	area := screen.WorkArea
	return Bounds{X: area.X, Y: area.Y, Width: area.Width, Height: area.Height}, true
}

// hideOnClose keeps a window that outlives its close (main, Settings) alive: a
// close becomes a hide until the application shuts down, and then the window
// closes with it.
func hideOnClose(native wailsWindow, name string, sink windowEventSink) func(*application.WindowEvent) {
	// Hooks run on the UI thread; the sink takes the service lock, so it is
	// called from a goroutine.
	return func(event *application.WindowEvent) {
		if sink.shutdownStarted() {
			return
		}
		event.Cancel()
		if sink.closeQuits(name) {
			return
		}
		native.Hide()
		go func() {
			sink.windowVisibilityChanged(name, false)
			sink.windowPutAway(name, true)
		}()
	}
}

// attachMainWindow keeps main alive (hide on close) and tracks its focus,
// visibility and bounds.
func attachMainWindow(main wailsWindow, sink windowEventSink) {
	mainWindow := main.window
	mainWindow.RegisterHook(events.Common.WindowClosing, hideOnClose(main, MainWindowName, sink))
	wireFocusAndVisibility(mainWindow, MainWindowName, sink)
	wireBoundsTracking(mainWindow, MainWindowName, sink)
}

func wireFocusAndVisibility(window application.Window, name string, sink windowEventSink) {
	window.OnWindowEvent(events.Common.WindowRuntimeReady, func(_ *application.WindowEvent) {
		sink.windowLoaded(name)
	})
	window.OnWindowEvent(events.Common.WindowFocus, func(_ *application.WindowEvent) {
		sink.windowFocused(name)
	})
	for _, hiddenEvent := range []events.WindowEventType{events.Common.WindowHide, events.Common.WindowMinimise} {
		window.OnWindowEvent(hiddenEvent, func(_ *application.WindowEvent) {
			sink.windowVisibilityChanged(name, false)
		})
	}
	for _, shownEvent := range []events.WindowEventType{
		events.Common.WindowShow, events.Common.WindowUnMinimise, events.Common.WindowRestore,
	} {
		window.OnWindowEvent(shownEvent, func(_ *application.WindowEvent) {
			sink.windowVisibilityChanged(name, true)
			sink.windowPutAway(name, false)
		})
	}
	// Not the common hide event: macOS sends it too for a window that another one covers, or that is on another Space
	// (windowDidChangeOcclusionState). The Windows one is WM_SHOWWINDOW, a window that is hidden indeed; Linux sends none.
	// The hide of a close is said by [hideOnClose], and that of the application by [watchApplicationHide].
	for _, putAway := range []events.WindowEventType{events.Common.WindowMinimise, events.Windows.WindowHide} {
		window.OnWindowEvent(putAway, func(_ *application.WindowEvent) {
			sink.windowPutAway(name, true)
		})
	}
}

func wireBoundsTracking(window application.Window, name string, sink windowEventSink) {
	reportBounds := func(_ *application.WindowEvent) {
		sink.windowBoundsChanged(name, wailsWindow{window: window}.Bounds())
	}
	window.OnWindowEvent(events.Common.WindowDidMove, reportBounds)
	window.OnWindowEvent(events.Common.WindowDidResize, reportBounds)
}

// wailsWindow adapts a Wails webview window to nativeWindow.
type wailsWindow struct {
	window application.Window
	paint  *pendingFirstPaint
	// kept says whether a close would be held for a question. Nil: a close of this window is never held.
	kept func() bool
}

// ownsPage reports whether a bound call came from this window's own page: the
// window Wails names for the call is this one, not another of the same name.
func (w wailsWindow) ownsPage(ctx context.Context) bool {
	caller, ok := ctx.Value(application.WindowKey).(*application.WebviewWindow)
	return ok && caller != nil && application.Window(caller) == w.window
}

func (w wailsWindow) Activate() {
	if !runsNativeWindows {
		// Show runs a window that has not run, and Wails then queues every
		// event for it (B-110).
		return
	}
	p := w.paint
	if p == nil {
		activateWindow(w.window)
		return
	}
	p.gate.invoke(func() {
		if !p.live() {
			return
		}
		if p.ready {
			p.orderIn(func() { activateWindow(w.window) })
		} else {
			p.presentation = firstPaintActivate
		}
	})
}

func activateWindow(window application.Window) {
	if window.IsMinimised() {
		window.UnMinimise()
	}
	window.Show()
	window.Focus()
}

func (w wailsWindow) Close() {
	p := w.paint
	if p == nil {
		w.window.Close()
		return
	}
	p.gate.invoke(func() {
		if p.live() {
			// A close that is held for a question leaves the window, and its first paint, to go on.
			if w.kept == nil || !w.kept() {
				p.close()
			}
			w.window.Close()
		}
	})
}

func (w wailsWindow) Hide() {
	p := w.paint
	if p == nil {
		hideWindow(w.window)
		return
	}
	p.gate.invoke(func() {
		if p.live() {
			p.presentation = firstPaintHide
			hideWindow(w.window)
		}
	})
}

// hideWindow is the one way in which a window of the host is put out of sight. A window that is covered, or on another Space, does not come here.
func hideWindow(window application.Window) {
	endPathPanel(window)
	window.Hide()
}

func (w wailsWindow) IsVisible() bool {
	return w.window.IsVisible() && !w.window.IsMinimised()
}

func (w wailsWindow) SetPosition(x, y int) {
	w.window.SetPosition(x, y)
}

func (w wailsWindow) Bounds() Bounds {
	bounds := w.window.Bounds()
	return Bounds{X: bounds.X, Y: bounds.Y, Width: bounds.Width, Height: bounds.Height}
}

// wailsEmitter broadcasts through the Wails event bus.
type wailsEmitter struct {
	app *application.App
}

func (e wailsEmitter) emit(name string, data any) {
	e.app.Event.Emit(name, data)
}

// watchApplicationHide tells sink when the person hides the application with all its windows (Command H on macOS, which
// no window is told of as its own), and when they have it back.
func watchApplicationHide(on func(events.ApplicationEventType, func(*application.ApplicationEvent)) func(), sink windowEventSink) {
	on(events.Mac.ApplicationDidHide, func(_ *application.ApplicationEvent) {
		sink.applicationPutAway(true)
	})
	on(events.Mac.ApplicationDidUnhide, func(_ *application.ApplicationEvent) {
		sink.applicationPutAway(false)
	})
}
