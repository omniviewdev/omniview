package evidence

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"time"

	audit "github.com/omniviewdev/plugin-sdk/pkg/audit/v1"
)

type edge struct {
	key     string
	seconds int64
	nanos   int32
}

func (e edge) precedes(r *audit.Evidence) bool {
	key := r.GetKey()
	seconds, nanos := r.GetTime().GetSeconds(), r.GetTime().GetNanos()
	return e.key == "" || e.key != key && (e.seconds > seconds || e.seconds == seconds &&
		(e.nanos > nanos || e.nanos == nanos && e.key < key))
}

type continuation struct {
	grant    *grant
	token    string
	query    [sha256.Size]byte
	last     edge
	snapshot string
	native   []byte
	expiry   time.Time
	order    uint64
	timer    *time.Timer
	stop     [2]func() bool
}

func validToken(token string) bool {
	if len(token) < 16 || len(token) > 128 {
		return false
	}
	for i := range len(token) {
		c := token[i]
		if (c < 'A' || c > 'Z') && (c < '2' || c > '7') {
			return false
		}
	}
	return true
}

func (s *Service) dropCursorLocked(token string, c *continuation) {
	delete(s.cursors, token)
	c.timer.Stop()
	for _, stop := range c.stop {
		if stop != nil {
			stop()
		}
	}
}

func (s *Service) dropCursor(c *continuation) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cursors[c.token] == c {
		s.dropCursorLocked(c.token, c)
	}
}

func (s *Service) cursorCurrentLocked(c *continuation) bool {
	return c == nil || s.cursors[c.token] == c && time.Now().Before(c.expiry) && c.grant.binding.Epoch.Current()
}

// A terminal native reset invalidates every retained position in this
// admitted query's snapshot, not just the token used by the failing call.
func (s *Service) dropChainLocked(prior *continuation) {
	for token, c := range s.cursors {
		if c.grant == prior.grant && c.query == prior.query && c.snapshot == prior.snapshot {
			s.dropCursorLocked(token, c)
		}
	}
}

func (s *Service) putCursorLocked(c *continuation, lives []context.Context) string {
	var oldest, oldestForGrant *continuation
	owned := 0
	for _, prior := range s.cursors {
		if oldest == nil || prior.order < oldest.order {
			oldest = prior
		}
		if prior.grant == c.grant {
			owned++
			if oldestForGrant == nil || prior.order < oldestForGrant.order {
				oldestForGrant = prior
			}
		}
	}
	if owned >= cursorsPerGrant {
		s.dropCursorLocked(oldestForGrant.token, oldestForGrant)
	} else if len(s.cursors) >= maxCursors {
		s.dropCursorLocked(oldest.token, oldest)
	}
	c.token = rand.Text()
	for s.cursors[c.token] != nil {
		c.token = rand.Text()
	}
	s.order++
	c.order = s.order
	c.expiry = time.Now().Add(cursorTimeout)
	c.timer = time.AfterFunc(cursorTimeout, func() { s.dropCursor(c) })
	for i, life := range lives {
		c.stop[i] = context.AfterFunc(life, func() { s.dropCursor(c) })
	}
	s.cursors[c.token] = c
	return c.token
}
