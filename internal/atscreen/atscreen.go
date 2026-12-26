// Package atscreen says whether the person whose session this is can be at the screen.
package atscreen

import "time"

//nolint:gochecknoglobals // Never written: a point to count from.
var start = time.Now()

// Here is false while the screen is locked, or shows the session of another user. What cannot be told is true.
func Here() bool { return here() }

// Awake is a clock that stands still while the machine sleeps.
func Awake() time.Duration { return awake() }
