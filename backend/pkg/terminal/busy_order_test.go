package terminal

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// The foreground group and the process list are two reads. The order that a real shell cannot be made to take on demand is made here: the command
// starts after the first and before the second.
func TestACommandThatStartsWhileTheHostLooksIsTheForegroundAndNotAJob(t *testing.T) {
	idle := Foreground{State: StateIdle, Cause: CauseIdle}
	running := Foreground{State: StateBusy, Cause: CauseForeground, Name: "sleep", PGID: 42}
	asJob := Foreground{State: StateBusy, Cause: CauseChildren, Name: "sleep", Jobs: 1}
	listsSleep := func(Foreground) Foreground { return asJob }

	assert.Equal(t, running, childrenUnlessForeground(idle, listsSleep, func() Foreground { return running }))
	// A job in the background is one still: the shell holds the terminal when asked again.
	assert.Equal(t, asJob, childrenUnlessForeground(idle, listsSleep, func() Foreground { return idle }))
}
