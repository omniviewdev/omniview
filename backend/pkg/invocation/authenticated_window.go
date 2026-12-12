package invocation

import (
	"context"
	"errors"

	"github.com/wailsapp/wails/v3/pkg/application"
)

type nativeWindowIDKey struct{}

// WithNativeWindowID records the ID stamped by the native Wails transport. It
// must not be used for HTTP requests from the server build.
func WithNativeWindowID(ctx context.Context, id uint) context.Context {
	return context.WithValue(ctx, nativeWindowIDKey{}, id)
}

// AuthenticatedWindows serves the same window scopes as WindowRealm, but refuses
// a caller when Wails had to pick a fallback window. Renderer locators, names,
// and a TrustedUI principal inherited from another call cannot supply provenance.
type AuthenticatedWindows struct{ *WindowRealm }

func NewAuthenticatedWindows(realm *WindowRealm) AuthenticatedWindows {
	return AuthenticatedWindows{WindowRealm: realm}
}

// ErrBrowserWindowPending is retryable only for a recognized browser document
// whose exact socket window was not yet selected by the runtime.
var ErrBrowserWindowPending = errors.New("browser window registration pending")

// AdmitCaller returns the actual scope and a caller key that remains stable
// across socket reconnects of the same browser document.
func (r AuthenticatedWindows) AdmitCaller(ctx context.Context) (WindowIdentity, *Scope, error) {
	window, err := r.callerWindow(ctx)
	if err != nil {
		return WindowIdentity{}, nil, err
	}
	scope, err := r.AdmitWindow(window)
	if err != nil {
		return WindowIdentity{}, nil, err
	}
	return CallerOf(ctx, window), scope, nil
}

func (r AuthenticatedWindows) callerWindow(ctx context.Context) (application.Window, error) {
	window, _ := ctx.Value(application.WindowKey).(application.Window)
	browser, isBrowser := window.(interface{ ClientID() string })
	if client, _ := ctx.Value(pageKey{}).(string); client != "" {
		if isBrowser && browser.ClientID() != client {
			return nil, ErrWindowUnavailable
		}
		if !isBrowser || r.browserWindow(client) != window {
			return nil, ErrBrowserWindowPending
		}
	} else if id, _ := ctx.Value(nativeWindowIDKey{}).(uint); window == nil || isBrowser || id == 0 || window.ID() != id {
		return nil, ErrWindowUnavailable
	}
	return window, nil
}

// CallerCurrent checks the exact socket and scope again at the reply boundary.
// It neither grants a window nor calls a provider.
func (r AuthenticatedWindows) CallerCurrent(ctx context.Context, principal Principal) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	window, err := r.callerWindow(ctx)
	if err != nil {
		return false
	}
	entry := r.scopes[IdentityOf(window)]
	return entry != nil && entry.scope.Principal() == principal
}

func (r AuthenticatedWindows) Context(ctx context.Context) context.Context {
	_, scope, err := r.AdmitCaller(ctx)
	return windowContext(ctx, scope, err)
}
