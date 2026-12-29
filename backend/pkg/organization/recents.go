package organization

import (
	"context"
	"slices"
	"time"
)

const (
	maxOpened = 200
	// openedEvery is how long a connection that was opened last counts as opened: another opening of it within that time writes nothing.
	openedEvery = time.Minute
	// openedStep is how much later than the last opening the next one is, when the clock does not say so.
	openedStep = time.Millisecond
)

// Opened notes that a person opened a connection, or went to a tab of it. One that no plugin ever listed here is not noted.
func (s *Service) Opened(ctx context.Context, plugin, connection string) error {
	if _, err := actorOf(ctx); err != nil {
		return err
	}
	key := AddressKey{Plugin: plugin, Connection: connection}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrClosed
	}
	was := s.around.Load()
	if !was.heard(key) {
		return nil
	}
	at := s.now()
	if len(was.opened) != 0 {
		last := was.opened[0]
		if last.key == key && at.Sub(last.at) < openedEvery {
			return nil
		}
		if !at.After(last.at) {
			at = last.at.Add(openedStep) // The clock was set back.
		}
	}
	next := make([]opened, 1, min(len(was.opened)+1, maxOpened))
	next[0] = opened{key: key, at: at}
	for _, one := range was.opened {
		if one.key != key && len(next) < maxOpened {
			next = append(next, one)
		}
	}
	s.learn(func(k *known) { k.opened = next })
	return nil
}

// recents are the connections by when a person opened them, the last one first: what the host noted and what the plugins that keep it themselves did. A time of a plugin that is
// still to come is none.
func (k *known) recents(now time.Time) []opened {
	last := make(map[AddressKey]time.Time, len(k.opened))
	for _, one := range k.opened {
		last[one.key] = one.at
	}
	for plugin, laid := range k.laid {
		for connection, at := range laid.Opened {
			key := AddressKey{Plugin: plugin, Connection: connection}
			if at.After(last[key]) && !at.After(now) {
				last[key] = at
			}
		}
	}
	out := make([]opened, 0, len(last))
	for key, at := range last {
		out = append(out, opened{key: key, at: at})
	}
	slices.SortFunc(out, func(a, b opened) int {
		if order := b.at.Compare(a.at); order != 0 {
			return order
		}
		return a.key.compare(b.key)
	})
	return out
}
