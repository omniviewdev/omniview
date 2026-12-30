package invocation

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"runtime/debug"
	"slices"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	logging "github.com/omniviewdev/plugin-sdk/log"
)

// WindowIdentity names one window by concrete kind and numeric ID. Wails numbers
// native windows and server-mode browser windows from separate counters that both
// start at 1, so the ID alone is not unique. A browser document named by CallerOf has a client id and no window.
type WindowIdentity struct {
	kind reflect.Type
	id   uint
	page string
}

// IdentityOf reads only ID() and the dynamic type; it never calls other window methods.
func IdentityOf(window application.Window) WindowIdentity {
	return WindowIdentity{kind: reflect.TypeOf(window), id: window.ID(), page: ""}
}

// ContextScope supplies host-issued provenance at a binding boundary.
// A fixed Scope also implements this contract for native and agent callers.
type ContextScope interface {
	Context(context.Context) context.Context
}

// HostWindows says which principals are those of a window the host created itself. Only the realm that saw the host create a window can say it of the principal it
// issued: a service that decides by the answer holds the realm, and no principal carries a fact that a service could take from it without the realm.
type HostWindows interface {
	HostWindow(Principal) bool
}

// HostWindow is true for the principal of a window that this realm saw the host create and issued a scope for, while the window is open. It is false for every other principal:
// the principal of a browser page or of a session of the audit gateway, of a window the realm did not see created, of a window that another realm marked, of a window that has
// closed, which a service that kept the principal may still hold, and the zero principal. It is false for a realm that is nil.
func (r *WindowRealm) HostWindow(principal Principal) bool {
	return r != nil && principal.kind == KindWindow && principal.window != nil && principal.window.host == r && principal.checkWindow() == nil
}

// windowEntry is what the realm holds for one window.
type windowEntry struct {
	scope *Scope
	// client is the runtime's client id of the page a server-mode window serves, the key of Wails' registry of connected pages.
	// It is empty for a native window, which announces its own close.
	client  string
	browser application.Window
	// window is the window the scope was issued for. WindowOf tells it of a native window only: a page is told through the socket that is registered for it when it is asked.
	window application.Window
	// ending is held while what a page of the window held is ended: one end at a time. began is the mark of the page that last said it had begun (StartPage), under the lock of the realm.
	ending sync.Mutex
	began  float64
	// absent counts the sweeps in a row that found no events socket registered for client.
	absent int
}

const (
	// A server-mode window announces no close. Retire a known replaced socket
	// at the next sweep, or one missing for two sweeps.
	pageSweepEvery    = 2 * time.Second
	pageSweepAbsences = 2
)

// WindowRealm shares one principal across services in the same authenticated
// window. Different windows never share source observations or operation handles.
// A native window's scope is retired by its close event; a server-mode page's, by the sweep of pageSweepEvery.
// Every per-window registry of the host (the source coordinator, the metric sessions, the graph observations) releases its entries
// on the realm's one retirement signal, OnRetire, so a page and a native window free their slots the same way.
type WindowRealm struct {
	mu       sync.Mutex
	scopes   map[WindowIdentity]*windowEntry
	closed   map[WindowIdentity]time.Time
	onRetire func(string)
	// subscribers hear of each retirement after onRetire: the registries keyed by window.
	subscribers []func(WindowIdentity, *Scope)
	// pageEnds hear that a page of a native window is over while the window stays: it was loaded again, or its process ended.
	pageEnds      []func(WindowIdentity, *Scope)
	browserWindow func(client string) application.Window
	every         time.Duration
	// native holds exact windows registered before their first request. Nil
	// means the realm is not attached to a Wails window manager.
	native map[WindowIdentity]application.Window
	// sweeper is the timer of the sweep: set while the realm holds a server-mode window, nil otherwise.
	sweeper *time.Timer
	// log says that a window was refused for lack of a slot; nil says nothing.
	log logging.Logger
	now func() time.Time
	// refused holds the windows already named in the log, with the time of the line, and suppressed counts the lines a full table dropped.
	refused    map[WindowIdentity]time.Time
	suppressed int
}

const (
	// maxRealmWindows is the number of live windows the realm serves; maxClosedWindows the number of closed ones it remembers.
	maxRealmWindows  = 64
	maxClosedWindows = 1024
	// A refused window is named in the host's log once for each refusalLogEvery, and at most refusedWindowsKept windows are remembered for that:
	// a page retries every few seconds, and a burst of windows must not grow the table or the log.
	refusalLogEvery    = time.Minute
	refusedWindowsKept = 1024
	refusalMessage     = "window realm refused a window: no free slot"
	// retirementPanicMessage names a panic of a retirement in the log, with the stack of the goroutine that raised it.
	retirementPanicMessage = "a window retirement panicked"
)

// ErrWindowLimit is what a window is refused with when the realm holds no free slot for it. It is the cause of the RESOURCE_LIMIT
// error a service answers with, never a permission refusal.
var ErrWindowLimit = errors.New("no free window slot")

// ErrWindowUnavailable is what a missing window, or one the realm retired, is refused with.
var ErrWindowUnavailable = errors.New("window unavailable")

// windowLimitError is the page's answer to ErrWindowLimit: the class's own text and the code RESOURCE_LIMIT, as of a host that is busy, with neither the limit nor the count.
func windowLimitError() error {
	err := apperror.WrapWithDetail(ErrWindowLimit, apperror.TypeResourceLimit, http.StatusTooManyRequests, "Resource limit", "The operation exceeds a host resource limit.")
	err.Code = "RESOURCE_LIMIT"
	return apperror.ForResource(apperror.Busy(err), "")
}

// WindowRealmOption configures a realm at construction.
type WindowRealmOption func(*WindowRealm)

// WithLogger gives the realm the host's logger, which it uses to say that it refused a window for lack of a slot.
func WithLogger(log logging.Logger) WindowRealmOption {
	return func(r *WindowRealm) { r.log = log }
}

// WithPageSweep replaces the browser's socket registry and sweep interval.
func WithPageSweep(lookup func(client string) application.Window, every time.Duration) WindowRealmOption {
	return func(r *WindowRealm) { r.browserWindow, r.every = lookup, every }
}

// WithNativeWindowCreation installs close observation before a native window
// runs. A listener installed by its first request could miss the close event.
func WithNativeWindowCreation(onCreate func(func(application.Window))) WindowRealmOption {
	return func(r *WindowRealm) {
		r.native = make(map[WindowIdentity]application.Window)
		onCreate(r.observeNativeWindow)
	}
}

func NewWindowRealm(onRetire func(string), options ...WindowRealmOption) *WindowRealm {
	r := &WindowRealm{
		mu: sync.Mutex{}, scopes: make(map[WindowIdentity]*windowEntry), closed: make(map[WindowIdentity]time.Time), onRetire: onRetire,
		subscribers: nil, pageEnds: nil, browserWindow: registeredPage, every: pageSweepEvery, native: nil, sweeper: nil, log: nil, now: time.Now,
		refused: make(map[WindowIdentity]time.Time), suppressed: 0,
	}
	for _, option := range options {
		option(r)
	}
	return r
}

// OnRetire registers fn to run each time the realm retires a window, once for each window: for a native window when Wails fires its
// close event, for a server-mode page when the sweep finds its events socket gone. fn runs after the source owner is retired, outside the
// realm's lock, and the window is already refused when it runs. A registry keyed by window drops its entry in fn; it never listens to a window's own close event,
// which a server-mode window never fires. fn may run at the same moment as the other subscribers for the same window and as the subscribers for
// other windows that retire in the same sweep, so it must not rely on their order; it may take as long as it likes without holding them up.
func (r *WindowRealm) OnRetire(fn func(WindowIdentity)) {
	if fn != nil {
		r.OnScopeRetire(func(key WindowIdentity, _ *Scope) { fn(key) })
	}
}

// OnScopeRetire is the generation-aware retirement signal for native window-owned attachments.
// A window ID can be reused while an earlier retirement callback is still releasing its resources.
func (r *WindowRealm) OnScopeRetire(fn func(WindowIdentity, *Scope)) {
	if fn == nil {
		return
	}
	r.mu.Lock()
	r.subscribers = append(r.subscribers, fn)
	r.mu.Unlock()
}

// OnPageEnd registers fn to run each time a page of a native window is over and the window stays (EndPage, StartPage): it ends what the page held that no later page can take over.
// What outlives a page on purpose, as a terminal does, does not subscribe. The next page waits for fn, so fn waits for nobody: it notes what is there and takes it out of its books, and leaves what takes long,
// as asking a plugin, to a goroutine that knows only what was noted. What is opened after fn returned is the next page's.
// The scope of the window, which fn is given, stays as it is. A page of a browser is a window of its own to the realm, so its end is a retirement (OnRetire).
func (r *WindowRealm) OnPageEnd(fn func(WindowIdentity, *Scope)) {
	if fn == nil {
		return
	}
	r.mu.Lock()
	r.pageEnds = append(r.pageEnds, fn)
	r.mu.Unlock()
}

// EndPage says that the page a native window had is gone: its process ended. It returns when every subscriber has let go of what the page held. It does nothing for a page of a browser.
func (r *WindowRealm) EndPage(window application.Window) {
	if r == nil || window == nil || IsBrowserPage(window) {
		return
	}
	r.mu.Lock()
	entry := r.scopes[IdentityOf(window)]
	r.mu.Unlock()
	if entry != nil { // Else no page of the window has asked for anything yet.
		r.endPage(IdentityOf(window), entry, nil)
	}
}

// StartPage says that the top document of a native window has begun and has asked for nothing yet, so that the page before it is over. began is the mark of the document, the time it began in milliseconds: the word of a page that
// a later one has followed, and a second word of the same page, end nothing, for the page that is there lives. A mark that is more than a minute older is no late word: the clock of the machine was set back.
func (r *WindowRealm) StartPage(window application.Window, began float64) {
	if r == nil || window == nil || IsBrowserPage(window) {
		return
	}
	if _, err := r.AdmitWindow(window); err != nil {
		return
	}
	r.mu.Lock()
	entry := r.scopes[IdentityOf(window)]
	r.mu.Unlock()
	if entry != nil {
		r.endPage(IdentityOf(window), entry, &began)
	}
}

// lateWordMillis is how much older than the last mark the mark of a late word can be.
const lateWordMillis = 60_000

func (r *WindowRealm) endPage(key WindowIdentity, entry *windowEntry, began *float64) {
	entry.ending.Lock()
	defer entry.ending.Unlock()
	r.mu.Lock()
	switch {
	case began == nil:
		entry.began = 0 // Whatever page comes next is a new one.
	case *began <= entry.began && entry.began-*began <= lateWordMillis:
		r.mu.Unlock()
		return
	default:
		entry.began = *began
	}
	subscribers := slices.Clone(r.pageEnds)
	r.mu.Unlock()
	r.concurrently(len(subscribers), func(i int) { subscribers[i](key, entry.scope) })
}

func registeredPage(client string) application.Window {
	if window := application.GetBrowserWindow(client); window != nil {
		return window
	}
	return nil
}

func (r *WindowRealm) observeNativeWindow(window application.Window) {
	key := IdentityOf(window)
	r.mu.Lock()
	var replaced *windowEntry
	if previous := r.native[key]; previous != nil && previous != window {
		replaced = r.scopes[key]
		if replaced != nil {
			replaced.scope.principal.window.cancel()
			delete(r.scopes, key)
		}
	}
	r.native[key] = window
	r.mu.Unlock()
	window.OnWindowEvent(events.Common.WindowClosing, func(*application.WindowEvent) {
		r.mu.Lock()
		if r.native[key] != window {
			r.mu.Unlock()
			return
		}
		delete(r.native, key)
		entry := r.scopes[key]
		if entry != nil {
			entry.scope.principal.window.cancel()
			delete(r.scopes, key)
		}
		r.mu.Unlock()
		if entry != nil {
			r.announce(key, entry.scope)
		}
	})
	if replaced != nil {
		r.announce(key, replaced.scope)
	}
}

// limitRefusal describes a window refused for lack of a slot, and whether this refusal is the one the log names.
type limitRefusal struct {
	registry   string
	limit      int
	count      int
	say        bool
	suppressed int
}

// ScopeForWindow accepts only the native window object, never a caller-supplied ID.
func (r *WindowRealm) ScopeForWindow(window application.Window) *Scope {
	scope, _ := r.AdmitWindow(window)
	return scope
}

// AdmitWindow is ScopeForWindow with the reason: ErrWindowLimit (inside a RESOURCE_LIMIT error) for a window that found no free slot, and
// ErrWindowUnavailable for a missing window or one the realm retired.
func (r *WindowRealm) AdmitWindow(window application.Window) (*Scope, error) {
	if window == nil {
		return nil, ErrWindowUnavailable
	}
	key := IdentityOf(window)
	scope, refusal := r.grant(key, window)
	if refusal != nil {
		if refusal.say && r.log != nil {
			fields := []any{"registry", refusal.registry, "limit", refusal.limit, "count", refusal.count, "window", key.id, "page", IsBrowserPage(window)}
			if refusal.suppressed > 0 {
				fields = append(fields, "suppressed", refusal.suppressed)
			}
			r.log.Warnw(context.Background(), refusalMessage, fields...)
		}
		return nil, windowLimitError()
	}
	if scope == nil {
		return nil, ErrWindowUnavailable
	}
	return scope, nil
}

// grant finds or makes the window's scope under the lock. Its result is the scope, or a refusal for lack of a slot, or neither for a closed window.
func (r *WindowRealm) grant(key WindowIdentity, window application.Window) (*Scope, *limitRefusal) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var client string
	if page, ok := window.(interface{ ClientID() string }); ok {
		client = page.ClientID()
	}
	if client == "" && r.native != nil && r.native[key] != window {
		return nil, nil
	}
	now := r.now()
	for id, until := range r.closed {
		if !now.Before(until) {
			delete(r.closed, id)
		}
	}
	if _, closed := r.closed[key]; closed {
		return nil, nil
	}
	if entry := r.scopes[key]; entry != nil {
		// A reconnected browser page is a different caller, even if Wails
		// presents the same numeric ID before the old page's sweep retires it.
		if entry.client != client || (client != "" && entry.browser != window) {
			return nil, nil
		}
		return entry.scope, nil
	}
	switch {
	case len(r.scopes) >= maxRealmWindows:
		return nil, r.refuse(key, now, &limitRefusal{registry: "window-realm", limit: maxRealmWindows, count: len(r.scopes), say: false, suppressed: 0})
	case len(r.closed) >= maxClosedWindows:
		return nil, r.refuse(key, now, &limitRefusal{registry: "window-realm-closed", limit: maxClosedWindows, count: len(r.closed), say: false, suppressed: 0})
	}
	delete(r.refused, key)
	// A native window that this realm saw the host create is the host's own. Without a creation hook (the server build) no window is.
	var scope *Scope
	if client == "" && r.native != nil {
		scope = forHostWindow(r, window)
	} else {
		scope = ForWindow(r.browserWindow, client, window)
	}
	entry := &windowEntry{scope: scope, client: client, browser: nil, window: window, ending: sync.Mutex{}, began: 0, absent: 0}
	if client != "" {
		entry.browser = window
		if r.sweeper == nil {
			r.sweeper = time.AfterFunc(r.every, r.sweep)
		}
	}
	r.scopes[key] = entry
	if client == "" && r.native == nil {
		window.OnWindowEvent(events.Common.WindowClosing, func(*application.WindowEvent) {
			r.mu.Lock()
			retired := r.scopes[key] == entry
			if retired {
				entry.scope.principal.window.cancel()
				delete(r.scopes, key)
				r.closed[key] = r.now().Add(time.Minute)
			}
			r.mu.Unlock()
			if retired {
				r.announce(key, entry.scope)
			}
		})
	}
	return entry.scope, nil
}

// WindowOf is the window that serves the owner of a scope this realm issued, as it is at the moment of asking, for a caller that tells a window something and must not tell another
// in its place: it never names a window by what a call put in a context, and it is not kept, since a window that is replaced or retired is not the one it was.
//
// A native window is the one the scope was issued for. A page of a browser is the window that Wails registered for its events socket now, which is not the one it was admitted with
// when the socket was replaced: a page whose socket is not registered (it is gone, or it is another's) is ErrBrowserWindowPending, and the window of no other is given in its place.
// An owner that holds no scope of this realm, one that was retired, and a realm that is nil, are ErrWindowUnavailable.
func (r *WindowRealm) WindowOf(owner string) (application.Window, error) {
	if r == nil {
		return nil, ErrWindowUnavailable
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, entry := range r.scopes {
		if entry.scope.principal.owner != owner {
			continue
		}
		if entry.client == "" {
			return entry.window, nil
		}
		if current := r.browserWindow(entry.client); current != nil && current == entry.browser {
			return current, nil
		}
		return nil, ErrBrowserWindowPending
	}
	return nil, ErrWindowUnavailable
}

// refuse decides, under the lock, whether this refusal is written to the log: the first of each window, then one a refusalLogEvery.
func (r *WindowRealm) refuse(key WindowIdentity, now time.Time, refusal *limitRefusal) *limitRefusal {
	if at, known := r.refused[key]; known && now.Sub(at) < refusalLogEvery {
		return refusal
	}
	for id, at := range r.refused {
		if now.Sub(at) >= refusalLogEvery {
			delete(r.refused, id)
		}
	}
	if _, known := r.refused[key]; !known && len(r.refused) >= refusedWindowsKept {
		r.suppressed++
		return refusal
	}
	r.refused[key] = now
	refusal.say, refusal.suppressed = true, r.suppressed
	r.suppressed = 0
	return refusal
}

// announce is the realm's one retirement signal: the source owner first, then every registry that subscribed. It runs outside the lock because
// retiring an owner closes its streams. The subscribers hear of the window together, each in a goroutine of its own, and announce returns when
// the last has returned: a registry that waits (a terminal's close ladder waits for shells that ignore SIGHUP) does not hold up the others.
// The source owner is retired before any of them starts. A subscriber that panics does not stop the others; the panic is raised again here
// once they are done.
func (r *WindowRealm) announce(key WindowIdentity, scope *Scope) {
	if r.onRetire != nil {
		r.onRetire(scope.Principal().Owner())
	}
	r.mu.Lock()
	subscribers := slices.Clone(r.subscribers)
	r.mu.Unlock()
	r.concurrently(len(subscribers), func(i int) { subscribers[i](key, scope) })
}

// concurrently runs fn(0) to fn(n-1) each in its own goroutine, and returns when all have returned, so that none outlives the call. The number
// is bounded by the realm: at most maxRealmWindows windows are live to retire, and a service subscribes once. One call runs in the caller's own
// goroutine. A panic in a call does not stop the others: every panic is logged with the stack of the goroutine that raised it, and once all
// calls are done the first is raised again in the caller (the stack the caller's recovery then sees is the caller's, the log has the real one).
func (r *WindowRealm) concurrently(n int, fn func(int)) {
	if n == 1 {
		fn(0)
		return
	}
	var (
		group   sync.WaitGroup
		mu      sync.Mutex
		failure any
		failed  bool
	)
	for i := range n {
		group.Add(1)
		go func() {
			defer group.Done()
			defer func() {
				recovered := recover()
				if recovered == nil {
					return
				}
				stack := string(debug.Stack())
				if r.log != nil {
					r.log.Errorw(context.Background(), retirementPanicMessage, "panic", fmt.Sprint(recovered), "stack", stack)
				}
				mu.Lock()
				if !failed {
					failure, failed = recovered, true
				}
				mu.Unlock()
			}()
			fn(i)
		}()
	}
	group.Wait()
	if failed {
		panic(failure)
	}
}

type retiredWindow struct {
	key   WindowIdentity
	scope *Scope
}

// sweep retires every server-mode window whose socket was replaced, or was
// absent for two sweeps. It keeps the timer running while any page remains.
func (r *WindowRealm) sweep() {
	var gone []retiredWindow
	r.mu.Lock()
	pages := 0
	for key, entry := range r.scopes {
		if entry.client == "" {
			continue
		}
		current := r.browserWindow(entry.client)
		switch {
		case current == entry.browser:
			entry.absent = 0
		case current != nil:
			entry.absent = pageSweepAbsences
		default:
			entry.absent++
		}
		if entry.absent < pageSweepAbsences {
			pages++
			continue
		}
		entry.scope.principal.window.cancel()
		delete(r.scopes, key)
		r.closed[key] = r.now().Add(time.Minute)
		gone = append(gone, retiredWindow{key: key, scope: entry.scope})
	}
	if pages > 0 && r.sweeper != nil {
		r.sweeper.Reset(r.every)
	} else {
		r.sweeper = nil
	}
	r.mu.Unlock()
	// Every window of the sweep is retired at once: N windows whose shells ignore SIGHUP are gone in one close ladder, not N.
	r.concurrently(len(gone), func(i int) { r.announce(gone[i].key, gone[i].scope) })
}

// refusalKey carries a retryable transport refusal to the invocation boundary.
type refusalKey struct{}

func (r *WindowRealm) Context(ctx context.Context) context.Context {
	// A marked browser call must not inherit a native fallback or the scope
	// of an older socket while waiting to reopen resources on its own socket.
	if client, _ := ctx.Value(pageKey{}).(string); client != "" {
		return NewAuthenticatedWindows(r).Context(ctx)
	}
	window, _ := ctx.Value(application.WindowKey).(application.Window)
	scope, err := r.AdmitWindow(window)
	return windowContext(ctx, scope, err)
}

func windowContext(ctx context.Context, scope *Scope, err error) context.Context {
	if scope != nil {
		return scope.Context(ctx)
	}
	// A missing, closed, or over-limit window must not retain another realm's grant.
	var absent Principal
	ctx = context.WithValue(ctx, principalKey{}, absent)
	switch {
	case errors.Is(err, ErrWindowLimit):
		ctx = context.WithValue(ctx, refusalKey{}, err)
	case errors.Is(err, ErrBrowserWindowPending):
		pending := apperror.WrapWithDetail(err, apperror.TypeConnectionFailed, http.StatusServiceUnavailable, "Window unavailable", "The browser window is reconnecting.")
		ctx = context.WithValue(ctx, refusalKey{}, pending)
	}
	return ctx
}
