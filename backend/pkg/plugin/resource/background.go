package resource

import (
	"context"
	"sync"
)

// ownedWork is what the host started by itself and nobody waits for: the automatic starts of connections and the ends of moved ones. A quit
// ends it before what it reads and writes is closed.
type ownedWork struct {
	mu      sync.Mutex
	running sync.WaitGroup
	// ctx ends when the host quits; cancel is nil until something was started.
	ctx    context.Context //nolint:containedctx // It is the life of the owner, not of a call.
	cancel context.CancelFunc
	closed bool
}

// start runs work by itself, with a context that the quit ends. False: the host is quitting and it is not run.
func (w *ownedWork) start(work func(context.Context)) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return false
	}
	if w.cancel == nil {
		w.ctx, w.cancel = context.WithCancel(context.Background())
	}
	ctx := w.ctx
	w.running.Go(func() { work(ctx) })
	return true
}

// close admits no more work and ends what runs.
func (w *ownedWork) close() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.closed = true
	if w.cancel != nil {
		w.cancel()
	}
}

// wait returns once what runs has ended, or with ctx.
func (w *ownedWork) wait(ctx context.Context) {
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		w.running.Wait()
	}()
	select {
	case <-ended:
	case <-ctx.Done():
	}
}
