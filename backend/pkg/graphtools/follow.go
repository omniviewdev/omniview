package graphtools

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"slices"
	"sync"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// follows are the watches that the follows of the sessions hold in the hub. An agent follows a few things at a time, in calls that are turns apart: a cursor is what its follow continues, which
// the hub seals for the session and the request, and a watch is what waits for a change. The family takes a watch for a request when a call of the session follows it, keeps the name of it for
// the next call of the session that follows the same request, and lets go of the one that was read longest ago when the session holds as many as the hub lets a session hold. The hub holds the
// watches, which belong to the session and not to the call that took them; the family only names them. A watch that the hub let go of, for whatever reason, is taken again from the cursor, and
// nothing the family remembers is more than the name of a watch.
type follows struct {
	mu       sync.Mutex
	sessions map[string]*sessionFollows
	// ended are the sessions that ended most lately. A call of a session that was still running when it ended leaves no name behind.
	ended []string
}

// sessionFollows are the watches that one session holds, by request.
type sessionFollows struct {
	// Bound the queue before serializing watch registration. A slow registration
	// cannot hold an unbounded number of calls outside the read and wait caps.
	admitting chan struct{}
	taking    chan struct{}
	// held and tick are guarded by the lock of the table.
	held map[followKey]*heldWatch
	tick uint64
}

// heldWatch is the name of a watch of the hub, and when a call of its session last read it, in the order of the calls.
type heldWatch struct {
	token string
	used  uint64
}

// followKey is what two follows of a session must share to share a watch: the digest of the changes they follow.
type followKey [sha256.Size]byte

func keyOf(changes *graphquery.WatchChanges) followKey {
	encoded, _ := json.Marshal(changes)
	return sha256.Sum256(encoded)
}

func newFollows() *follows {
	return &follows{mu: sync.Mutex{}, sessions: make(map[string]*sessionFollows), ended: nil}
}

// end forgets the names of the watches of a session that ended, and keeps the session from leaving more. The hub lets go of the watches themselves, as it is told by the pool.
func (f *follows) end(session string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.sessions, session)
	if slices.Contains(f.ended, session) {
		return
	}
	f.ended = append(f.ended, session)
	if over := len(f.ended) - graphquery.MaxRetiredOwners; over > 0 {
		f.ended = slices.Delete(f.ended, 0, over)
	}
}

// lookup answers the table of a session, and the name of its watch for a request when it holds one. It answers no table for a session that ended.
func (f *follows) lookup(session string, key followKey) (*sessionFollows, string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if slices.Contains(f.ended, session) {
		return nil, ""
	}
	s := f.sessions[session]
	if s == nil {
		s = &sessionFollows{
			admitting: make(chan struct{}, access.CallLimit(invocation.KindAgent)), taking: make(chan struct{}, 1),
			held: make(map[followKey]*heldWatch), tick: 0,
		}
		f.sessions[session] = s
	}
	return s, f.useLocked(s, key)
}

// useLocked answers the name of the watch a session holds for a request, and marks it read now.
func (f *follows) useLocked(s *sessionFollows, key followKey) string {
	held := s.held[key]
	if held == nil {
		return ""
	}
	s.tick++
	held.used = s.tick
	return held.token
}

// forget drops the name of a watch that the hub no longer holds.
func (f *follows) forget(session string, key followKey, token string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if s := f.sessions[session]; s != nil && s.held[key] != nil && s.held[key].token == token {
		delete(s.held, key)
	}
}

// room makes room for one more watch of a session, and answers the name of the one it let go of, which is the one that was read longest ago, and none when the session held fewer than it may.
func (f *follows) room(s *sessionFollows) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(s.held) < graphquery.WatchLimit(invocation.KindAgent) {
		return ""
	}
	var oldest followKey
	var found bool
	for key, held := range s.held {
		if !found || held.used < s.held[oldest].used {
			oldest, found = key, true
		}
	}
	token := s.held[oldest].token
	delete(s.held, oldest)
	return token
}

// keep names the watch that a call took, and says false when its session ended meanwhile: nothing is left behind for a session that is gone.
func (f *follows) keep(session string, s *sessionFollows, key followKey, token string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.sessions[session] != s {
		return false
	}
	s.tick++
	s.held[key] = &heldWatch{token: token, used: s.tick}
	return true
}

// hold answers the name of the watch of the session of the call for the changes, and whether the session already held it: the watch it holds, or one that it takes from the cursor, in the pool,
// after it lets go of the one read longest ago when it holds as many as it may.
func (f *follows) hold(r *reading, key followKey, changes *graphquery.WatchChanges, cursor string) (string, bool, error) {
	session := r.principal.Holder()
	s, token := f.lookup(session, key)
	if s == nil {
		return "", false, notFound()
	}
	if token != "" {
		return token, true, nil
	}
	select {
	case <-r.ctx.Done():
		return "", false, r.ctx.Err()
	case s.admitting <- struct{}{}:
		defer func() { <-s.admitting }()
	default:
		return "", false, refused("RESOURCE_LIMIT", apperror.ResourceSentence("RESOURCE_LIMIT"))
	}
	select {
	case <-r.ctx.Done():
		return "", false, r.ctx.Err()
	case s.taking <- struct{}{}:
		defer func() { <-s.taking }()
	}
	if err := r.ctx.Err(); err != nil {
		return "", false, err
	}
	f.mu.Lock()
	if f.sessions[session] != s {
		f.mu.Unlock()
		return "", false, notFound()
	}
	token = f.useLocked(s, key)
	f.mu.Unlock()
	if token != "" {
		// Another call of the session took it while this one waited its turn.
		return token, true, nil
	}
	if evicted := f.room(s); evicted != "" {
		// The hub takes no place of the pool to let go of a watch.
		if err := r.hub.Unwatch(r.ctx, r.principal, evicted); err != nil {
			return "", false, err
		}
	}
	var watched graphquery.Watch
	err := r.pool(r.ctx, func(ctx context.Context) error {
		var watchErr error
		watched, watchErr = r.hub.Watch(ctx, r.principal, graphquery.WatchRequest{
			Changes: changes, State: nil, Notify: false, Load: "", Replaces: "", Cursor: cursor,
		}, graphquery.DetailTrimmed)
		return watchErr
	})
	if err != nil {
		return "", false, err
	}
	if !f.keep(session, s, key, watched.Token) {
		_ = r.hub.Unwatch(r.ctx, r.principal, watched.Token)
		return "", false, notFound()
	}
	return watched.Token, false, nil
}
