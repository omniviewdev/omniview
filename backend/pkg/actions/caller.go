package actions

import "context"

// callKey holds what ends a run with the call that asked for it.
type callKey struct{}

// followCaller gives a window's call a context that ends with it until keepRunning.
func followCaller(call context.Context) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(context.WithoutCancel(call))
	if deadline, ok := call.Deadline(); ok {
		var stop context.CancelFunc
		ctx, stop = context.WithDeadline(ctx, deadline)
		end := cancel
		cancel = func() { stop(); end() }
	}
	leave := context.AfterFunc(call, cancel)
	return context.WithValue(ctx, callKey{}, leave), func() { leave(); cancel() }
}

// keepRunning is called for a write that the person has approved, or that is about to be sent: the call of the window that asked
// for it no longer ends it, so a window out of sight, on another page or closed cuts no write. Stop, a disconnect, the end of its
// plugin and a quit end it by their own means.
func keepRunning(ctx context.Context) {
	if stop, ok := ctx.Value(callKey{}).(func() bool); ok {
		stop()
	}
}

// keepWrite is keepRunning for an action that writes. A page's stream stays the page's call: ending it is how a page stops it.
func keepWrite(ctx context.Context, action preparedAction) {
	if action.writes() && (pageLaneOf(ctx) == "" || !action.Request.ExpectedDescriptor.Streaming) {
		keepRunning(ctx)
	}
}
