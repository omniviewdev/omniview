package hostruntime

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"runtime"
	"strconv"
	"strings"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// goosWindows is the name that runtime.GOOS has on Windows.
const goosWindows = "windows"

var errUserThemeExportWindow = errors.New("theme export requires a native window")

type userThemeCallerKey struct{}
type LoopbackToolCallerKey struct{}

type userThemeCaller struct {
	browserClient string
	nativeWindow  uint
}

// Only the host document can access its editable themes. A Wails window ID
// alone does not prove that a binding was reached through that document.
func UserThemeCallerMiddleware(server bool) application.Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet {
				switch {
				case isUserThemeDocument(r.URL.Path):
					w.Header().Add("Content-Security-Policy", "frame-ancestors 'none'")
				case strings.HasPrefix(r.URL.Path, "/_/") && pluginDocumentRequest(r):
					// A plugin document cannot inherit the host origin when
					// opened as a frame. ESM loaded by the shell is unaffected.
					w.Header().Add("Content-Security-Policy", "sandbox allow-scripts")
				}
			}
			if r.Method == http.MethodPost && r.URL.Path == "/wails/runtime" {
				if caller, allowed := userThemeRequestCaller(r, server); allowed {
					r = r.WithContext(context.WithValue(r.Context(), userThemeCallerKey{}, caller))
				} else if server && localInstallToolRequest(r) {
					r = r.WithContext(context.WithValue(r.Context(), LoopbackToolCallerKey{}, true))
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}

// Only known subresource destinations are exempt. Older webviews omit
// Sec-Fetch-Dest, so keep the document boundary when the destination is unknown.
func pluginDocumentRequest(r *http.Request) bool {
	switch r.Header.Get("Sec-Fetch-Dest") {
	case "script", "style", "image", "font", "audio", "video":
		return false
	default:
		return true
	}
}

// First-party CLI clients can install a local archive on a loopback-only server.
// This exception never grants access to registry credentials, receipts, or personal themes.
func localInstallToolRequest(r *http.Request) bool {
	mediaType, _, _ := strings.Cut(r.Header.Get("Content-Type"), ";")
	if localThemeServerOrigin(r) == "" || r.Header.Get("X-Wails-Client-Id") == "" ||
		!strings.EqualFold(strings.TrimSpace(mediaType), "application/json") {
		return false
	}
	for _, name := range []string{"Origin", "Referer", "Sec-Fetch-Site", "Forwarded", "X-Forwarded-For"} {
		if len(r.Header.Values(name)) != 0 {
			return false
		}
	}
	// Node's fetch sets a mode but sends no browser site, origin, or referrer.
	mode := r.Header.Get("Sec-Fetch-Mode")
	return mode == "" || mode == "cors"
}

func isUserThemeDocument(path string) bool {
	return path == "/" || path == "/index.html"
}

func userThemeRequestCaller(r *http.Request, server bool) (userThemeCaller, bool) {
	var caller userThemeCaller
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" {
		return caller, false
	}
	if server {
		origin := localThemeServerOrigin(r)
		client := r.Header.Get("x-wails-client-id")
		if origin == "" || client == "" || len(client) > 64 || !requestFromThemeDocument(r, origin, true) {
			return caller, false
		}
		caller.browserClient = client
		return caller, true
	}

	// The native asset transport stamps this header with the hosting WebView
	// ID. The frame still needs the application origin, not an opaque origin
	// such as a sandboxed plugin iframe's Origin: null.
	window, err := strconv.ParseUint(r.Header.Get("x-wails-window-id"), 10, strconv.IntSize)
	origin := "wails://localhost"
	if runtime.GOOS == goosWindows {
		origin = "http://wails.localhost"
	}
	if err != nil || window == 0 || !requestFromThemeDocument(r, origin, false) {
		return caller, false
	}
	caller.nativeWindow = uint(window)
	return caller, true
}

func requestFromThemeDocument(r *http.Request, origin string, requireOrigin bool) bool {
	origins := r.Header.Values("Origin")
	if len(origins) > 1 || (len(origins) == 1 && origins[0] != origin) || (requireOrigin && len(origins) == 0) {
		return false
	}
	// Browsers send the same-origin document URL by default. The native
	// transport can omit Referer when it supplies the trusted custom origin.
	referrers := r.Header.Values("Referer")
	if len(referrers) == 0 {
		return !requireOrigin && len(origins) == 1
	}
	if len(referrers) != 1 {
		return false
	}
	referrer, err := url.Parse(referrers[0])
	return err == nil && referrer.User == nil && referrer.Scheme+"://"+referrer.Host == origin && isUserThemeDocument(referrer.Path)
}

func localThemeServerOrigin(r *http.Request) string {
	local, ok := r.Context().Value(http.LocalAddrContextKey).(*net.TCPAddr)
	if !ok || local == nil || !local.IP.IsLoopback() {
		return ""
	}
	peer, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil || !peer.Addr().Unmap().IsLoopback() {
		return ""
	}
	host, rawPort, err := net.SplitHostPort(r.Host)
	if err != nil {
		return ""
	}
	port, err := strconv.ParseUint(rawPort, 10, 16)
	if err != nil || int(port) != local.Port {
		return ""
	}
	if host != "localhost" {
		address, parseErr := netip.ParseAddr(host)
		if parseErr != nil || !address.Unmap().IsLoopback() {
			return ""
		}
	}
	if r.TLS != nil {
		return "https://" + r.Host
	}
	return "http://" + r.Host
}

func AuthorizeUserThemeCaller(ctx context.Context, app *application.App) bool {
	caller, ok := ctx.Value(userThemeCallerKey{}).(userThemeCaller)
	if !ok {
		return false
	}
	window, ok := ctx.Value(application.WindowKey).(application.Window)
	if !ok || window == nil {
		return false
	}
	if caller.browserClient != "" {
		// The browser's Wails events connection supplies the live window; a
		// header alone or Wails' native-window fallback cannot authorize a call.
		current := application.GetBrowserWindow(caller.browserClient)
		return current != nil && window == current
	}
	native, ok := window.(*application.WebviewWindow)
	if !ok || native == nil || caller.nativeWindow != native.ID() {
		return false
	}
	current, exists := app.Window.GetByID(native.ID())
	return exists && current == native
}

func ChooseUserThemeExportDirectory(ctx context.Context) (string, error) {
	window, ok := ctx.Value(application.WindowKey).(*application.WebviewWindow)
	if !ok || window == nil {
		return "", errUserThemeExportWindow
	}
	return application.Get().Dialog.OpenFile().SetTitle("Export Theme").AttachToWindow(window).
		CanChooseDirectories(true).CanChooseFiles(false).CanCreateDirectories(true).PromptForSingleSelection()
}
