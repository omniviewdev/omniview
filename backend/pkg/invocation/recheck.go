package invocation

import (
	"context"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
)

// A realm scope retains the lifetime of the exact native window or browser socket.
// The pointer in Principal preserves value comparability.
type windowLifetime struct {
	ctx     context.Context
	cancel  context.CancelFunc
	current func() bool
	// host is the realm that saw the host create the window, and the marker of a window the host created itself. [forHostWindow] sets it, and nothing else does;
	// [WindowRealm.HostWindow] reads it, and says true only to the realm that set it, so that a realm made elsewhere cannot mark a window the services of another
	// realm accept.
	host *WindowRealm
}

// ForWindow issues the principal of one window of the host: a native window, or a browser page when client names it.
// Its lifetime ends when the window's scope retires, and with a client, also when lookup stops naming the window.
func ForWindow(lookup func(string) application.Window, client string, window application.Window) *Scope {
	ctx, cancel := context.WithCancel(context.Background())
	lifetime := &windowLifetime{ctx: ctx, cancel: cancel, current: nil, host: nil}
	if client != "" {
		lifetime.current = func() bool { return lookup(client) == window }
	}
	scope := NewScope(KindWindow)
	scope.principal.window = lifetime
	return scope
}

// forHostWindow is [ForWindow] for a native window that the host created itself and that the realm saw at its creation, and it alone puts the realm's marker on the
// principal. A browser page, a session of the audit gateway and a window the realm did not see created never carry it, whatever else they are, so that what only the
// person's own window may do is never inferred from a caller being a window. Only the realm calls it, for itself, and unexported: no code outside this package can
// mark a window.
func forHostWindow(realm *WindowRealm, window application.Window) *Scope {
	scope := ForWindow(nil, "", window)
	scope.principal.window.host = realm
	return scope
}

// WindowLifetime is cancelled when this exact window's scope retires. Principals
// not owned by a WindowRealm have no separate window lifetime.
func (p Principal) WindowLifetime() context.Context {
	if p.window == nil {
		return context.Background()
	}
	return p.window.ctx
}

func (p Principal) checkWindow() error {
	if p.window != nil && (p.window.ctx.Err() != nil || p.window.current != nil && !p.window.current()) {
		return context.Canceled
	}
	return nil
}

// Recheck reauthorizes the admitted operation and target without issuing a new
// request or accepting a replacement principal. Call it after an interactive wait.
func Recheck(ctx context.Context) error {
	request, ok := FromContext(ctx)
	if !ok || !request.OwnedBy(ctx) {
		return apperror.Forbidden("Access denied", "An existing host-issued invocation is required.")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := request.principal.checkWindow(); err != nil {
		return err
	}
	if b := request.boundary; b != nil && b.authorizer != nil {
		if err := b.authorizer.Authorize(request.principal, request.operation, request.target.clone()); err != nil {
			return apperror.Forbidden("Access denied", "The operation is not permitted.")
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return request.principal.checkWindow()
}
