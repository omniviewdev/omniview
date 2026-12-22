package desktop

import (
	"context"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	hub "github.com/omniviewdev/omniview/backend/pkg/signals"
)

// topicPrefix starts the topic of a session, which its id ends.
const topicPrefix = "signals/"

// Watch starts a session that reads the signals at a cadence and sends each answer to the window on the topic of the session, which the window has subscribed to before it
// calls. The session is the window's until the window closes it or is gone; one that has ended is listed until it is closed.
func (s *Service) Watch(ctx context.Context, request string) error {
	scope, err := s.scope(ctx)
	if err != nil {
		return err
	}
	var in watchRequest
	if err = decode(request, &in); err != nil {
		return err
	}
	if !sessionID(in.Session) || in.IntervalMs < 0 || in.IntervalMs > maxIntervalMs {
		return classError(hub.ClassInvalid)
	}
	made, err := s.reserve(in.Session, scope)
	if err != nil {
		return err
	}
	defer s.work.Done()
	watching := false
	defer func() {
		if !watching {
			s.abandon(made)
		}
	}()
	// The window may have been retired since it was admitted, before there was a session for its retirement to find.
	now, refused := s.scope(ctx)
	if refused != nil {
		return refused
	}
	if now != scope {
		return windowError(invocation.ErrWindowUnavailable)
	}
	if err = s.watch(ctx, made, in); err != nil {
		return err
	}
	// A page that cancelled the call does not know of the session.
	if err = ctx.Err(); err != nil {
		return appError(err)
	}
	watching = true
	return nil
}

// watch asks the hub for the reserved session.
func (s *Service) watch(ctx context.Context, made *session, in watchRequest) error {
	subjects, current, err := s.admit(ctx, in.Subjects)
	if err != nil {
		return err
	}
	query, err := in.Window.query(subjects, in.Signals)
	if err != nil {
		return err
	}
	query.Current = current
	topic := topicPrefix + made.id
	queue, err := NewQueue(QueueConfig{
		Emit:      func(payload string) { s.config.Emit(topic, payload) },
		AfterFunc: func(d time.Duration, f func()) Timer { return time.AfterFunc(d, f) },
	})
	if err != nil {
		return classError(hub.ClassFailed)
	}
	s.mu.Lock()
	gone := made.gone
	if !gone {
		made.queue = queue
	}
	s.mu.Unlock()
	if gone {
		return sessionError(hub.ClassNotFound, sentenceNoSession)
	}
	// The sink can run before Observe returns.
	interest, err := s.observe(made.scope.Principal(), hub.ObserveRequest{
		QueryRequest: query, Interval: time.Duration(in.IntervalMs) * time.Millisecond,
	}, s.sink(made, queue))
	if err != nil {
		return appError(err)
	}
	s.mu.Lock()
	gone, refused := made.gone, made.refused
	if !gone {
		made.interest = interest
		// Started under the lock, so that a shutdown waits for it.
		s.work.Go(func() {
			<-interest.Done()
			queue.End(string(interest.Cause()))
		})
	}
	s.mu.Unlock()
	switch {
	case gone:
		interest.Close()
		return sessionError(hub.ClassNotFound, sentenceNoSession)
	case refused:
		interest.Close()
	}
	return nil
}

// sink gives the queue each answer of the watch. An answer that the queue does not take ends the watch: the queue has ended the session for the window, or is closed.
func (s *Service) sink(made *session, queue *Queue) hub.Sink {
	return func(_ context.Context, answer hub.Answer) {
		if queue.Answer(answer.Frames, noDataOf(answer.NoData)) {
			return
		}
		s.mu.Lock()
		made.refused = true
		interest := made.interest
		s.mu.Unlock()
		if interest != nil {
			interest.Close()
		}
	}
}
