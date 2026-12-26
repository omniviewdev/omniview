package actions

import (
	"context"
	"errors"
	"sync/atomic"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const (
	// deleteYesLife is how long after a yes a delete may still be sent: as long as its question lives.
	deleteYesLife = questionLife
	// deleteSilence is how long a server may answer nothing of one delete before it is taken as not answering.
	deleteSilence = 10 * time.Second
)

// afterYesKey marks a call that acts on the person's yes to a delete, and holds when it was given.
type afterYesKey struct{}

func afterYes(ctx context.Context, yes time.Time) context.Context {
	return context.WithValue(ctx, afterYesKey{}, yes)
}

func actsOnYes(ctx context.Context) bool {
	_, after := ctx.Value(afterYesKey{}).(time.Time)
	return after
}

// deleteRun is what the sends of one confirmed delete share: whether its server still answers. Once it does not, no further object is started and nothing more passes its gate, so that nothing is deleted by
// itself when the server is back.
type deleteRun struct {
	// halted ends when the server does not answer.
	halted context.Context //nolint:containedctx // it is the signal the sends of one delete wait on.
	halt   context.CancelFunc
	heard  atomic.Int64
	// lost says that the host tells the connection as lost.
	lost func() bool
}

// newDeleteRun watches the answers of one delete until the returned function is called. lost may be nil.
func newDeleteRun(lost func() bool) (*deleteRun, func()) {
	halted, halt := context.WithCancel(context.Background())
	run := &deleteRun{halted: halted, halt: halt, heard: atomic.Int64{}, lost: lost}
	began, over := time.Now(), make(chan struct{})
	go func() {
		for {
			quiet := run.quiet(began)
			if quiet >= deleteSilence {
				halt()
				return
			}
			select {
			case <-time.After(deleteSilence - quiet):
			case <-over:
				return
			case <-halted.Done():
				return
			}
		}
	}()
	return run, func() {
		close(over)
		halt()
	}
}

// quiet is how long nothing has been answered, counted from no earlier than began.
func (r *deleteRun) quiet(began time.Time) time.Duration {
	if last := r.heard.Load(); last > began.UnixNano() {
		return time.Since(time.Unix(0, last))
	}
	return time.Since(began)
}

// unheard reports whether nothing of the delete has been answered.
func (r *deleteRun) unheard() bool { return r.heard.Load() == 0 }

// deleteRunKey carries the run of the delete whose target a call reads again.
type deleteRunKey struct{}

// Heard notes that the server answered a read of a target of the delete that ctx reads again for, where err is no want of an answer.
func Heard(ctx context.Context, err error) {
	if run, ok := ctx.Value(deleteRunKey{}).(*deleteRun); ok && !unanswered(err) {
		run.answered()
	}
}

// answered notes that the server said something of the delete: an answer of any kind, a refusal included.
func (r *deleteRun) answered() { r.heard.Store(time.Now().UnixNano()) }

// silent reports whether the server does not answer, so that nothing more is to be sent to it.
func (r *deleteRun) silent() bool {
	if r.lost != nil && r.lost() {
		r.halt()
	}
	return r.halted.Err() != nil
}

// unanswered reports whether a call ended for want of an answer from the server. A refusal, a missing object and the like are answers.
func unanswered(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	switch apperror.ForResource(err, "").Code {
	case "UNAVAILABLE", "TIMEOUT", "CONNECTION_ERROR":
		return true
	}
	return false
}

// ErrNoAnswer is a delete that was not sent for want of an answer.
func ErrNoAnswer() error {
	return resourcev2.NewError("TIMEOUT", "No answer. Nothing was sent.")
}

// errNotReached is a delete of an object that the time after the yes ran out before.
func errNotReached() error {
	return resourcev2.NewError("TIMEOUT", "Not reached in time. Nothing was sent.")
}
