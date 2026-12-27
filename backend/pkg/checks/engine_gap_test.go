package checks_test

import (
	"testing"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
)

// A machine that sleeps wakes hours later with what it held before. Nothing says yet what became of the objects, so no check judges their age until their source has spoken again.
func TestAfterTheMachineSleptNoAgeIsJudgedOfWhatWasHeldBefore(t *testing.T) {
	inBubble(t, checks.Options{}, func(t *testing.T, r *rig) {
		r.load(t, lateCheck())
		r.inputs.Replace(connA(), widgetType, deadlineObject("w1", 5*time.Minute))
		r.observe(t, connA())
		wantLive(t, r, "conn-a")

		r.clock.Sleep(5 * time.Hour)
		r.settle()

		wantLive(t, r, "conn-a")
	})
}

// The engine does not wait for ever: a watch that survived the sleep sends no list again, and after a while what it holds is what there is.
func TestAfterTheMachineSleptAQuietTypeIsJudgedAgainLater(t *testing.T) {
	inBubble(t, checks.Options{}, func(t *testing.T, r *rig) {
		r.load(t, lateCheck())
		r.inputs.Replace(connA(), widgetType, deadlineObject("w1", 5*time.Minute))
		r.observe(t, connA())
		r.clock.Sleep(5 * time.Hour)
		r.settle()

		r.clock.Advance(90 * time.Second)
		r.settle()
		wantLive(t, r, "conn-a")

		r.clock.Advance(time.Minute)
		r.settle()
		wantLive(t, r, "conn-a", demo+"/widget.late|w1")
	})
}

// Where the source says after the sleep that it lost its place, nothing is judged until it lists again, however long that takes.
func TestAfterTheMachineSleptATypeThatRelistsIsJudgedOnlyFromItsList(t *testing.T) {
	inBubble(t, checks.Options{}, func(t *testing.T, r *rig) {
		r.load(t, lateCheck())
		r.inputs.Replace(connA(), widgetType, deadlineObject("w1", 5*time.Minute))
		r.observe(t, connA())
		r.clock.Sleep(5 * time.Hour)
		r.settle()

		r.inputs.Reset(connA(), widgetType)
		r.settle()
		r.clock.Advance(time.Hour)
		r.settle()
		// The source lost its place and has not listed again: however long ago the machine woke, nothing is judged of it.
		wantLive(t, r, "conn-a")

		r.inputs.Replace(connA(), widgetType, deadlineObject("w1", 5*time.Minute))
		r.settle()
		// The list is the word on it now: the next step of the clock judges its age.
		r.clock.Advance(30 * time.Second)
		r.settle()
		wantLive(t, r, "conn-a", demo+"/widget.late|w1")
	})
}
