package credentialhost

import (
	"context"
	"errors"
	"slices"
	"sync"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/omniviewdev/plugin-sdk/pkg/credential"
)

// watchQueue is how many replacements a watch holds for its reader. The SDK's adapter holds as many again for the plugin
// and ends the call with ResourceExhausted when its own queue is full, so this one only has to absorb what arrives
// between a notification and the adapter's next Recv.
const watchQueue = 8

func errRevoked() error   { return status.Error(codes.PermissionDenied, "") }
func errExhausted() error { return status.Error(codes.ResourceExhausted, "") }
func errCanceled() error  { return status.Error(codes.Canceled, "") }

// contextClass is the class of an ended context: its cancellation or its deadline, and nothing of its cause.
func contextClass(ctx context.Context) error {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return status.Error(codes.DeadlineExceeded, "")
	}
	return errCanceled()
}

// watch is one open stream of replacements on one reference. It starts no goroutine: its reader parks in Recv, and what
// ends the stream (a revoked reference, a closed Generation, an overflow, Close, the reader's context) wakes it.
//
// A replacement carries a revision and a status and nothing else. Whether the reference is still the Generation's is
// decided when it ends the stream: a revoked reference ends it at once, whatever is queued.
type watch struct {
	protected
	// ctx is the context the watch was opened with: it ends a parked Recv, which takes none of its own.
	ctx     context.Context
	owner   *Generation
	binding *binding

	mu sync.Mutex
	// queue holds what has been notified and not yet read, at most watchQueue.
	queue []credential.Replacement
	// err ends the stream: set once, and then nothing is delivered.
	err error
	// cancel ends the subscription at the lease source. It is nil until the source has answered and after it was used.
	cancel func()
	// wake tells the parked reader that something changed.
	wake chan struct{}
}

func (w *watch) signal() {
	select {
	case w.wake <- struct{}{}:
	default:
	}
}

// notify is the function the lease source calls with each replacement after the snapshot. It never blocks and calls
// nothing: a full queue ends the stream with ResourceExhausted, as the SDK's adapter ends its own, and the subscription
// is ended by the reader's next Recv (or by Close), not from here, which the source may be calling with its own lock held.
func (w *watch) notify(next credential.Replacement) {
	w.mu.Lock()
	switch {
	case w.err != nil:
	case len(w.queue) >= watchQueue:
		w.err, w.queue = errExhausted(), nil
	default:
		w.queue = append(w.queue, next)
	}
	w.mu.Unlock()
	w.signal()
}

// finish ends the stream with err, unless it has ended already. It takes only the watch's lock, which is why a Generation
// can call it with its own held.
func (w *watch) finish(err error) {
	w.mu.Lock()
	if w.err == nil {
		w.err, w.queue = err, nil
	}
	w.mu.Unlock()
	w.signal()
}

// attach gives the stream the lease source's subscription and the snapshot it was taken with. When the stream has ended
// already it returns what ended it, and keeps nothing: the caller then ends the subscription itself.
func (w *watch) attach(snapshot credential.Replacement, cancel func()) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.err != nil {
		return w.err
	}
	w.cancel = cancel
	// A replacement that arrived before the snapshot was returned and is not newer than it is the snapshot's own.
	w.queue = slices.DeleteFunc(w.queue, func(r credential.Replacement) bool { return r.Revision <= snapshot.Revision })
	return nil
}

// release ends the subscription at the lease source, once. It holds no lock while it calls the source.
func (w *watch) release() {
	w.mu.Lock()
	cancel := w.cancel
	w.cancel = nil
	w.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// Recv returns the next replacement. It parks until there is one, the stream ends, or the context the watch was opened
// with ends; the end of a stream is the class of whatever ended it, PermissionDenied for a reference that was revoked.
func (w *watch) Recv() (credential.Replacement, error) {
	for {
		w.mu.Lock()
		if err := w.err; err != nil {
			w.mu.Unlock()
			w.release()
			w.owner.forget(w)
			return credential.Replacement{}, err
		}
		if len(w.queue) > 0 {
			next := w.queue[0]
			w.queue = slices.Delete(w.queue, 0, 1)
			w.mu.Unlock()
			return next, nil
		}
		w.mu.Unlock()
		select {
		case <-w.wake:
		case <-w.ctx.Done():
			w.finish(contextClass(w.ctx))
		}
	}
}

// Close ends the stream, and the subscription at the lease source with it. It is idempotent and safe while a Recv is
// parked, which it wakes.
func (w *watch) Close() error {
	w.finish(errCanceled())
	w.release()
	w.owner.forget(w)
	return nil
}
