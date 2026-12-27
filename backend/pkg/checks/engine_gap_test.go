package checks_test

import (
	"testing"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
)

// awake lets a machine that is not asleep run for a while: its timers fire on time.
func awake(r *rig, d time.Duration) {
	for ; d > 0; d -= 30 * time.Second {
		r.clock.Advance(30 * time.Second)
		r.settle()
	}
}

// A machine that sleeps wakes hours later with what it held before. Nothing says yet what became of the objects, so no check judges their age until their source has spoken again.
func TestAfterTheMachineSleptNoAgeIsJudgedOfWhatWasHeldBefore(t *testing.T) {
	inBubble(t, checks.Options{}, func(t *testing.T, r *rig) {
		r.load(t, lateCheck())
		r.inputs.Replace(connA(), widgetType, deadlineObject("w1", 5*time.Minute))
		r.observe(t, connA())
		wantLive(t, r, "conn-a")

		r.clock.Sleep(5 * time.Hour)
		r.clock.Advance(0)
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
		r.clock.Advance(0)
		r.settle()

		awake(r, 90*time.Second)
		wantLive(t, r, "conn-a")

		awake(r, time.Minute)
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
		r.clock.Advance(0)
		r.settle()

		r.inputs.Reset(connA(), widgetType)
		r.settle()
		awake(r, time.Hour)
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

// A step that the sleep held back is not lost: the type is judged when the hold ends, and not only at the next step of the check, a day later.
func TestAfterTheMachineSleptACheckOfADailyStepJudgesWhenTheHoldEnds(t *testing.T) {
	for name, end := range map[string]func(r *rig){
		"by time":   func(r *rig) { awake(r, 3*time.Minute) },
		"by a list": func(r *rig) { r.inputs.Replace(connA(), widgetType, deadlineObject("w1", 5*time.Minute)) },
	} {
		t.Run(name, func(t *testing.T) {
			inBubble(t, checks.Options{}, func(t *testing.T, r *rig) {
				daily := lateCheck()
				daily.Clock = "24h"
				r.load(t, daily)
				r.inputs.Replace(connA(), widgetType, deadlineObject("w1", 5*time.Minute))
				r.observe(t, connA())
				r.clock.Sleep(30 * time.Hour)
				r.clock.Advance(0)
				r.settle()
				wantLive(t, r, "conn-a")

				end(r)
				r.settle()

				wantLive(t, r, "conn-a", demo+"/widget.late|w1")
			})
		})
	}
}

// Whatever else has a type judged again while it is held, a check that was just turned on, say, judges no age either.
func TestAfterTheMachineSleptACheckTurnedOnJudgesNoAgeWhileHeld(t *testing.T) {
	inBubble(t, checks.Options{}, func(t *testing.T, r *rig) {
		// Another check of the type, which reads no clock, so that the type stays held while this one is turned off and on.
		r.load(t, lateCheck(), widgetCheck())
		r.inputs.Replace(connA(), widgetType, deadlineObject("w1", 5*time.Minute))
		r.observe(t, connA())
		r.clock.Sleep(5 * time.Hour)
		r.clock.Advance(0)
		r.settle()

		r.settings.Enable("conn-a", lateCheck().ID, false)
		r.settle()
		r.settings.Enable("conn-a", lateCheck().ID, true)
		r.settle()
		wantLive(t, r, "conn-a")

		awake(r, 3*time.Minute)
		wantLive(t, r, "conn-a", demo+"/widget.late|w1")
	})
}

// A list that came after waking and before the engine noticed that it slept is fresh: nothing is held for it.
func TestAfterTheMachineSleptAListThatCameFirstIsNotHeld(t *testing.T) {
	inBubble(t, checks.Options{}, func(t *testing.T, r *rig) {
		r.load(t, lateCheck())
		r.inputs.Replace(connA(), widgetType, deadlineObject("w1", 5*time.Minute))
		r.observe(t, connA())
		r.clock.Sleep(5 * time.Hour)
		r.inputs.Replace(connA(), widgetType, deadlineObject("w1", 5*time.Minute))
		r.settle()

		r.clock.Advance(0)
		r.settle()

		wantLive(t, r, "conn-a", demo+"/widget.late|w1")
	})
}
