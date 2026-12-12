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
	"strings"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"github.com/omniviewdev/omniview/backend/window"
)

const (
	profilePrefix   = "omniview-consent-"
	windowWidth     = 660
	windowHeight    = 580
	windowMinWidth  = 500
	windowMinHeight = 380
)

// RunChild handles the native process mode before the normal host starts.
func RunChild(args []string, assets embed.FS) (bool, int) {
	if !isChild(args) {
		return false, 0
	}
	if len(args) != 1 {
		return true, exitFailure
	}
	return true, runChild(assets)
}

func runChild(assets embed.FS) int {
	profile, err := childProfile()
	if err != nil {
		return exitFailure
	}
	request, err := receivePrompt(os.Stdin, os.Stdout)
	if err != nil {
		return exitFailure
	}
	files, err := consentFiles(assets)
	if err != nil {
		return exitFailure
	}
	ctx, cancel := promptContext(request, os.Stdin)
	defer cancel()
	dialog := newDialog(ctx, files, request)
	app, finish, ok := newWailsDialog(profile, dialog, dialog, os.Stdout)
	if !ok {
		return exitFailure
	}
	openConsentWindow(app, dialog)
	return runWailsDialog(app, dialog, finish)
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

func receivePrompt(input, output *os.File) (prompt, error) {
	if !pipe(input) || !pipe(output) {
		return prompt{}, errUnavailable
	}
	var request prompt
	if err := readPacket(input, maxPromptBytes, &request); err != nil || request.Challenge == "" ||
		request.Request.ID == "" || !time.Now().Before(request.Deadline) {
		return prompt{}, errUnavailable
	}
	return request, nil
}

func pipe(file *os.File) bool {
	info, err := file.Stat()
	return err == nil && info.Mode()&os.ModeNamedPipe != 0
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

func promptContext(request prompt, parent io.Reader) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithDeadline(context.Background(), request.Deadline)
	go func() {
		// The parent sends exactly one frame and holds the pipe. EOF or any
		// unexpected data is revocation, never another prompt or decision.
		var unexpected [1]byte
		_, _ = parent.Read(unexpected[:])
		cancel()
	}()
	return ctx, cancel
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
	finish := sync.OnceFunc(func() {
		if proof, err := encodePayload(d.proof(), maxProofBytes); err == nil {
			_ = writePacket(output, proof)
		}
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

func openConsentWindow(app *application.App, d *dialog) *application.WebviewWindow {
	view := window.NewWebviewWindow(app, application.WebviewWindowOptions{
		Name: "action-consent", Title: "Omniview — Action Confirmation", URL: consentStartURL,
		Width: windowWidth, Height: windowHeight, MinWidth: windowMinWidth, MinHeight: windowMinHeight,
		Hidden: true, AlwaysOnTop: true, DefaultContextMenuDisabled: true,
		Permissions: map[application.PermissionType]application.Permission{
			application.PermissionMicrophone:    application.PermissionDeny,
			application.PermissionCamera:        application.PermissionDeny,
			application.PermissionGeolocation:   application.PermissionDeny,
			application.PermissionNotifications: application.PermissionDeny,
			application.PermissionClipboardRead: application.PermissionDeny,
		},
		Windows: consentWindowsOptions(),
	})
	d.bindWindow(view.ID())
	view.RegisterHook(events.Common.WindowClosing, func(*application.WindowEvent) { d.revoke() })
	prepareNativeWindow(view, d)
	go showConsentWhenReady(view, d)
	return view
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

func showConsentWhenReady(view *application.WebviewWindow, d *dialog) {
	select {
	case <-d.ready:
		application.InvokeAsync(func() {
			// Recheck once queued to the main thread: a revoked document must
			// not flash onto the screen after the window began to close.
			if d.canShow() {
				view.Show()
				view.Focus()
			}
		})
	case <-d.ctx.Done():
	case <-d.chosen:
	}
}

func runWailsDialog(app *application.App, dialog *dialog, finish func()) int {
	go func() {
		select {
		case <-dialog.ctx.Done():
			dialog.revoke()
		case <-dialog.chosen:
		}
		application.InvokeAsync(app.Quit)
	}()
	if app.Run() != nil {
		return exitFailure
	}
	// Windows' last-window return can skip PostShutdown. On Cocoa the
	// callback may be the only place to write; finish is one-shot.
	finish()
	return 0
}
