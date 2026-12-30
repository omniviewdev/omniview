package invocation

import "context"

type confirmedKey struct{}

// confirmed is what a person said yes to in a window, which outlives the window.
type confirmed struct {
	principal Principal
	// until ends it: what was confirmed is done.
	until  context.Context //nolint:containedctx // it is the signal of the end.
	covers func(operation string, target Target) bool
}

// Confirm has what a person said yes to in the window that ctx is of go on when that window closes, until until ends. covers names it: the window vouches for
// nothing else once it is gone, whatever carries the context. Everything but the window is asked as before. It says false, with ctx as it was, for a caller that is
// no window, and for a window that is gone already: a question dies with its window, and so does a yes that nobody has taken up. What ctx has confirmed can still be
// confirmed again then, and nothing beyond it.
func Confirm(ctx, until context.Context, covers func(operation string, target Target) bool) (context.Context, bool) {
	principal, ok := PrincipalOf(ctx)
	if !ok || callEnded(ctx, principal) || principal.kind != KindWindow {
		return ctx, false
	}
	if principal.checkWindow() != nil {
		before, taken := ctx.Value(confirmedKey{}).(confirmed)
		if !taken || before.principal != principal || before.until.Err() != nil {
			return ctx, false
		}
		again := covers
		covers = func(operation string, target Target) bool {
			return before.covers(operation, target) && again(operation, target)
		}
	}
	return context.WithValue(ctx, confirmedKey{}, confirmed{principal: principal, until: until, covers: covers}), true
}

// Unconfirmed is ctx for a question that is put to the person after all: it ends with the window again.
func Unconfirmed(ctx context.Context) context.Context {
	return context.WithValue(ctx, confirmedKey{}, nil)
}

// outlives says that the request is of what its person confirmed, and needs their window no more.
func (r Request) outlives(ctx context.Context) bool {
	yes, ok := ctx.Value(confirmedKey{}).(confirmed)
	return ok && yes.principal == r.principal && yes.until.Err() == nil && yes.covers(r.operation, r.target.clone())
}

// checkWindow is [Principal.checkWindow] for a request that may be of what was confirmed.
func (r Request) checkWindow(ctx context.Context) error {
	if err := r.principal.checkWindow(); err != nil && !r.outlives(ctx) {
		return err
	}
	return nil
}

// WindowLifetime is what the request of ctx ends with: its window, or nothing where it is of what was confirmed.
func WindowLifetime(ctx context.Context) context.Context {
	request, ok := FromContext(ctx)
	if !ok || request.outlives(ctx) {
		return context.Background()
	}
	return request.principal.WindowLifetime()
}
