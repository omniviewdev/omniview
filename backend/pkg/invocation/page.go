package invocation

import (
	"context"

	"github.com/wailsapp/wails/v3/pkg/application"
)

type pageKey struct{}

// WithPage records, in the context of a call, the runtime client id of the browser document that made it. The id is never empty: only the server build's
// middleware calls it, for a call it knows came from a document.
func WithPage(ctx context.Context, client string) context.Context {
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
