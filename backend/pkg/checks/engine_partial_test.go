package checks_test

import (
	"slices"
	"testing"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
)

// A source that may list only part of a type gives what it can: that is judged, and nothing is taken to be gone.

func TestAPartOfATypeIsJudged(t *testing.T) {
	inBubble(t, checks.Options{}, func(t *testing.T, r *rig) {
		r.load(t, widgetCheck())
		r.observe(t, connA())

		r.inputs.Partial(connA(), widgetType, object("w-0", "failed"), object("w-1", "ok"))
		wantLive(t, r, "conn-a", "demo/widget.failed|w-0")

		r.inputs.Partial(connA(), widgetType, object("w-0", "ok"), object("w-1", "failed"))
		wantLive(t, r, "conn-a", "demo/widget.failed|w-1")
		if r.engine.Coverage("conn-a").Stale {
			t.Fatal("what was judged of a part waits for a list")
		}
	})
}

func TestWhatAPartDoesNotNameIsStaleAndAWholeListResolvesIt(t *testing.T) {
	inBubble(t, checks.Options{}, func(t *testing.T, r *rig) {
		r.load(t, widgetCheck())
		list := objects("w", 4, failAll)
		r.inputs.Replace(connA(), widgetType, list...)
		r.observe(t, connA())

		r.inputs.Partial(connA(), widgetType, list[0], list[2])
		wantLive(t, r, "conn-a",
			"demo/widget.failed|w-0", "demo/widget.failed|w-1|stale:relist", "demo/widget.failed|w-2", "demo/widget.failed|w-3|stale:relist")
		if r.engine.Coverage("conn-a").Stale {
			t.Fatal("the connection waits for a list of a type that is told in part")
		}

		// One that the part before did not name is named again, unchanged: it is confirmed.
		r.inputs.Partial(connA(), widgetType, list[1])
		wantLive(t, r, "conn-a",
			"demo/widget.failed|w-0|stale:relist", "demo/widget.failed|w-1", "demo/widget.failed|w-2|stale:relist", "demo/widget.failed|w-3|stale:relist")

		r.inputs.Replace(connA(), widgetType, list[0], list[1])
		wantLive(t, r, "conn-a", "demo/widget.failed|w-0", "demo/widget.failed|w-1")
	})
}

func TestAResetFollowedByAPartConfirmsWhatThePartNames(t *testing.T) {
	inBubble(t, checks.Options{}, func(t *testing.T, r *rig) {
		r.load(t, widgetCheck())
		list := objects("w", 2, failAll)
		r.inputs.Replace(connA(), widgetType, list...)
		r.observe(t, connA())

		r.inputs.Reset(connA(), widgetType)
		r.inputs.Partial(connA(), widgetType, list[1])

		wantLive(t, r, "conn-a", "demo/widget.failed|w-0|stale:relist", "demo/widget.failed|w-1")
		if r.engine.Coverage("conn-a").Stale {
			t.Fatal("the connection still waits for a list")
		}
	})
}

// A type that is told in part cannot be scanned, so a check that turns on judges it with what comes next.
func TestACheckThatTurnsOnJudgesAPartAtItsNextDelivery(t *testing.T) {
	inBubble(t, checks.Options{}, func(t *testing.T, r *rig) {
		r.observe(t, connA())
		r.load(t, widgetCheck())
		r.inputs.Partial(connA(), widgetType, object("w-0", "failed"), object("w-1", "failed"))
		second := widgetCheck()
		second.ID = "demo/widget.again"
		r.load(t, widgetCheck(), second)
		wantLive(t, r, "conn-a", "demo/widget.failed|w-0", "demo/widget.failed|w-1")
		before := r.engine.Evaluations()

		r.inputs.Partial(connA(), widgetType, object("w-0", "failed"), object("w-1", "failed"))

		wantLive(t, r, "conn-a",
			"demo/widget.again|w-0", "demo/widget.again|w-1", "demo/widget.failed|w-0", "demo/widget.failed|w-1")
		if made := r.engine.Evaluations() - before; made != 2 {
			t.Fatalf("%d evaluations, want one of the new check for each object", made)
		}
		r.inputs.Partial(connA(), widgetType, object("w-0", "failed"), object("w-1", "failed"))
		if made := r.engine.Evaluations() - before; made != 2 {
			t.Fatalf("%d evaluations after a delivery that changed nothing, want still 2", made)
		}
	})
}

func TestPartsAndThenTheWholeEqualTheWhole(t *testing.T) {
	whole := objects("w", 4, evenFail)[1:]
	run := func(deliver func(r *rig)) []string {
		var got []string
		inBubble(t, checks.Options{}, func(t *testing.T, r *rig) {
			r.load(t, widgetCheck())
			r.observe(t, connA())
			deliver(r)
			got = r.live("conn-a")
		})
		return got
	}
	want := run(func(r *rig) { r.inputs.Replace(connA(), widgetType, whole...) })
	got := run(func(r *rig) {
		r.inputs.Replace(connA(), widgetType, objects("w", 4, failAll)...)
		r.inputs.Partial(connA(), widgetType, object("w-0", "failed"), object("w-2", "ok"))
		r.inputs.Partial(connA(), widgetType, object("w-3", "failed"))
		r.inputs.Replace(connA(), widgetType, whole...)
	})
	if !slices.Equal(got, want) || len(want) == 0 {
		t.Fatalf("after parts and the whole: %v, the whole alone: %v", got, want)
	}
}
