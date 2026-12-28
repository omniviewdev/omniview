package quit

import (
	"syscall"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"
)

// Windows hands starts over through a queue of one that its main thread fills, and bringing a window back waits for that thread: the
// word is taken at once, however long the window takes.
func TestASecondStartIsTakenAtOnce(t *testing.T) {
	synctest.Test(t, func(_ *testing.T) {
		release, shown := make(chan struct{}), make(chan struct{}, 3)
		start := new(SecondStart)
		start.Shows(func() {
			shown <- struct{}{}
			<-release
		})

		for range 3 {
			start.Heard(application.SecondInstanceData{})
		}

		for range 3 {
			<-shown
		}
		close(release)
	})
}

// A start that comes while the app quits is not lost: it starts again once this one has ended.
func TestAStartWhileTheAppQuitsIsStartedAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		leaving := false
		start := new(SecondStart)
		start.Leaving = func() bool { return leaving }
		start.Shows(func() {})
		again := 0

		start.Heard(application.SecondInstanceData{})
		start.LaunchAgain(func() { again++ })
		require.Zero(t, again)

		leaving = true
		start.Heard(application.SecondInstanceData{})
		start.LaunchAgain(func() { again++ })
		require.Equal(t, 1, again)

		// An update's helper waits for this process to end and starts the new version itself: a launch here would start the old one beside it.
		start.Replaced = func() bool { return true }
		start.LaunchAgain(func() { again++ })
		require.Equal(t, 1, again)
	})
}

// A system that goes down sends SIGTERM: a start that comes during that quit launches nothing after it.
func TestAStartDuringAQuitBySignalLaunchesNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		gate, _, _, _, resumed := endingGate()
		start := new(SecondStart)
		start.Leaving, start.Replaced = gate.Leaving, gate.BySystem
		start.Shows(func() {})
		go gate.hear()
		gate.signals <- syscall.SIGTERM
		require.True(t, <-resumed)
		launched := 0

		start.Heard(application.SecondInstanceData{})
		start.LaunchAgain(func() { launched++ })

		require.Zero(t, launched)
		close(gate.signals)
	})
}
