//go:build !server && !mcp && ((darwin && !ios && cgo && !purego && !private_mac_apis) || windows)

package consent

import (
	"context"
	"embed"
	"encoding/json"
	"io/fs"
	"net/http"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/window"
)

const (
	nativeProofArgument = "--test-consent-native-proof"
	nativeProofTimeout  = 15 * time.Second
	nativeProofClose    = "native-close"
)

//go:embed testdata
var nativeFixture embed.FS

func TestMain(m *testing.M) {
	// Only the test executable can launch a second webview in the child.
	if len(os.Args) == 2 && os.Args[1] == nativeProofArgument {
		os.Exit(runNativeProof())
	}
	os.Exit(m.Run())
}

func TestNativeConsentWindowProvenance(t *testing.T) {
	require.True(t, checkNativeConsent(t, "native-proof"),
		"the consent document must appear and succeed only after the second window was refused")
}

func TestNativeConsentWindowCloseDenies(t *testing.T) {
	require.False(t, checkNativeConsent(t, nativeProofClose))
}

func checkNativeConsent(t *testing.T, requestID string) bool {
	t.Helper()
	if testing.Short() {
		t.Skip("slow: starts real native webviews")
	}
	if os.Getenv("OMNIVIEW_TEST_NATIVE_CONSENT") != "1" {
		t.Skip("requires a GUI session; set OMNIVIEW_TEST_NATIVE_CONSENT=1")
	}
	// The subprocess must load packaged assets even if its parent uses Vite.
	t.Setenv("FRONTEND_DEVSERVER_URL", "http://127.0.0.1:1")
	ctx, cancel := context.WithTimeout(t.Context(), nativeProofTimeout)
	defer cancel()
	allowed, err := present(ctx, nativeProofArgument, actions.Confirmation{
		ID: requestID, ArgumentsJSON: testArguments, Stage: "exact",
	})
	require.NoError(t, err)
	return allowed
}

func runNativeProof() int {
	profile, err := childProfile()
	if err != nil {
		return exitFailure
	}
	request, err := receivePrompt(os.Stdin, os.Stdout)
	if err != nil {
		return exitFailure
	}
	files, err := fs.Sub(nativeFixture, "testdata")
	if err != nil {
		return exitFailure
	}
	ctx, cancel := promptContext(request, os.Stdin)
	defer cancel()
	proof := &twoWindowProof{
		dialog: newDialog(ctx, files, request), cancel: cancel, foreignVerified: make(chan struct{}, 1),
		shown: make(chan struct{}, 1),
	}
	app, finish, ok := newWailsDialog(profile, proof.dialog, proof, os.Stdout)
	if !ok {
		return exitFailure
	}
	proof.view = openConsentWindow(app, proof.dialog)
	proof.view.OnWindowEvent(events.Common.WindowShow, proof.windowShown)
	if request.Request.ID != nativeProofClose {
		foreign := window.NewWebviewWindow(app, application.WebviewWindowOptions{
			Name: "test-plugin-window", Title: "Test plugin window", URL: documentPath, Hidden: true,
		})
		proof.foreignID = strconv.FormatUint(uint64(foreign.ID()), 10)
	}
	return runWailsDialog(app, proof.dialog, finish)
}

type twoWindowProof struct {
	dialog          *dialog
	cancel          context.CancelFunc
	foreignVerified chan struct{}
	foreignID       string
	view            *application.WebviewWindow
	shown           chan struct{}
}

func (p *twoWindowProof) windowShown(*application.WindowEvent) {
	if !p.view.IsVisible() {
		return
	}
	if p.dialog.prompt.Request.ID == nativeProofClose {
		p.view.Close()
		return
	}
	select {
	case p.shown <- struct{}{}:
	default:
	}
}

func (p *twoWindowProof) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	stamp := r.Header.Get(nativeWindowID)
	if p.foreignID != "" && stamp == p.foreignID && p.serveForeign(w, r) {
		return
	}
	if stamp == p.dialog.windowID && r.URL.Path == requestPath && p.view.IsVisible() {
		p.cancel()
		w.WriteHeader(http.StatusForbidden)
		return
	}
	if stamp == p.dialog.windowID && r.URL.Path == "/__native-proof/wait" {
		for _, proof := range []chan struct{}{p.foreignVerified, p.shown} {
			select {
			case <-proof:
			case <-p.dialog.ctx.Done():
				w.WriteHeader(http.StatusGone)
				return
			}
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	p.dialog.ServeHTTP(w, r)
}

func (p *twoWindowProof) serveForeign(w http.ResponseWriter, r *http.Request) bool {
	switch r.URL.Path {
	case documentPath:
		document, err := fs.ReadFile(p.dialog.assets, "foreign.html")
		if err != nil {
			p.cancel()
			return true
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(document)
	case "/__native-proof/attack":
		w.Header().Set("Content-Type", jsonContentType)
		_ = json.NewEncoder(w).Encode(map[string]string{
			"id": p.dialog.windowID, "challenge": p.dialog.prompt.Challenge,
		})
	case "/__native-proof/report":
		const refused = "403"
		if r.URL.Query().Get("read") != refused || r.URL.Query().Get("answer") != refused {
			p.cancel()
			return true
		}
		select {
		case p.foreignVerified <- struct{}{}:
		default:
		}
		w.WriteHeader(http.StatusNoContent)
	default:
		return false
	}
	return true
}
