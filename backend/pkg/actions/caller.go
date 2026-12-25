package actions

import "context"

// callKey holds the call of the window that asked for a run.
type callKey struct{}

type followed struct {
	call context.Context
	// leave stops the run ending with the call.
	leave func() bool
}

// FollowCaller gives a window's call a context that ends with it until KeepRunning.
func FollowCaller(call context.Context) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(context.WithoutCancel(call))
	if deadline, ok := call.Deadline(); ok {
		var stop context.CancelFunc
		ctx, stop = context.WithDeadline(ctx, deadline)
		end := cancel
		cancel = func() { stop(); end() }
	}
	leave := context.AfterFunc(call, cancel)
	return context.WithValue(ctx, callKey{}, followed{call: call, leave: leave}), func() { leave(); cancel() }
}

// KeepRunning is called for a write that the person has approved, or that is about to be sent: the call of the window that asked
// for it no longer ends it, so a window out of sight, on another page or closed cuts no write. Stop, the end of its plugin, a quit
// and its deadline end it. A disconnect ends only a stream that stops with the host: a write that is one call is not cut by it.
func KeepRunning(ctx context.Context) {
	if caller, ok := ctx.Value(callKey{}).(followed); ok {
		caller.leave()
	}
}

// whileCalling is ctx for a question asked again of a run that was approved before: until it is answered, it ends with the window's
// call. It fails where the call has already ended.
func whileCalling(ctx context.Context) (context.Context, context.CancelFunc, error) {
	ctx, cancel := context.WithCancel(ctx)
	caller, ok := ctx.Value(callKey{}).(followed)
	if !ok {
		return ctx, cancel, nil
	}
	if err := caller.call.Err(); err != nil {
		cancel()
		return nil, nil, err
	}
	stop := context.AfterFunc(caller.call, cancel)
	return ctx, func() { stop(); cancel() }, nil
}

// keepWrite is keepRunning for an action that writes. A page's stream stays the page's call: ending it is how a page stops it.
func keepWrite(ctx context.Context, action preparedAction) {
	if action.writes() && (pageLaneOf(ctx) == "" || !action.Request.ExpectedDescriptor.Streaming) {
		KeepRunning(ctx)
	}
}
