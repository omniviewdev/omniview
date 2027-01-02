package desktop

import (
	"context"
	"slices"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	hub "github.com/omniviewdev/omniview/backend/pkg/signals"
)

// MaxSessions is how many sessions one window may hold at once.
const MaxSessions = 64

// sessionIDShape is the shape of a session id, a UUID as a page writes it: x stands for a hexadecimal digit.
const sessionIDShape = "xxxxxxxx-xxxx-xxxx-xxxx-xxxxxxxxxxxx"

// sessionIDBytes is the length of a session id.
const sessionIDBytes = len(sessionIDShape)

// Session is one session of the window that asks.
type Session struct {
	ID string `json:"session"`
}

// session is what the service holds of one session. A session belongs to the window that made it, by the scope that the window was admitted as, and to no other: to any other
// window it does not exist.
type session struct {
	id    string
	scope *invocation.Scope
	// key is what the payload route asks of a reader of the session, and empty when the session holds no payload.
	key string

	// Guarded by Service.mu. out is what sends the window its payloads: a queue, set before the hub is asked, or the reader of a log. feed is set when the hub answered.
	out outbox
	// log is the log of a session that reads one, on which it has a hold, and reader is its out. Both are nil for any other.
	log    *heldLog
	reader *logReader
	// feed is what of the hub sends to the queue: the interest of a watch or a live session, which live is as well.
	feed closer
	live *hub.Live
	// watched says that the session is a watch. end ends what makes the session, and the context of a live one.
	watched bool
	end     context.CancelFunc
	// gone says that the session was closed or its window retired: no call reaches it, and what is made for it afterwards is closed at once. Its id and its place stay held
	// until what it sends has stopped.
	gone bool
	// refused says that the queue did not take what it was given: the feed is to be closed.
	refused bool
}

// outbox is what sends a window the payloads of one session, numbers them and bounds what the window owes an acknowledgement of.
type outbox interface {
	Ack(seq uint64)
	Held(seq uint64) ([]byte, bool)
	Close()
	Wait()
}

// closer is what a session closes of the hub, which returns without waiting for a provider.
type closer interface{ Close() }

// reserve holds the id and a place of the window for a session that is about to be made, whose release calls end. An id is one session's at a time, whichever window holds it,
// since its topic goes to every window. The call that makes it is part of the work that a shutdown waits for, which it says it has finished with s.work.Done.
func (s *Service) reserve(id string, scope *invocation.Scope, key string, end context.CancelFunc) (*session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, classError(hub.ClassUnavailable)
	}
	if _, taken := s.sessions[id]; taken {
		return nil, sessionError(hub.ClassInvalid, sentenceSessionTaken)
	}
	held := 0
	for _, other := range s.sessions {
		if other.scope == scope {
			held++
		}
	}
	if held >= MaxSessions {
		return nil, sessionError(hub.ClassTooLarge, sentenceTooManySessions)
	}
	made := &session{id: id, scope: scope, key: key, out: nil, log: nil, reader: nil, feed: nil, live: nil, watched: false, end: end, gone: false, refused: false}
	s.sessions[id] = made
	s.work.Add(1)
	return made, nil
}

// findLocked is the session of the id that the window of scope holds, or nil.
func (s *Service) findLocked(id string, scope *invocation.Scope) *session {
	if found := s.sessions[id]; found != nil && found.scope == scope && !found.gone {
		return found
	}
	return nil
}

// ending is a session that was taken from its window, with what is to be released of it.
type ending struct {
	id   string
	out  outbox
	log  *heldLog
	feed closer
	end  context.CancelFunc
}

// takeLocked takes the session from its window. The caller releases it, under no lock.
func (s *Service) takeLocked(taken *session) ending {
	taken.gone = true
	s.work.Add(1)
	return ending{id: taken.id, out: taken.out, log: taken.log, feed: taken.feed, end: taken.end}
}

// release ends what a session holds, and frees its id when nothing more of it is sent: what another session of the id is sent comes after. What sends is closed first, so that the
// end that the closing of the interest brings is told to no one.
func (s *Service) release(taken ending) {
	defer s.work.Done()
	if taken.out != nil {
		taken.out.Close()
	}
	if taken.end != nil {
		taken.end()
	}
	if taken.feed != nil {
		taken.feed.Close()
	}
	if taken.out != nil {
		taken.out.Wait()
	}
	if taken.log != nil {
		s.leaveLog(taken.log)
	}
	s.mu.Lock()
	delete(s.sessions, taken.id)
	s.mu.Unlock()
}

// releaseAll takes every session that matches and releases it.
func (s *Service) releaseAll(matches func(*session) bool) {
	var taken []ending
	s.mu.Lock()
	for _, found := range s.sessions {
		if !found.gone && matches(found) {
			taken = append(taken, s.takeLocked(found))
		}
	}
	s.mu.Unlock()
	for _, one := range taken {
		s.release(one)
	}
}

// start makes a session of the id for the window of scope, which ask asks the hub for. A session that is not made is not held, nor is one of a call that the page
// cancelled: the page does not know of it. ask admits the references on the context that it is given, which ends with the call, with the session and after
// [hub.OpenDeadline].
func (s *Service) start(
	ctx context.Context, scope *invocation.Scope, id, transport string, ask func(context.Context, *session) error,
) (*SessionKey, error) {
	key, err := keyOf(transport)
	if err != nil {
		return nil, err
	}
	opening, abort := context.WithTimeout(ctx, hub.OpenDeadline)
	defer abort()
	made, err := s.reserve(id, scope, key, abort)
	if err != nil {
		return nil, err
	}
	defer s.work.Done()
	started := false
	defer func() {
		if !started {
			s.abandon(made)
		}
	}()
	// The window may have been retired since it was admitted, before there was a session for its retirement to find.
	now, refused := s.scope(ctx)
	if refused != nil {
		return nil, refused
	}
	if now != scope {
		return nil, windowError(invocation.ErrWindowUnavailable)
	}
	err = ask(opening, made)
	s.mu.Lock()
	gone := made.gone
	s.mu.Unlock()
	// What ended the making of the session says more than the error that it left.
	switch {
	case err != nil && gone:
		return nil, sessionError(hub.ClassNotFound, sentenceNoSession)
	case ctx.Err() != nil:
		return nil, appError(ctx.Err())
	case err != nil && opening.Err() != nil:
		return nil, classError(hub.ClassDeadline)
	case err != nil:
		return nil, err
	}
	started = true
	return &SessionKey{Key: key}, nil
}

// refuse closes the feed of a session whose queue did not take what it was given. A feed that the hub has not returned yet is closed by whoever asked for it.
func (s *Service) refuse(made *session) {
	s.mu.Lock()
	made.refused = true
	feed := made.feed
	s.mu.Unlock()
	if feed != nil {
		feed.Close()
	}
}

// queueOf is the queue of a session, which sends on its topic.
func (s *Service) queueOf(made *session) (*Queue, error) {
	topic := topicPrefix + made.id
	queue, err := NewQueue(QueueConfig{
		Emit:  func(payload string) { s.config.Emit(topic, payload) },
		Fetch: made.key != "",
	})
	if err != nil {
		return nil, classError(hub.ClassFailed)
	}
	return queue, nil
}

// abandon releases a session that was not made, unless its window already took it.
func (s *Service) abandon(made *session) {
	s.mu.Lock()
	if made.gone {
		s.mu.Unlock()
		return
	}
	taken := s.takeLocked(made)
	s.mu.Unlock()
	s.release(taken)
}

// retire closes the sessions of a window that is gone.
func (s *Service) retire(scope *invocation.Scope) {
	s.config.Hub.ForgetWindow(scope.Principal())
	s.releaseAll(func(found *session) bool { return found.scope == scope })
}

// ServiceShutdown closes every session, makes no other, and returns when nothing of a session still runs: no watch that was being made, no session that was being closed.
func (s *Service) ServiceShutdown() error {
	s.mu.Lock()
	s.closed = true
	s.mu.Unlock()
	// A change of health that waits to be told is not sent.
	s.config.Hub.OnHealthChanged(nil)
	s.releaseAll(func(*session) bool { return true })
	s.work.Wait()
	return nil
}

// Ack tells the session that the window has taken in its payloads up to seq.
func (s *Service) Ack(ctx context.Context, id string, seq uint64) error {
	scope, err := s.scope(ctx)
	if err != nil {
		return err
	}
	s.mu.Lock()
	found := s.findLocked(id, scope)
	var out outbox
	if found != nil {
		out = found.out
	}
	s.mu.Unlock()
	if found == nil {
		return sessionError(hub.ClassNotFound, sentenceNoSession)
	}
	if out != nil {
		out.Ack(seq)
	}
	return nil
}

// Close ends the session, and returns when the window is sent nothing more of it and its id is free.
func (s *Service) Close(ctx context.Context, id string) error {
	scope, err := s.scope(ctx)
	if err != nil {
		return err
	}
	s.mu.Lock()
	found := s.findLocked(id, scope)
	if found == nil {
		s.mu.Unlock()
		return sessionError(hub.ClassNotFound, sentenceNoSession)
	}
	taken := s.takeLocked(found)
	s.mu.Unlock()
	s.release(taken)
	return nil
}

// ListSessions lists the sessions of the window that calls, those that have ended and are not yet closed with them.
func (s *Service) ListSessions(ctx context.Context) ([]Session, error) {
	scope, err := s.scope(ctx)
	if err != nil {
		return nil, err
	}
	out := []Session{}
	s.mu.Lock()
	for id, found := range s.sessions {
		if found.scope == scope && !found.gone {
			out = append(out, Session{ID: id})
		}
	}
	s.mu.Unlock()
	slices.SortFunc(out, func(a, b Session) int { return strings.Compare(a.ID, b.ID) })
	return out, nil
}

// sessionID says whether the text is a session id: a UUID, so that a topic made of it is a topic of one session.
func sessionID(id string) bool {
	if len(id) != sessionIDBytes {
		return false
	}
	for i := range len(id) {
		c := id[i]
		if sessionIDShape[i] == '-' {
			if c != '-' {
				return false
			}
		} else if (c < '0' || c > '9') && (c < 'a' || c > 'f') && (c < 'A' || c > 'F') {
			return false
		}
	}
	return true
}
