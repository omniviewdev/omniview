package actions

import (
	"context"
	"sync"
)

// callKey holds the call of the window that asked for a run.
type callKey struct{}

type followed struct {
	// call is the window's own.
	call   context.Context
	cancel context.CancelFunc
	// leave stops the run ending with the call.
	leave func() bool
	mu    sync.Mutex
	// kept is set once the run no longer ends with the call.
	kept bool
}

// FollowCaller gives a window's call a context that ends with it until KeepRunning.
func FollowCaller(call context.Context) (context.Context, context.CancelFunc) {
	root := call
	if outer, ok := call.Value(callKey{}).(*followed); ok && !outer.isKept() {
		root = outer.call
	}
	return follow(call, root)
}

// stoppable gives a run of which the call of its window also ends at stop, while that call goes on to be answered:
// until KeepRunning the run ends with it, and after it nothing more is sent (windowOf).
func stoppable(ctx context.Context) (context.Context, context.CancelCauseFunc, context.CancelFunc) {
	call, stop := context.WithCancelCause(windowOf(ctx))
	run, done := follow(ctx, call)
	return run, stop, func() { done(); stop(nil) }
}

// follow is values with its deadline, ending with call until KeepRunning.
func follow(values, call context.Context) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(context.WithoutCancel(values))
	if deadline, ok := values.Deadline(); ok {
		var stop context.CancelFunc
		ctx, stop = context.WithDeadline(ctx, deadline)
		end := cancel
		cancel = func() { stop(); end() }
	}
	caller := &followed{call: call, cancel: cancel, leave: context.AfterFunc(call, cancel), mu: sync.Mutex{}, kept: false}
	return context.WithValue(ctx, callKey{}, caller), func() { caller.leave(); cancel() }
}

// followAgain has a run whose yes was dropped end with the call of its window once more, until KeepRunning: what is asked now waits for that window.
func followAgain(ctx context.Context) (context.Context, context.CancelFunc) {
	run, cancel := context.WithCancel(ctx)
	call := windowOf(ctx)
	caller := &followed{call: call, cancel: cancel, leave: context.AfterFunc(call, cancel), mu: sync.Mutex{}, kept: false}
	return context.WithValue(run, callKey{}, caller), func() { caller.leave(); cancel() }
}

func (c *followed) isKept() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.kept
}

// heed ends a run that still follows its call where that call is over, and says why. A context that ends with a call hears of it a moment later, and a yes
// or a send in that moment would be taken for one the call was still there for. keep has the run follow the call no more: an end of the call that is
// not seen here is of no account from then on.
func (c *followed) heed(keep bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.kept {
		return nil
	}
	if keep {
		c.leave()
	}
	if err := c.call.Err(); err != nil {
		c.cancel()
		return err
	}
	c.kept = keep
	return nil
}

// windowOf is the call of the window that asked for the run of ctx, which says when that call is over also for a run that
// no longer ends with it.
func windowOf(ctx context.Context) context.Context {
	if caller, ok := ctx.Value(callKey{}).(*followed); ok {
		return caller.call
	}
	return ctx
}

// heedCall is asked at a yes: the call of a window that has ended by then has withdrawn what it asked for.
func heedCall(ctx context.Context) error {
	if caller, ok := ctx.Value(callKey{}).(*followed); ok {
		return caller.heed(false)
	}
	return nil
}

// KeepRunning is called for a write that the person has approved, or that is about to be sent: from here the call of the window
// that asked for it ends it no more, so a window out of sight, on another page or closed cuts no write. It fails, and nothing is to
// be sent, where the call ended before. Stop, the end of its plugin, a quit and its deadline end a write that is kept. A disconnect
// ends only a stream that stops with the host: a write that is one call is not cut by it.
func KeepRunning(ctx context.Context) error {
	if caller, ok := ctx.Value(callKey{}).(*followed); ok {
		return caller.heed(true)
	}
	return nil
}

// keepWrite is KeepRunning for an action that writes. A page's stream stays the page's call: ending it is how a page stops it.
func keepWrite(ctx context.Context, action preparedAction) error {
	switch {
	case !action.writes():
		return nil
	case pageLaneOf(ctx) != "" && action.Request.ExpectedDescriptor.Streaming:
		return heedCall(ctx)
	}
	return KeepRunning(ctx)
}
