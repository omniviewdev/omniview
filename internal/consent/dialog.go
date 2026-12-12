//go:build !server && !mcp && ((darwin && !ios && cgo && !purego && !private_mac_apis) || (linux && !android && cgo && !purego) || windows)

package consent

import (
	"context"
	"encoding/json"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	documentPath    = "/consent.html"
	assetPrefix     = "/assets/consent/"
	requestPath     = "/__omniview_consent/request"
	answerPath      = "/__omniview_consent/answer"
	nativeWindowID  = "X-Wails-Window-ID"
	jsonContentType = "application/json"
	csp             = "default-src 'none'; script-src 'self'; style-src 'self'; font-src 'self'; img-src 'self'; " +
		"connect-src 'self'; frame-src 'none'; frame-ancestors 'none'; object-src 'none'; base-uri 'none'; " +
		"form-action 'none'; sandbox allow-scripts allow-same-origin"
)

type decision uint8

const (
	pending decision = iota
	denied
	approved
)

type dialog struct {
	prompt   prompt
	ctx      context.Context
	assets   fs.FS
	chosen   chan struct{}
	ready    chan struct{}
	windowID string

	mu       sync.Mutex
	decision decision
	document bool
	issued   bool
}

func newDialog(ctx context.Context, assets fs.FS, request prompt) *dialog {
	return &dialog{
		prompt: request, ctx: ctx, assets: assets, chosen: make(chan struct{}), ready: make(chan struct{}),
		windowID: "", mu: sync.Mutex{}, decision: pending, document: false, issued: false,
	}
}

func (d *dialog) live() bool {
	return d.ctx.Err() == nil && time.Now().Before(d.prompt.Deadline)
}

func (d *dialog) revoke() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.decision == pending {
		d.decision = denied
	}
}

// invalidate also revokes a just-accepted decision if the renderer is replaced
// before the process completes.
func (d *dialog) invalidate() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.invalidateLocked()
}

func (d *dialog) invalidateLocked() {
	if d.decision == pending {
		close(d.chosen)
	}
	d.decision = denied
}

func (d *dialog) canShow() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.issued && d.decision == pending && d.live()
}

func (d *dialog) proof() decisionProof {
	d.mu.Lock()
	defer d.mu.Unlock()
	allow := d.decision == approved && d.live()
	return decisionProof{
		ID:     d.prompt.Request.ID,
		Answer: pageAnswer{Challenge: d.prompt.Challenge, Approved: &allow},
	}
}

func (d *dialog) bindWindow(id uint) {
	if id != 0 {
		d.windowID = strconv.FormatUint(uint64(id), 10)
	}
}

func (d *dialog) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	harden(w.Header())
	// Wails overwrites this header on every native asset request, including
	// fetch. This middleware is only installed in a child with no HTTP
	// listener. Never infer provenance from the window name or an app fallback.
	if d.windowID == "" || r.Header.Get(nativeWindowID) != d.windowID {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	if r.URL.RawQuery != "" || r.URL.RawPath != "" || path.Clean(r.URL.Path) != r.URL.Path {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	switch {
	case r.Method == http.MethodGet && r.URL.Path == documentPath:
		d.serveDocument(w)
	case r.Method == http.MethodGet && r.URL.Path == requestPath:
		d.serveRequest(w)
	case r.Method == http.MethodPost && r.URL.Path == answerPath:
		d.serveAnswer(w, r)
	case r.Method == http.MethodGet:
		d.serveAsset(w, r.URL.Path)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func harden(header http.Header) {
	header.Set("Cache-Control", "no-store")
	header.Set("Content-Security-Policy", csp)
	header.Set("Cross-Origin-Opener-Policy", "same-origin")
	header.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), display-capture=(), fullscreen=(), clipboard-read=(), clipboard-write=(), usb=()")
	header.Set("Referrer-Policy", "no-referrer")
	header.Set("X-Content-Type-Options", "nosniff")
	header.Set("X-Frame-Options", "DENY")
}

func (d *dialog) serveDocument(w http.ResponseWriter) {
	d.mu.Lock()
	replaced := d.document
	if replaced {
		d.invalidateLocked()
	}
	available := !replaced && d.decision == pending && d.live()
	d.document = true
	d.mu.Unlock()
	if !available {
		w.WriteHeader(http.StatusGone)
		return
	}
	d.serveAsset(w, documentPath)
}

func (d *dialog) serveRequest(w http.ResponseWriter) {
	d.mu.Lock()
	available := d.document && !d.issued && d.decision == pending && d.live()
	if available {
		d.issued = true
	}
	d.mu.Unlock()
	if !available {
		w.WriteHeader(http.StatusGone)
		return
	}
	w.Header().Set("Content-Type", jsonContentType)
	if json.NewEncoder(w).Encode(&d.prompt) != nil {
		d.invalidate()
		return
	}
	close(d.ready)
}

func (d *dialog) serveAnswer(w http.ResponseWriter, r *http.Request) {
	origin := r.Header.Get("Origin")
	if origin != consentOrigin && (!opaqueOriginPossible || (origin != "" && origin != "null")) {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	contentType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	var answer pageAnswer
	if err != nil || contentType != jsonContentType ||
		decodeJSON(http.MaxBytesReader(w, r.Body, maxProofBytes), &answer) != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if !answer.authentic(d.prompt.Challenge) {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	if !d.choose(*answer.Approved) {
		w.WriteHeader(http.StatusGone)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (d *dialog) choose(allow bool) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.issued || d.decision != pending || !d.live() {
		return false
	}
	d.decision = denied
	if allow {
		d.decision = approved
	}
	close(d.chosen)
	return true
}

func (d *dialog) serveAsset(w http.ResponseWriter, route string) {
	mimeType := assetType(route)
	if mimeType == "" {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	file, err := d.assets.Open(strings.TrimPrefix(route, "/"))
	if err != nil {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	defer func() { _ = file.Close() }()
	w.Header().Set("Content-Type", mimeType)
	_, _ = io.Copy(w, file)
}

func assetType(route string) string {
	if route == documentPath {
		return "text/html; charset=utf-8"
	}
	if !strings.HasPrefix(route, assetPrefix) {
		return ""
	}
	switch path.Ext(route) {
	case ".js":
		return "text/javascript; charset=utf-8"
	case ".css":
		return "text/css; charset=utf-8"
	case ".woff2":
		return "font/woff2"
	default:
		return ""
	}
}
