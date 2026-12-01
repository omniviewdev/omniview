package invocation

import (
	"context"

	"github.com/wailsapp/wails/v3/pkg/application"
)

type pageKey struct{}

// WithPage records, in the context of a call, the runtime client id of the browser document that made it. Only the server build's middleware
// does, for a call it knows came from a document, and a call with none of the page's own is a call of a window.
func WithPage(ctx context.Context, client string) context.Context {
	if client == "" {
		return ctx
	}
	return context.WithValue(ctx, pageKey{}, client)
}

// CallerOf names who a call came from, for a capability that must stay with its caller. A document is named by its client id: stock Wails
// names a server-mode caller by the window it makes for each connection of the page's events socket, so the window changes when the socket
// drops and returns, and a call that arrives before the socket is registered, or while it is down, is resolved to the first native window.
// Every other call is named by its window, as IdentityOf does.
func CallerOf(ctx context.Context, window application.Window) WindowIdentity {
	if client, ok := ctx.Value(pageKey{}).(string); ok {
		return WindowIdentity{kind: nil, id: 0, page: client}
	}
	return IdentityOf(window)
}
