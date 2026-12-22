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

	// Guarded by Service.mu. queue is set before the hub is asked, and interest when the hub answered.
	queue    *Queue
	interest *hub.Interest
	// gone says that the session was closed or its window retired: no call reaches it, and what is made for it afterwards is closed at once. Its id and its place stay held
	// until what it sends has stopped.
	gone bool
	// refused says that the queue did not take an answer: the interest is to be closed.
	refused bool
}

// reserve holds the id and a place of the window for a session that is about to be made. An id is one session's at a time, whichever window holds it, since its topic goes to
// every window. The call that makes it is part of the work that a shutdown waits for, which it says it has finished with s.work.Done.
func (s *Service) reserve(id string, scope *invocation.Scope) (*session, error) {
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
	made := &session{id: id, scope: scope, queue: nil, interest: nil, gone: false, refused: false}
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
	id       string
	queue    *Queue
	interest *hub.Interest
}

// takeLocked takes the session from its window. The caller releases it, under no lock.
func (s *Service) takeLocked(taken *session) ending {
	taken.gone = true
	s.work.Add(1)
	return ending{id: taken.id, queue: taken.queue, interest: taken.interest}
}

// release ends what a session holds, and frees its id when nothing more of it is sent: what another session of the id is sent comes after. The queue is closed first, so that the
// end that the closing of the interest brings is told to no one.
func (s *Service) release(taken ending) {
	defer s.work.Done()
	if taken.queue != nil {
		taken.queue.Close()
	}
	if taken.interest != nil {
		taken.interest.Close()
	}
	if taken.queue != nil {
		taken.queue.Wait()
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

// abandon releases a session whose watch was not made, unless its window already took it.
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
	s.releaseAll(func(found *session) bool { return found.scope == scope })
}

// ServiceShutdown closes every session, makes no other, and returns when nothing of a session still runs: no watch that was being made, no session that was being closed.
func (s *Service) ServiceShutdown() error {
	s.mu.Lock()
	s.closed = true
	s.mu.Unlock()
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
	var queue *Queue
	if found != nil {
		queue = found.queue
	}
	s.mu.Unlock()
	if found == nil {
		return sessionError(hub.ClassNotFound, sentenceNoSession)
	}
	if queue != nil {
		queue.Ack(seq)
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
