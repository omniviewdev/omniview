package signalbind

import (
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
)

// Hold gives a binder the reads of a connection with no loop to take them.
func (b *Binder) Hold(connection string, route Route, reads []checks.Read) {
	b.hold(connection, route, reads)
}

// RoundNow plans one round at now, makes its calls one after another on the caller's goroutine without the spacing of
// reads, and stores what they bring.
func (b *Binder) RoundNow(now time.Time) {
	r := b.plan(now)
	for len(r.queue) > 0 {
		j := r.queue[0]
		r.queue = r.queue[1:]
		if j.group != nil {
			j.at = now
			if window := j.group.key.window; window > 0 {
				j.grid = grid(now, window, j.group.interval)
			}
		}
		r.inFlight++
		ended := b.call(j)
		b.apply(r, &ended)
	}
	b.end(r)
}
