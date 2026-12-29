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

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/access"
)

const (
	documentPath    = "/consent.html"
	assetPrefix     = "/assets/consent/"
	requestPath     = "/__omniview_consent/request"
	renderedPath    = "/__omniview_consent/rendered"
	paintedPath     = "/__omniview_consent/painted"
	resizePath      = "/__omniview_consent/resize"
	alivePath       = "/__omniview_consent/alive"
	answerPath      = "/__omniview_consent/answer"
	nativeWindowID  = "X-Wails-Window-ID"
	jsonContentType = "application/json"
	csp             = "default-src 'none'; script-src 'self'; style-src 'self'; font-src 'self'; img-src 'self' data:; " +
		"connect-src 'self'; frame-src 'none'; frame-ancestors 'none'; object-src 'none'; base-uri 'none'; " +
		"form-action 'none'; sandbox allow-scripts allow-same-origin"
)

// renderGrace is how long the window stays hidden for a page that has its
// prompt but has not said it drew it. A page that says so shows at once, and
// does so within this on a busy machine too: it is for a page that never says it.
const renderGrace = 600 * time.Millisecond

// aliveInterval is how long the answer to a page that says it lives is held back: the page says it again on the answer. Timers of a page
// that nobody sees run late, and its requests do not.
const aliveInterval = time.Second

// unaskedGrace is how long after its question arrived a window is shown though its page has not asked for it.
const unaskedGrace = 3 * time.Second

// windowTitle names the window to the platform.
const windowTitle = "Omniview — Action Confirmation"

// raiseGuard is how long no answer counts after the window appeared or was brought to the front: what the person was pressing then was not meant for it. The page
// holds back its answers for as long when it is told that it got the focus, but keys reach it before that, and it does not hear of a raise where it had it.
const raiseGuard = 700 * time.Millisecond

type decision uint8

const (
	pending decision = iota
	denied
	approved
)

// dialog is the state of one child's single confirmation. A warm child builds
// it, and loads the consent document, before any prompt exists; arm gives it
// the prompt later. Nothing about a request is served before then.
type dialog struct {
	ctx      context.Context
	stop     context.CancelFunc
	assets   fs.FS
	chosen   chan struct{}
	ready    chan struct{} // closed when the page has been given its prompt
	rendered chan struct{} // closed when the page says it has drawn that prompt
	painted  chan struct{} // closed when the page says that what it drew was painted
	armed    chan struct{}
	windowID string

	// onResize runs after the page reports a new content height. Set before
	// the application runs, never changed.
	onResize func()
	// onDrawn runs when the page first says that it drew its prompt. Set as onResize is.
	onDrawn func()
	// given is the size the host gave the shown window. Only the main thread reads and writes it.
	given givenSize
	// onRaise brings the window to the front. Set as onResize is.
	onRaise func()
	// beat tells the parent that the window shows the question and answers. Set as onResize is.
	beat func()

	mu       sync.Mutex
	prompt   prompt // valid once armed is closed
	anchor   *application.Rect
	height   int // the content height the page last reported, in pixels; zero if none
	decision decision
	document bool
	issued   bool
	drawn    bool
	followed bool
	// change is what the page of a followed prompt was not told yet; changed closes when there is one, and is made anew.
	change  *access.EndChange
	changed chan struct{}
	// lost says that the page is gone, which is no answer of the person.
	lost bool
	// unshown says that the window was closed while its page had drawn nothing: no person refused a question.
	unshown bool
	// unasked says that the window is shown though its page has not asked for the question.
	unasked bool
	// covered says that the window is on the screen unseen, where no answer counts.
	covered bool
	// raised is when the window last appeared or was brought to the front.
	raised time.Time
}

func newDialog(parent context.Context, assets fs.FS) *dialog {
	var unarmed prompt
	ctx, stop := context.WithCancel(parent)
	return &dialog{
		ctx: ctx, stop: stop, assets: assets, chosen: make(chan struct{}), ready: make(chan struct{}),
		rendered: make(chan struct{}), painted: make(chan struct{}), armed: make(chan struct{}), windowID: "", onResize: nil, onDrawn: nil, given: givenSize{width: 0, height: 0, before: 0}, onRaise: nil, beat: nil, mu: sync.Mutex{},
		prompt: unarmed, anchor: nil, height: 0, decision: pending, document: false, issued: false, drawn: false,
		followed: false, change: nil, changed: make(chan struct{}), lost: false, unshown: false, unasked: false, covered: false, raised: time.Time{},
	}
}

// arm gives the dialog its prompt, once. The deadline ends the dialog even if
// no one answers or the parent forgets to close the pipe.
func (d *dialog) arm(frame promptFrame) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.prompt, d.anchor, d.followed = frame.prompt, frame.Anchor, frame.Followed
	close(d.armed)
	time.AfterFunc(time.Until(frame.Deadline), d.stop)
}

func (d *dialog) isArmed() bool {
	select {
	case <-d.armed:
		return true
	default:
		return false
	}
}

// live reports whether the dialog may still serve or accept anything. Before
// its prompt arrives only the end of the child can stop it; afterwards the
// prompt's deadline can too.
func (d *dialog) live() bool {
	if d.ctx.Err() != nil {
		return false
	}
	return !d.isArmed() || time.Now().Before(d.prompt.Deadline)
}

// placement is the host window to center over, if the parent named one.
func (d *dialog) placement() *application.Rect {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.anchor
}

// contentHeight is the height the page last said its content needs, in
// pixels. Zero means it never said.
func (d *dialog) contentHeight() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.height
}

// challenge is the secret an answer must carry. It exists only once armed.
func (d *dialog) challenge() (string, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.prompt.Challenge, d.isArmed()
}

func (d *dialog) revoke() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.decision == pending {
		d.decision = denied
		// The question of an end is refused by closing it, drawn or not: a parent that hears nothing may take an end that must happen as one that nobody could be
		// asked about, and the system's dialog draws no page.
		d.unshown = !d.drawn && !d.followed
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
	d.lost = true
}

// unanswered says that the parent must hear that nobody answered, not a no: the window of a followed prompt lost its page, or a window that had drawn nothing
// was closed.
func (d *dialog) unanswered() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.followed && d.lost || d.unshown
}

// follow takes one change of a followed prompt. The page hears of it on its next sign of life.
func (d *dialog) follow(change access.EndChange) {
	d.mu.Lock()
	d.change = &change
	close(d.changed)
	d.changed = make(chan struct{})
	d.mu.Unlock()
	if change.Raise {
		d.toFront()
	}
}

// show puts the window before the person for the first time, and holds back every answer for a moment.
func (d *dialog) show(present func()) {
	d.holdBack()
	d.setCovered(false)
	present()
}

func (d *dialog) setCovered(covered bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.covered = covered
}

func (d *dialog) isCovered() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.covered
}

// holdBack refuses every answer for raiseGuard from now.
func (d *dialog) holdBack() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.raised = time.Now()
}

func (d *dialog) isFollowed() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.followed
}

// bringForward brings a window that the person was shown to the front again. A covered one is not brought forward: it would take the keys of the person, who does
// not see it. One whose page drew nothing is offered its close anew, so that the host's own Escape waits its moment from now, as the answers do.
func (d *dialog) bringForward(offerClose, focus func()) {
	if !d.canShow() || d.isCovered() {
		return
	}
	if !d.isDrawn() {
		offerClose()
	}
	focus()
}

// title is what the window is called now: nothing while it is covered, when assistive technologies list it all the same.
func (d *dialog) title() string {
	if d.isCovered() {
		return ""
	}
	return windowTitle
}

// isDrawn says whether the page has said that it drew its prompt.
func (d *dialog) isDrawn() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.drawn
}

// toFront brings the window to the front, and holds back every answer for a moment.
func (d *dialog) toFront() {
	d.holdBack()
	if d.onRaise != nil {
		d.onRaise()
	}
}

// isEarly says whether an answer comes too soon: in the moment after a raise, or a yes while the page has not heard what changed of the question.
func (d *dialog) isEarly(allow bool) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.covered || time.Since(d.raised) < raiseGuard || allow && d.change != nil
}

func (d *dialog) canShow() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return (d.issued || d.unasked) && d.decision == pending && d.live()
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
		d.serveRequest(w, r)
	case r.Method == http.MethodPost && r.URL.Path == renderedPath:
		d.serveRendered(w, r)
	case r.Method == http.MethodPost && r.URL.Path == paintedPath:
		d.servePainted(w, r)
	case r.Method == http.MethodPost && r.URL.Path == resizePath:
		d.serveResize(w, r)
	case r.Method == http.MethodPost && r.URL.Path == alivePath:
		d.serveAlive(w, r)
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

// serveRequest answers the document's one read of the prompt. A warm child
// loaded the document before its prompt existed, so the read waits for it;
// the page needs no retry, and the window stays hidden meanwhile.
func (d *dialog) serveRequest(w http.ResponseWriter, r *http.Request) {
	if !d.requestable() || !d.awaitPrompt(r.Context()) || !d.issue() {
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

func (d *dialog) requestable() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.document && !d.issued && d.decision == pending && d.live()
}

// awaitPrompt blocks until the prompt arrives. It gives up when the page
// abandons the read or the dialog ends first.
func (d *dialog) awaitPrompt(request context.Context) bool {
	select {
	case <-d.armed:
		return true
	case <-request.Done():
	case <-d.ctx.Done():
	case <-d.chosen:
	}
	return false
}

// issue takes the prompt's single issuance, after any wait: only the first
// read of an unreplaced document, while the dialog is still undecided.
func (d *dialog) issue() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	available := d.document && !d.issued && d.decision == pending && d.live()
	if available {
		d.issued = true
	}
	return available
}

// fromConsentOrigin says whether a request carries the consent document's own
// origin. Some webviews send none, or "null", from their custom scheme.
func fromConsentOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	return origin == consentOrigin || (opaqueOriginPossible && (origin == "" || origin == "null"))
}

// jsonBody reads the request's one small JSON object into value. It answers
// 400 itself when the body is anything else.
func jsonBody(w http.ResponseWriter, r *http.Request, value any) bool {
	contentType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || contentType != jsonContentType ||
		decodeJSON(http.MaxBytesReader(w, r.Body, maxProofBytes), value) != nil {
		w.WriteHeader(http.StatusBadRequest)
		return false
	}
	return true
}

// serveRendered takes the page's word that it has drawn the prompt it was
// given, and the height its content needs. It only lets the window show sooner
// than renderGrace and at the right size, so it needs no challenge, but it
// counts once and only after the prompt was served: a signal from before that,
// such as the document's first mount, says nothing about it.
func (d *dialog) serveRendered(w http.ResponseWriter, r *http.Request) {
	if !fromConsentOrigin(r) {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	var size pageSize
	if !jsonBody(w, r, &size) {
		return
	}
	height := size.pixels()
	d.mu.Lock()
	accepted := d.issued && !d.drawn && d.decision == pending && d.live()
	if accepted {
		d.drawn = true
		if height > 0 {
			d.height = height
		}
		close(d.rendered)
	}
	d.mu.Unlock()
	if !accepted {
		w.WriteHeader(http.StatusGone)
		return
	}
	if d.onDrawn != nil {
		d.onDrawn()
	}
	// Normally the window is not shown yet and takes the height when it is. A page
	// that was slow enough to be shown without it gets its height now.
	if height > 0 && d.onResize != nil {
		d.onResize()
	}
	w.WriteHeader(http.StatusNoContent)
}

// serveAlive hears that the page of a followed prompt lives and shows it. The answer is what changed of the question since the last one, or
// after aliveInterval nothing.
func (d *dialog) serveAlive(w http.ResponseWriter, r *http.Request) {
	if !fromConsentOrigin(r) {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	d.mu.Lock()
	accepted := d.followed && d.drawn && d.decision == pending && d.live()
	pending, changed := d.change != nil, d.changed
	d.mu.Unlock()
	if !accepted {
		w.WriteHeader(http.StatusGone)
		return
	}
	if d.beat != nil {
		d.beat()
	}
	if !pending {
		hold := time.NewTimer(aliveInterval)
		defer hold.Stop()
		select {
		case <-changed:
		case <-hold.C:
		case <-r.Context().Done():
		case <-d.ctx.Done():
		case <-d.chosen:
		}
	}
	// A request that the page gave up takes no change with it.
	if r.Context().Err() != nil {
		return
	}
	d.mu.Lock()
	change := d.change
	d.change = nil
	d.mu.Unlock()
	if change == nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	w.Header().Set("Content-Type", jsonContentType)
	_ = json.NewEncoder(w).Encode(change)
}

// serveResize takes a new content height from the page, for instance when its
// details open. It is accepted as often as the page sends it, under the same
// conditions as the rendered signal, and only the latest height counts.
func (d *dialog) serveResize(w http.ResponseWriter, r *http.Request) {
	if !fromConsentOrigin(r) {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	var size pageSize
	if !jsonBody(w, r, &size) {
		return
	}
	height := size.pixels()
	if height == 0 {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	d.mu.Lock()
	accepted := d.issued && d.decision == pending && d.live()
	if accepted {
		d.height = height
	}
	d.mu.Unlock()
	if !accepted {
		w.WriteHeader(http.StatusGone)
		return
	}
	if d.onResize != nil {
		d.onResize()
	}
	w.WriteHeader(http.StatusNoContent)
}

// servePainted takes the page's word that what it drew was painted, which a page says of a window that is on the screen. As the rendered signal, it needs no
// challenge, and counts once and only after that one.
func (d *dialog) servePainted(w http.ResponseWriter, r *http.Request) {
	if !fromConsentOrigin(r) {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	var size pageSize
	if !jsonBody(w, r, &size) {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.drawn || d.decision != pending || !d.live() {
		w.WriteHeader(http.StatusGone)
		return
	}
	select {
	case <-d.painted:
	default:
		close(d.painted)
	}
	w.WriteHeader(http.StatusNoContent)
}

// awaitShowable holds the window back until it may be shown. Without cover it stays off the screen, as awaitRendered says. With it, the window is put on the
// screen unseen (cover) as soon as the question arrives, since WebKit is late with a page that is not there, and may be shown once the page says it painted or
// renderGrace has passed. A page that has not asked for the question by then has nothing to show: the window stays covered, where nothing reaches it, until the
// page asks, and for unaskedGrace from the question at most. Then it is shown empty, so that the person can close it, except for a followed question, which its
// parent gives up for another dialog. A covered window is never taken off the screen: it is the child's only one, and AppKit ends a process whose last window
// goes. It reports false when the dialog ended first.
func (d *dialog) awaitShowable(cover func()) bool {
	if !d.await(d.armed) {
		return false
	}
	var overdue <-chan time.Time
	if !d.isFollowed() {
		unasked := time.NewTimer(unaskedGrace)
		defer unasked.Stop()
		overdue = unasked.C
	}
	if cover == nil {
		select {
		case <-d.ready:
			return d.awaitRendered()
		case <-overdue:
			d.showUnasked()
			return true
		case <-d.ctx.Done():
		case <-d.chosen:
		}
		return false
	}
	d.setCovered(true)
	cover()
	limit := time.NewTimer(renderGrace)
	defer limit.Stop()
	select {
	case <-d.painted:
		return true
	case <-limit.C:
	case <-d.ctx.Done():
		return false
	case <-d.chosen:
		return false
	}
	select {
	case <-d.ready:
		return true
	default:
	}
	select {
	case <-d.ready:
	case <-overdue:
		d.showUnasked()
		return true
	case <-d.ctx.Done():
		return false
	case <-d.chosen:
		return false
	}
	// The question was asked for late: the page has the same time to paint it.
	limit.Reset(renderGrace)
	select {
	case <-d.painted:
	case <-limit.C:
	case <-d.ctx.Done():
		return false
	case <-d.chosen:
		return false
	}
	return true
}

func (d *dialog) showUnasked() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.unasked = true
}

// await waits for the signal, and reports false when the dialog ended first.
func (d *dialog) await(signal <-chan struct{}) bool {
	select {
	case <-signal:
		return true
	case <-d.ctx.Done():
	case <-d.chosen:
	}
	return false
}

// awaitRendered holds the hidden window back until it may be shown: the page
// has its prompt and says it has drawn it, or renderGrace has passed since it
// got the prompt. It reports false when the dialog ended first.
func (d *dialog) awaitRendered() bool {
	select {
	case <-d.ready:
	case <-d.ctx.Done():
		return false
	case <-d.chosen:
		return false
	}
	grace := time.NewTimer(renderGrace)
	defer grace.Stop()
	select {
	case <-d.rendered:
	case <-grace.C:
	case <-d.ctx.Done():
		return false
	case <-d.chosen:
		return false
	}
	return true
}

func (d *dialog) serveAnswer(w http.ResponseWriter, r *http.Request) {
	if !fromConsentOrigin(r) {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	var answer pageAnswer
	if !jsonBody(w, r, &answer) {
		return
	}
	challenge, armed := d.challenge()
	if !armed {
		w.WriteHeader(http.StatusGone)
		return
	}
	if !answer.authentic(challenge) {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	if d.isEarly(*answer.Approved) {
		w.WriteHeader(http.StatusTooEarly)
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
