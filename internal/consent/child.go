//go:build !server && !mcp && ((darwin && !ios && cgo && !purego && !private_mac_apis) || (linux && !android && cgo && !purego) || windows)

package consent

import (
	"context"
	"embed"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/window"
)

const (
	profilePrefix   = "omniview-consent-"
	windowWidth     = 460
	windowHeight    = 300
	windowMinWidth  = windowWidth // The page is sized for this width.
	windowMinHeight = 220
	// windowMaxHeight is the tallest the window grows to fit its content. A
	// taller page scrolls its details inside the window.
	windowMaxHeight = 720
	// dragHeight is the strip along the top edge that moves the window where
	// the title bar is hidden: the page is the whole window.
	dragHeight = 28
	// halves is the number of equal parts that centering splits a span into.
	halves = 2
	// The host window's colour (main.go): the first frame is never white.
	backgroundRed   = 13
	backgroundGreen = 17
	backgroundBlue  = 23
)

// RunChild handles the native process mode before the normal host starts.
func RunChild(args []string, assets embed.FS) (bool, int) {
	if !isChild(args) {
		return false, 0
	}
	if len(args) != 1 {
		return true, exitFailure
	}
	if args[0] == systemArgument {
		return true, runSystemChild()
	}
	return true, runChild(assets)
}

// runChild is a warm child's whole life. The app, the hidden window and its
// document start at once, before the host has anything to ask; the one prompt
// frame is read while they load. Each child serves one prompt, then exits.
func runChild(assets embed.FS) int {
	profile, err := childProfile()
	if err != nil || !pipe(os.Stdin) || !pipe(os.Stdout) {
		return exitFailure
	}
	files, err := consentFiles(assets)
	if err != nil {
		return exitFailure
	}
	dialog := newDialog(context.Background(), files)
	defer dialog.stop()
	app, finish, ok := newWailsDialog(profile, dialog, dialog, os.Stdout)
	if !ok {
		return exitFailure
	}
	view := openConsentWindow(app, dialog)
	go dialog.receive(os.Stdin)
	return runWailsDialog(app, view, dialog, finish)
}

func childProfile() (string, error) {
	// The launcher creates a fresh OS-private directory and scrubs the child
	// environment before exec. Never mistake a direct, regular launch for it.
	profile, err := os.Getwd()
	if err != nil || !strings.HasPrefix(filepath.Base(profile), profilePrefix) || os.Getenv("FRONTEND_DEVSERVER_URL") != "" {
		return "", errUnavailable
	}
	return profile, nil
}

func pipe(file *os.File) bool {
	info, err := file.Stat()
	return err == nil && info.Mode()&os.ModeNamedPipe != 0
}

// receive reads the one frame the parent sends and arms the dialog with it,
// then holds the pipe, on which only the changes of a followed prompt may come, and for another one the wish to see its window. EOF or any unexpected data is revocation, never another
// prompt or decision; so is EOF, or a frame that cannot be shown, before the
// prompt. Either way the dialog ends without a proof.
func (d *dialog) receive(parent io.Reader) {
	defer d.stop()
	var frame promptFrame
	if readPacket(parent, maxPromptBytes, &frame) != nil || !frame.valid() {
		return
	}
	d.arm(frame)
	for frame.Followed {
		var change access.EndChange
		if readPacket(parent, maxPromptBytes, &change) != nil {
			return
		}
		d.follow(change)
	}
	var more [1]byte
	for {
		if n, _ := parent.Read(more[:]); n != 1 || more[0] != raise {
			return
		}
		isMeant, err := readRaise(parent, frame.Request.ID)
		if err != nil {
			return
		}
		// The window comes to the front for its own question alone.
		if isMeant {
			d.toFront()
		}
	}
}

func consentFiles(assets embed.FS) (fs.FS, error) {
	files, err := fs.Sub(assets, "dist")
	if err != nil {
		return nil, errUnavailable
	}
	info, err := fs.Stat(files, strings.TrimPrefix(documentPath, "/"))
	if err != nil || !info.Mode().IsRegular() {
		return nil, errUnavailable
	}
	return files, nil
}

type dialogPlatformOptions struct {
	mac     application.MacOptions
	windows application.WindowsOptions
	linux   application.LinuxOptions
}

func newWailsDialog(profile string, d *dialog, handler http.Handler, output io.Writer) (*application.App, func(), bool) {
	platform, ok := nativeOptions(profile)
	if !ok {
		return nil, nil, false
	}
	var writing sync.Mutex
	finished := false
	d.beat = func() {
		writing.Lock()
		defer writing.Unlock()
		if !finished {
			_, _ = output.Write(beat[:])
		}
	}
	finish := sync.OnceFunc(func() {
		writing.Lock()
		defer writing.Unlock()
		finished = true
		d.report(output)
	})
	options := application.Options{
		Name:    "Omniview Action Confirmation",
		Mac:     platform.mac,
		Windows: platform.windows,
		Linux:   platform.linux,
		// Stdout is the private proof pipe; Wails must never log to it.
		Logger: slog.New(slog.DiscardHandler),
		// Never delegate to Wails' normal routes, default index or dev proxy.
		Assets: application.AssetOptions{
			DisableLogging: true,
			Middleware:     func(http.Handler) http.Handler { return handler },
		},
		OnShutdown:   d.revoke,
		PostShutdown: finish,
	}
	return application.New(options), finish, true
}

// report writes the decision. A child that never received a prompt has none, and one that lost its page has none of the person.
func (d *dialog) report(output io.Writer) {
	if !d.isArmed() || d.unanswered() {
		return
	}
	if proof, err := encodePayload(d.proof(), maxProofBytes); err == nil {
		_ = writePacket(output, proof)
	}
}

func openConsentWindow(app *application.App, d *dialog) *application.WebviewWindow {
	view := window.NewWebviewWindow(app, consentWindowOptions())
	d.bindWindow(view.ID())
	d.onResize = func() {
		application.InvokeAsync(func() { fitToContent(app, view, d) })
	}
	d.onRaise = func() {
		application.InvokeAsync(func() {
			// A covered window is not brought forward: it would take the keys of the person, who does not see it.
			if d.canShow() && !d.isCovered() && view.IsVisible() {
				view.Focus()
			}
		})
	}
	view.RegisterHook(events.Common.WindowClosing, func(*application.WindowEvent) { d.revoke() })
	d.onDrawn = func() {
		// Before the page is answered: a covered window has its size when the page waits for it to be painted.
		application.InvokeSync(func() {
			offerClose(view, false)
			if d.canShow() && d.isCovered() {
				d.given = placeWindow(app, view, d.placement(), d.contentHeight())
			}
		})
	}
	prepareNativeWindow(view, d)
	go showConsentWhenReady(app, view, d)
	return view
}

// consentWindowOptions is a compact window that is its page: on macOS the
// title bar is hidden under the content and carries no buttons, as in the
// Settings window (backend/window/wails.go). Closing it still denies, by the
// close hook, the Deny button or Quit.
func consentWindowOptions() application.WebviewWindowOptions {
	options := application.WebviewWindowOptions{
		Name: "action-consent", Title: windowTitle, URL: consentStartURL,
		Width: windowWidth, Height: windowHeight, MinWidth: windowMinWidth, MinHeight: windowMinHeight,
		Hidden: true, AlwaysOnTop: true, DefaultContextMenuDisabled: true,
		BackgroundColour:      application.NewRGB(backgroundRed, backgroundGreen, backgroundBlue),
		MinimiseButtonState:   application.ButtonHidden,
		MaximiseButtonState:   application.ButtonHidden,
		FullscreenButtonState: application.ButtonHidden,
		Permissions: map[application.PermissionType]application.Permission{
			application.PermissionMicrophone:    application.PermissionDeny,
			application.PermissionCamera:        application.PermissionDeny,
			application.PermissionGeolocation:   application.PermissionDeny,
			application.PermissionNotifications: application.PermissionDeny,
			application.PermissionClipboardRead: application.PermissionDeny,
		},
		Mac: application.MacWindow{
			TitleBar:                application.MacTitleBarHidden,
			InvisibleTitleBarHeight: dragHeight,
			// Show on the user's current Space, over a full-screen host too.
			CollectionBehavior: application.MacWindowCollectionBehaviorMoveToActiveSpace |
				application.MacWindowCollectionBehaviorFullScreenAuxiliary,
		},
		Windows: consentWindowsOptions(),
	}
	if runtime.GOOS == "darwin" {
		options.CloseButtonState = application.ButtonHidden
	}
	return options
}

func consentWindowsOptions() application.WindowsWindow {
	return application.WindowsWindow{
		DisableMenu: true,
		Permissions: map[application.CoreWebView2PermissionKind]application.CoreWebView2PermissionState{
			application.CoreWebView2PermissionKindUnknownPermission: application.CoreWebView2PermissionStateDeny,
			application.CoreWebView2PermissionKindMicrophone:        application.CoreWebView2PermissionStateDeny,
			application.CoreWebView2PermissionKindCamera:            application.CoreWebView2PermissionStateDeny,
			application.CoreWebView2PermissionKindGeolocation:       application.CoreWebView2PermissionStateDeny,
			application.CoreWebView2PermissionKindNotifications:     application.CoreWebView2PermissionStateDeny,
			application.CoreWebView2PermissionKindOtherSensors:      application.CoreWebView2PermissionStateDeny,
			application.CoreWebView2PermissionKindClipboardRead:     application.CoreWebView2PermissionStateDeny,
		},
	}
}

// showConsentWhenReady shows the window only once its page has the prompt and
// has drawn it, or painted it where the window can wait unseen on the screen, so
// that nothing blank or half-styled ever flashes.
func showConsentWhenReady(app *application.App, view *application.WebviewWindow, d *dialog) {
	var cover func(bool)
	if coversWindow {
		cover = func(covered bool) {
			application.InvokeAsync(func() {
				// The window that was uncovered meanwhile stays as it is.
				if d.isCovered() == covered {
					view.SetTitle(d.title())
					coverWindow(view, covered)
				}
			})
		}
	}
	if !d.awaitShowable(cover) {
		return
	}
	application.InvokeAsync(func() {
		// Recheck once queued to the main thread: a revoked document must
		// not flash onto the screen after the window began to close.
		if d.canShow() {
			d.given = placeWindow(app, view, d.placement(), d.contentHeight())
			// No smaller than it is shown: its facts and its commands stay in view together.
			view.SetMinSize(windowMinWidth, view.Bounds().Height)
			// A page that has not drawn has no Cancel: the window then has its own way to say no.
			if !d.isDrawn() {
				offerClose(view, true)
			}
			d.show(func() {
				if coversWindow {
					view.SetTitle(d.title())
					uncoverWindow(view)
				}
				view.Show()
				view.Focus()
			})
		}
	})
}

// placeWindow gives the hidden window the height its content needs and moves
// it over the host window that asked, so it is shown once, at its final size
// and place. Without an anchor the window stays centered on the screen where it
// was created, and without a reported height it keeps the default one.
func placeWindow(app *application.App, view *application.WebviewWindow, anchor *application.Rect, content int) givenSize {
	frame := view.Bounds()
	around := center(frame)
	if anchor != nil {
		around = center(*anchor)
	}
	area := workAreaAt(app, around)
	height := frame.Height
	if content > 0 {
		height = heightFor(content, area)
	}
	if height != frame.Height {
		view.SetSize(frame.Width, height)
	}
	switch {
	case anchor != nil:
		x, y := centered(*anchor, area, frame.Width, height)
		view.SetPosition(x, y)
	case height != frame.Height:
		view.Center()
	}
	return givenSize{width: frame.Width, height: height, before: frame.Height}
}

// givenSize is the size that the host gave the window, and the height it had before: some platforms still say that one for a moment.
type givenSize struct{ width, height, before int }

// byHand says that the window has another size than the host gave it, so a person sized it. A scaled screen can round by one.
func (g givenSize) byHand(frame application.Rect) bool {
	near := func(a, b int) bool { return a-b <= 1 && b-a <= 1 }
	return !near(frame.Width, g.width) || !near(frame.Height, g.height) && !near(frame.Height, g.before)
}

// fitToContent resizes the shown window to the latest height its page asked
// for, keeping its top edge where the user sees it. A window not shown yet takes
// the height when it is shown, and one that a person sized keeps its size.
func fitToContent(app *application.App, view *application.WebviewWindow, d *dialog) {
	content := d.contentHeight()
	if content == 0 || !view.IsVisible() {
		return
	}
	frame := view.Bounds()
	if d.given.byHand(frame) {
		return
	}
	top, height := fitted(frame.Y, content, workAreaAt(app, center(frame)))
	if height == frame.Height && top == frame.Y {
		return
	}
	view.SetSize(frame.Width, height)
	d.given.height, d.given.before = height, frame.Height
	// Platforms differ in which edge a resize keeps. The top is the one that stays.
	view.SetPosition(frame.X, top)
}

func center(rect application.Rect) application.Point {
	return application.Point{X: rect.X + rect.Width/halves, Y: rect.Y + rect.Height/halves}
}

// workAreaAt is the visible part of the screen nearest point. Where there is
// no screen to ask it is everything, so nothing is clamped.
func workAreaAt(app *application.App, point application.Point) application.Rect {
	if screen := app.Screen.ScreenNearestDipPoint(point); screen != nil {
		return screen.WorkArea
	}
	const unbounded = 1 << 20
	return application.Rect{X: -unbounded, Y: -unbounded, Width: unbounded * halves, Height: unbounded * halves}
}

// heightFor is the window height that shows content pixels of page: no less
// than a window may be, no more than it grows to, and never taller than the
// screen's visible area.
func heightFor(content int, area application.Rect) int {
	return min(clamp(content, windowMinHeight, windowMaxHeight), area.Height)
}

// fitted is the top edge and height for a window whose top edge is at top,
// when its content needs content pixels. The top edge stays unless the bottom
// would pass the visible area even at the smallest window.
func fitted(top, content int, area application.Rect) (int, int) {
	bottom := area.Y + area.Height
	height := heightFor(content, area)
	if room := bottom - top; height > room {
		height = min(max(room, windowMinHeight), area.Height)
	}
	return min(top, bottom-height), height
}

// centered is the top-left corner that centers a width by height window over
// anchor while keeping it inside area, the visible part of the screen. A window
// larger than the area sticks to its top-left.
func centered(anchor, area application.Rect, width, height int) (int, int) {
	x := anchor.X + (anchor.Width-width)/halves
	y := anchor.Y + (anchor.Height-height)/halves
	return clamp(x, area.X, area.X+area.Width-width), clamp(y, area.Y, area.Y+area.Height-height)
}

func clamp(value, low, high int) int {
	return max(low, min(value, high))
}

func runWailsDialog(app *application.App, view *application.WebviewWindow, dialog *dialog, finish func()) int {
	go func() {
		select {
		case <-dialog.ctx.Done():
			dialog.revoke()
		case <-dialog.chosen:
		}
		application.InvokeAsync(func() {
			// The decision is made. Do not leave the dialog up while the
			// process shuts down and the host reads the proof.
			if view != nil {
				view.Hide()
			}
			app.Quit()
		})
	}()
	if app.Run() != nil {
		return exitFailure
	}
	// Windows' last-window return can skip PostShutdown. On Cocoa the
	// callback may be the only place to write; finish is one-shot.
	finish()
	if !dialog.isArmed() {
		return exitFailure
	}
	return 0
}
