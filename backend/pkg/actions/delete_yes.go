package actions

import (
	"context"
	"sync/atomic"
	"time"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// deleteYesLife is how long after a yes a delete may still be sent: as long as its question lives.
const deleteYesLife = questionLife

// afterYesKey marks a read made after the person's yes, and holds a [sinceYes].
type afterYesKey struct{}

type sinceYes struct {
	given   time.Time
	answers *deleteAnswers
}

// deleteAnswers is when the provider last answered something of one delete, so that a read that waits behind the others is not taken for one that hangs.
type deleteAnswers struct{ last atomic.Int64 }

func (a *deleteAnswers) note() { a.last.Store(time.Now().UnixNano()) }

// none reports whether nothing of the delete has been answered.
func (a *deleteAnswers) none() bool { return a.last.Load() == 0 }

// since is how long nothing has been answered, counted from no earlier than began.
func (a *deleteAnswers) since(began time.Time) time.Duration {
	if last := a.last.Load(); last > began.UnixNano() {
		return time.Since(time.Unix(0, last))
	}
	return time.Since(began)
}

func afterYes(ctx context.Context, given time.Time, answers *deleteAnswers) context.Context {
	return context.WithValue(ctx, afterYesKey{}, sinceYes{given: given, answers: answers})
}

// AfterYes reports whether a read is made after the person's yes to a delete. Such a read is between the yes and the delete, so a caller gives it a short limit of its own and sends nothing without its answer.
func AfterYes(ctx context.Context) bool {
	_, after := ctx.Value(afterYesKey{}).(sinceYes)
	return after
}

// WhileAnswering is ctx for one read after the yes. It ends, with [context.DeadlineExceeded] as its cause, when nothing of its delete has been answered for limit, counted from now: a provider that answers one
// request at a time keeps the others waiting, and that wait is not theirs. The returned function ends it, and says whether the read was answered.
func WhileAnswering(ctx context.Context, limit time.Duration) (context.Context, func(answered bool)) {
	after, _ := ctx.Value(afterYesKey{}).(sinceYes)
	if after.answers == nil {
		after.answers = new(deleteAnswers)
	}
	limited, cancel := context.WithCancelCause(ctx)
	began := time.Now()
	go func() {
		for {
			quiet := after.answers.since(began)
			if quiet >= limit {
				cancel(context.DeadlineExceeded)
				return
			}
			select {
			case <-time.After(limit - quiet):
			case <-limited.Done():
				return
			}
		}
	}()
	return limited, func(answered bool) {
		if answered {
			after.answers.note()
		}
		cancel(nil)
	}
}

// ErrNoAnswer is a delete whose target was not read in time after the yes.
func ErrNoAnswer() error {
	return resourcev2.NewError("TIMEOUT", "No answer. Nothing was sent.")
}

// errNotReached is a delete of an object that the time after the yes ran out before.
func errNotReached() error {
	return resourcev2.NewError("TIMEOUT", "Not reached in time. Nothing was sent.")
}
