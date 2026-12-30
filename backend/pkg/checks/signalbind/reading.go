package signalbind

import (
	"time"

	"github.com/omniviewdev/plugin-sdk/pkg/check"
	"github.com/omniviewdev/plugin-sdk/pkg/signals/unit"
)

// batchRead is what every subject of one read shares.
type batchRead struct {
	at time.Time
	// cadence is how often the signal is read: a read or a sample older than two of them says nothing.
	cadence time.Duration
	unit    unit.ID
	// from, to and points are the grid of a window read, in microseconds. A current read has none.
	from, to int64
	points   int
	// round is the start of the round that read it, which says when it is due again: the reads of a round start one
	// after another, and a signal that may be read every minute is due again in the next round.
	round time.Time
}

// reaches is the time that the data of a read goes to: the end of the grid of a window, and the read itself for a
// current value.
func (r *batchRead) reaches() time.Time {
	if r.points == 0 {
		return r.at
	}
	return time.UnixMicro(r.to)
}

// reading is what one read told of one subject.
type reading struct {
	read        *batchRead
	incarnation *string
	// reason says why there is nothing to reduce, and is empty when there is.
	reason check.Reason
	// source is why the source could not be read, and is empty for what it says of the subject itself.
	source Reason
	series series
}

// series is what is kept of the values of one subject. A current read holds one value, as first and last.
type series struct {
	first, last, min, max, mean float64
	firstAt, lastAt             int64
	values                      int
}

func sameIncarnation(a, b *string) bool { return a == b || a != nil && b != nil && *a == *b }
