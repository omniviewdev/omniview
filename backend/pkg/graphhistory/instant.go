package graphhistory

import (
	"fmt"
	"strconv"
	"time"
)

// maxInstantDigits is the most digits an instant has: the largest int64 is nineteen digits long.
const maxInstantDigits = 19

// Instant is a point in time as it crosses the Wails binding: the number of microseconds since 1970-01-01T00:00:00Z,
// written in base ten, in a string. The runtime never lets a 64-bit integer pass through a JavaScript number, so an
// instant is a string, never a number. The precision of the recorded history is one microsecond, and an instant
// is exact to it.
//
// The canonical form is a digit from "1" to "9" followed by up to eighteen digits, with no sign, no leading zero and no
// space. The empty Instant means "not set": in a query it takes the default that the field names (now, or no bound),
// and in a result it means the instant is not known or has not happened (the end of a version that is still current).
type Instant string

// InstantOf returns the instant of t, cut to the microsecond. The zero time, and any time at or before the epoch, is
// the empty Instant.
func InstantOf(t time.Time) Instant {
	if t.IsZero() {
		return ""
	}
	return InstantFromMicros(t.UnixMicro())
}

// InstantFromMicros returns the instant that is micros microseconds after the epoch. A count of zero or less is the
// empty Instant: no recorded fact is as old as the epoch.
func InstantFromMicros(micros int64) Instant {
	if micros <= 0 {
		return ""
	}
	return Instant(strconv.FormatInt(micros, 10))
}

// IsZero reports whether the instant is the empty Instant.
func (i Instant) IsZero() bool { return i == "" }

// Micros returns the instant as a count of microseconds since the epoch, and zero for the empty Instant. It refuses
// text that is not in canonical form, so that two spellings of one instant never both reach a query.
func (i Instant) Micros() (int64, error) {
	if i == "" {
		return 0, nil
	}
	text := string(i)
	if len(text) > maxInstantDigits || text[0] == '0' {
		return 0, errInstant
	}
	for position := range len(text) {
		if text[position] < '0' || text[position] > '9' {
			return 0, errInstant
		}
	}
	micros, err := strconv.ParseInt(text, 10, 64)
	if err != nil {
		return 0, errInstant
	}
	return micros, nil
}

// Time returns the instant as a time in UTC, and the zero time for the empty Instant.
func (i Instant) Time() (time.Time, error) {
	micros, err := i.Micros()
	if err != nil || micros == 0 {
		return time.Time{}, err
	}
	return time.UnixMicro(micros).UTC(), nil
}

var errInstant = fmt.Errorf("%w: an instant is microseconds since the epoch in canonical decimal", ErrInvalid)
