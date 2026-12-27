//go:build !server && !mcp && ((darwin && !ios && cgo && !purego && !private_mac_apis) || windows)

package consent

import (
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/window"
)

const (
	// The consent window must be refused a second window's attack before the
	// document may answer; the closing variant has no second window.
	nativeProofArgument = "--test-consent-native-proof"
	nativeCloseArgument = "--test-consent-native-close"
	// nativeWarmArgument is followed by a directory. The child leaves a marker
	// there once its document is loaded and waiting for a prompt.
	nativeWarmArgument = "--test-consent-native-warm="
	nativeWarmMarker   = "document-waiting"
	// nativeFitArgument is followed by a directory too. The child records the
	// window's bounds there, when it is shown and after each resize.
	nativeSystemArgument = "--test-consent-native-system"
	// nativeLateArgument is followed by how long the page's request for its question is held back.
	nativeLateArgument = "--test-consent-native-late="
	nativeProofLate    = "native-late"
	nativeFitArgument  = "--test-consent-native-fit="
	nativeBoundsLog    = "bounds.txt"
	nativeProofTimeout = 15 * time.Second
	nativeProofClose   = "native-close"
	nativeProofWarm    = "native-warm"
	nativeProofFit     = "native-fit"
)

//go:embed testdata
var nativeFixture embed.FS

// registerNativeModes adds the children that only the test executable can
// launch: a second webview in the child.
func registerNativeModes(modes map[string]func(rest string) int) {
	modes[nativeSystemArgument] = func(string) int { return runSystemChild() }
	modes[nativeProofArgument] = func(string) int { return runNativeProof("", true) }
	modes[nativeCloseArgument] = func(string) int { return runNativeProof("", false) }
	modes[nativeWarmArgument] = func(dir string) int { return runNativeProof(dir, false) }
	modes[nativeFitArgument] = func(dir string) int { return runNativeProof(dir, false) }
	modes[nativeLateArgument] = func(held string) int {
		late, err := time.ParseDuration(held)
		if err != nil {
			return exitFailure
		}
		return runNativeLate(late)
	}
}

// A busy machine is late with a page, and the child must live through it: before unaskedGrace the window waits covered, and after it it is shown empty, to be
// refused. Either way the question still comes, and can be answered.
func TestNativeConsentWindowWaitsForALatePage(t *testing.T) {
	for _, held := range []time.Duration{time.Second, 4 * time.Second} {
		t.Run(held.String(), func(t *testing.T) {
			require.True(t, checkNativeConsent(t, nativeLateArgument+held.String(), nativeProofLate))
		})
	}
}

func TestNativeConsentWindowProvenance(t *testing.T) {
	require.True(t, checkNativeConsent(t, nativeProofArgument, "native-proof"),
		"the consent document must appear and succeed only after the second window was refused")
}

func TestNativeConsentWindowCloseDenies(t *testing.T) {
	require.False(t, checkNativeConsent(t, nativeCloseArgument, nativeProofClose))
}

// A warm child has its document loaded, and the page waiting for a prompt,
// before the host has one. The prompt must still appear and be answered.
func TestNativeWarmConsentWindowTakesALatePrompt(t *testing.T) {
	skipWithoutNativeConsent(t)
	dir := t.TempDir()
	p := newPresenter(nativeWarmArgument+dir, nil)
	defer p.close()
	p.replenish()
	require.NoError(t, waitForFile(t.Context(), filepath.Join(dir, nativeWarmMarker)))

	ctx, cancel := context.WithTimeout(t.Context(), nativeProofTimeout)
	defer cancel()
	allowed, err := p.Approve(ctx, access.Confirmation{
		ID: nativeProofWarm, Kind: "window", ArgumentsJSON: testArguments, Stage: "exact",
	})
	require.NoError(t, err)
	require.True(t, allowed)
}

// The window is shown already as tall as its content, and then follows the
// heights the page reports, within the range a window may be, with its top edge
// where it was.
func TestNativeConsentWindowFitsItsContent(t *testing.T) {
	skipWithoutNativeConsent(t)
	dir := t.TempDir()
	host := application.Rect{X: 50, Y: 50, Width: 900, Height: 500}
	p := newPresenter(nativeFitArgument+dir, func() (application.Rect, bool) { return host, true })
	defer p.close()
	p.replenish()
	require.NoError(t, waitForFile(t.Context(), filepath.Join(dir, nativeWarmMarker)))

	ctx, cancel := context.WithTimeout(t.Context(), nativeProofTimeout)
	defer cancel()
	allowed, err := p.Approve(ctx, access.Confirmation{
		ID: nativeProofFit, Kind: "window", ArgumentsJSON: testArguments, Stage: "exact",
	})
	require.NoError(t, err)
	require.True(t, allowed)

	log, err := os.ReadFile(filepath.Join(dir, nativeBoundsLog))
	require.NoError(t, err)
	type bounds struct{ x, top, width, height int }
	var shown, area bounds
	var settled []bounds
	for _, line := range strings.Split(strings.TrimSpace(string(log)), "\n") {
		var label string
		var b bounds
		_, scanErr := fmt.Sscanf(line, "%s %d %d %d %d", &label, &b.x, &b.top, &b.width, &b.height)
		require.NoError(t, scanErr, line)
		switch label {
		case "shown":
			shown = b
		case "area":
			area = b
		default:
			settled = append(settled, b)
		}
	}
	require.Equal(t, 420, shown.height, "the window must be shown at the height its content reported")
	// The host window's center, less half of the window.
	require.Equal(t, host.Y+(host.Height-420)/2, shown.top)
	require.Len(t, settled, 3)
	for i, asked := range []int{520, windowMinHeight, windowMaxHeight} {
		// It grows no further than the screen goes on under its top edge, and no further up than the smallest window needs: a low screen leaves less than it asks for.
		bottom := area.top + area.height
		height := min(asked, area.height, max(bottom-shown.top, windowMinHeight))
		require.Equal(t, height, settled[i].height)
		require.Equal(t, min(shown.top, bottom-height), settled[i].top, "a resize keeps the top edge, unless the screen ends before the bottom")
		require.Equal(t, shown.x, settled[i].x)
		require.Equal(t, shown.width, settled[i].width)
	}
}

// The system's own dialog says that it is on screen for as long as it is, and goes with its question. Nobody answers it here.
func TestNativeSystemDialogShowsItself(t *testing.T) {
	skipWithoutNativeConsent(t)
	p := newPresenter(nativeSystemArgument, nil)
	defer p.close()
	p.silenceLimit = 2 * time.Second
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
	defer cancel()
	changes := make(chan access.EndChange, 1)
	changes <- access.EndChange{Raise: true, Title: "Quit and stop 1 running operation?", Operations: nil}
	_, err := p.ApproveEnd(ctx, access.Confirmation{
		ID: "native-system", Kind: "window", Stage: "end-operations", Title: "Quit and stop 1 running operation?", Label: "Stop and quit",
	}, changes)
	require.ErrorIs(t, err, context.DeadlineExceeded, "the dialog did not show itself, or did not stay")
}

func skipWithoutNativeConsent(t *testing.T) {
	t.Helper()
	if testing.Short() {
		t.Skip("slow: starts real native webviews")
	}
	if os.Getenv("OMNIVIEW_TEST_NATIVE_CONSENT") != "1" {
		t.Skip("requires a GUI session; set OMNIVIEW_TEST_NATIVE_CONSENT=1")
	}
	// The subprocess must load packaged assets even if its parent uses Vite.
	t.Setenv("FRONTEND_DEVSERVER_URL", "http://127.0.0.1:1")
}

func checkNativeConsent(t *testing.T, argument, requestID string) bool {
	t.Helper()
	skipWithoutNativeConsent(t)
	ctx, cancel := context.WithTimeout(t.Context(), nativeProofTimeout)
	defer cancel()
	p := newPresenter(argument, nil)
	defer p.close()
	allowed, err := p.Approve(ctx, access.Confirmation{
		ID: requestID, Kind: "window", ArgumentsJSON: testArguments, Stage: "exact",
	})
	require.NoError(t, err)
	return allowed
}

// runNativeProof is the consent child with a second window beside it when
// foreign is set, and, when warmDir is, a marker left once the page waits.
func runNativeProof(warmDir string, foreign bool) int { return runNativeChild(warmDir, foreign, 0) }

func runNativeLate(late time.Duration) int { return runNativeChild("", false, late) }

func runNativeChild(warmDir string, foreign bool, late time.Duration) int {
	profile, err := childProfile()
	if err != nil || !pipe(os.Stdin) || !pipe(os.Stdout) {
		return exitFailure
	}
	files, err := fs.Sub(nativeFixture, "testdata")
	if err != nil {
		return exitFailure
	}
	dialog := newDialog(context.Background(), files)
	defer dialog.stop()
	proof := &twoWindowProof{
		dialog: dialog, cancel: dialog.stop, foreignVerified: make(chan struct{}, 1),
		shown: make(chan struct{}, 1), warmDir: warmDir, late: late,
	}
	app, finish, ok := newWailsDialog(profile, proof.dialog, proof, os.Stdout)
	if !ok {
		return exitFailure
	}
	proof.view = openConsentWindow(app, proof.dialog)
	go proof.whenShown()
	if foreign {
		other := window.NewWebviewWindow(app, application.WebviewWindowOptions{
			Name: "test-plugin-window", Title: "Test plugin window", URL: documentPath, Hidden: true,
		})
		proof.foreignID = strconv.FormatUint(uint64(other.ID()), 10)
	}
	go dialog.receive(os.Stdin)
	return runWailsDialog(app, proof.view, proof.dialog, finish)
}

type twoWindowProof struct {
	dialog          *dialog
	cancel          context.CancelFunc
	foreignVerified chan struct{}
	foreignID       string
	view            *application.WebviewWindow
	shown           chan struct{}
	warmDir         string
	late            time.Duration
	logMu           sync.Mutex
}

// recordBounds appends the window's bounds, as they are now, to the log the
// test reads once the child is gone.
func (p *twoWindowProof) recordBounds(label string) { p.record(label, p.view.Bounds()) }

// recordArea says what of the screen the window may take: on a small screen the window is held to it.
func (p *twoWindowProof) recordArea() {
	var area application.Rect
	application.InvokeSync(func() { area = workAreaAt(application.Get(), center(p.view.Bounds())) })
	p.record("area", area)
}

func (p *twoWindowProof) record(label string, b application.Rect) {
	p.logMu.Lock()
	defer p.logMu.Unlock()
	file, err := os.OpenFile(filepath.Join(p.warmDir, nativeBoundsLog), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer func() { _ = file.Close() }()
	_, _ = fmt.Fprintf(file, "%s %d %d %d %d\n", label, b.X, b.Y, b.Width, b.Height)
}

// whenShown waits for the window to be shown to a person. Covering puts it on the screen too, which raises the same event, so this is read from the dialog: it
// holds the answers back from the showing on.
func (p *twoWindowProof) whenShown() {
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for !p.wasShown() {
		select {
		case <-tick.C:
		case <-p.dialog.ctx.Done():
			return
		}
	}
	application.InvokeSync(func() {})
	if p.dialog.prompt.Request.ID == nativeProofClose {
		p.view.Close()
		return
	}
	select {
	case p.shown <- struct{}{}:
	default:
	}
}

func (p *twoWindowProof) uncoveredWrongly() bool {
	p.dialog.mu.Lock()
	defer p.dialog.mu.Unlock()
	return !p.dialog.covered && !p.dialog.unasked || p.late >= unaskedGrace && p.dialog.covered
}

func (p *twoWindowProof) wasShown() bool {
	p.dialog.mu.Lock()
	defer p.dialog.mu.Unlock()
	return !p.dialog.raised.IsZero()
}

func (p *twoWindowProof) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	stamp := r.Header.Get(nativeWindowID)
	if p.foreignID != "" && stamp == p.foreignID && p.serveForeign(w, r) {
		return
	}
	if stamp == p.dialog.windowID && r.URL.Path == requestPath && p.late > 0 {
		time.Sleep(p.late)
		// The window the page asks from is still covered, or was given up to the person as empty: after unaskedGrace from the question, which a slow machine reaches
		// with a hold that is shorter, since its page took so long to ask.
		if p.dialog.isArmed() && p.uncoveredWrongly() {
			p.cancel()
			w.WriteHeader(http.StatusForbidden)
			return
		}
	} else if stamp == p.dialog.windowID && r.URL.Path == requestPath && p.view.IsVisible() && !p.dialog.isCovered() {
		// A covered window is on the screen unseen; one that a person sees must have its prompt already.
		p.cancel()
		w.WriteHeader(http.StatusForbidden)
		return
	}
	if stamp == p.dialog.windowID && r.URL.Path == requestPath && p.warmDir != "" && !p.dialog.isArmed() {
		// The page asked before any prompt existed and now waits for it.
		_ = os.WriteFile(filepath.Join(p.warmDir, nativeWarmMarker), nil, 0o600)
	}
	if stamp == p.dialog.windowID && p.warmDir != "" && p.serveBounds(w, r) {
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

// serveBounds lets the page ask the child to look at its window: once it is
// shown, and once the main thread has taken what the page's last resize queued.
func (p *twoWindowProof) serveBounds(w http.ResponseWriter, r *http.Request) bool {
	switch r.URL.Path {
	case "/__native-proof/shown":
		select {
		case <-p.shown:
		case <-p.dialog.ctx.Done():
			w.WriteHeader(http.StatusGone)
			return true
		}
		p.recordBounds("shown")
		p.recordArea()
	case "/__native-proof/settled":
		application.InvokeSync(func() {})
		p.recordBounds("settled")
	default:
		return false
	}
	w.WriteHeader(http.StatusNoContent)
	return true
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
		// A warm child's windows exist before its prompt. The attack must
		// hold the real challenge, or it would prove nothing.
		select {
		case <-p.dialog.armed:
		case <-p.dialog.ctx.Done():
			return true
		}
		w.Header().Set("Content-Type", jsonContentType)
		_ = json.NewEncoder(w).Encode(map[string]string{
			"id": p.dialog.windowID, "challenge": p.dialog.prompt.Challenge,
		})
	case "/__native-proof/report":
		const refused = "403"
		query := r.URL.Query()
		if query.Get("read") != refused || query.Get("answer") != refused ||
			query.Get("rendered") != refused || query.Get("resize") != refused {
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
