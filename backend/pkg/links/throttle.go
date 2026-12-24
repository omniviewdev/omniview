package links

import (
	"sync"
	"time"
)

// Throttle bounds how often a connection is asked to list again: a connection is asked at most once in an interval, whoever asks, a person's refresh or a read that finds a type stale.
// It reads no clock and waits for none: the time of a request is given with it, and a request that comes before the interval is over is refused and told when it may come again. It is
// safe for concurrent use.
type Throttle struct {
	mu       sync.Mutex
	interval time.Duration
	asked    map[connection]time.Time
}

// NewThrottle returns a throttle that lets a connection be asked once in each interval.
func NewThrottle(interval time.Duration) *Throttle {
	return &Throttle{mu: sync.Mutex{}, interval: interval, asked: make(map[connection]time.Time)}
}

// Take says whether a connection may be asked to list now, and takes the interval if it may. A request that is refused leaves the interval as it was, and the time it returns is when the
// connection may be asked again.
func (t *Throttle) Take(plugin, name string, now time.Time) (time.Time, bool) {
	key := connection{plugin: plugin, connection: name}
	t.mu.Lock()
	defer t.mu.Unlock()
	if last, found := t.asked[key]; found {
		if next := last.Add(t.interval); now.Before(next) {
			return next, false
		}
	}
	t.asked[key] = now
	return time.Time{}, true
}

// Forget lets go of what the throttle holds of a connection that is gone: a connection that comes back is asked as one that was never asked.
func (t *Throttle) Forget(plugin, name string) {
	t.mu.Lock()
	delete(t.asked, connection{plugin: plugin, connection: name})
	t.mu.Unlock()
}
