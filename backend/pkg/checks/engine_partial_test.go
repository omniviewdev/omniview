package checks_test

import (
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/checks/memports"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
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

// Unknown is what a check cannot decide of the objects that are there now, however often each was judged: not what has since got the value it lacked, nor what is gone.
func TestUnknownCountsTheObjectsThatAreUndecidedNow(t *testing.T) {
	inBubble(t, checks.Options{}, func(t *testing.T, r *rig) {
		r.load(t, widgetCheck())
		r.observe(t, connA())
		lacking := func(key, note string) memports.Object {
			o := object(key, "")
			o.Facts = map[string]resourcev2.FactValue{"note": resourcev2.StringFact(note)}
			return o
		}
		undecided := func() uint64 {
			r.settle()
			var sum uint64
			for _, row := range r.engine.Coverage("conn-a").Rows {
				for _, count := range row.Unknown {
					sum += count
				}
			}
			return sum
		}

		r.inputs.Replace(connA(), widgetType, lacking("w-0", "a"), lacking("w-1", "a"), lacking("w-2", "a"), object("w-3", "ok"))
		require.Equal(t, uint64(3), undecided())
		for i := range 5 {
			r.inputs.Put(connA(), widgetType, lacking("w-0", strconv.Itoa(i)))
		}
		require.Equal(t, uint64(3), undecided(), "an object that changes is one object")
		r.inputs.Put(connA(), widgetType, object("w-0", "ok"))
		require.Equal(t, uint64(2), undecided(), "it has the value now")
		r.inputs.Remove(connA(), widgetType, "w-1")
		require.Equal(t, uint64(1), undecided(), "it is deleted")
		r.inputs.Replace(connA(), widgetType, object("w-3", "ok"))
		require.Equal(t, uint64(0), undecided(), "the whole list does not name it")
	})
}

// The engine's own scan reads a part: a check that turns on judges it with nothing delivered, and the counts stay.
func TestAPartIsScannedForACheckThatTurnsOn(t *testing.T) {
	inBubble(t, checks.Options{}, func(t *testing.T, r *rig) {
		r.observe(t, connA())
		r.load(t, widgetCheck())
		r.inputs.Partial(connA(), widgetType, object("w-0", "failed"), object("w-1", "failed"))
		second := widgetCheck()
		second.ID = "demo/widget.again"

		r.load(t, widgetCheck(), second)

		wantLive(t, r, "conn-a",
			"demo/widget.again|w-0", "demo/widget.again|w-1", "demo/widget.failed|w-0", "demo/widget.failed|w-1")
		for _, row := range r.engine.Coverage("conn-a").Rows {
			if row.Evaluated != 2 {
				t.Fatalf("%s counts %d evaluations, want 2", row.Check, row.Evaluated)
			}
		}
	})
}

func TestAClockCheckIsJudgedOnAPart(t *testing.T) {
	inBubble(t, checks.Options{}, func(t *testing.T, r *rig) {
		r.load(t, lateCheck())
		r.observe(t, connA())
		r.inputs.Partial(connA(), widgetType, deadlineObject("w-0", 80*time.Second))
		wantLive(t, r, "conn-a")

		r.clock.Advance(90 * time.Second)
		r.settle()

		wantLive(t, r, "conn-a", "demo/widget.late|w-0")
	})
}

func TestAPartOfOneTypeLeavesTheFindingsOfAnother(t *testing.T) {
	inBubble(t, checks.Options{}, func(t *testing.T, r *rig) {
		r.load(t, widgetCheck(), gadgetCheck())
		r.inputs.Replace(connA(), widgetType, object("w-0", "failed"))
		r.inputs.Replace(connA(), gadgetType, object("g-0", "failed"))
		r.observe(t, connA())

		r.inputs.Partial(connA(), widgetType)

		wantLive(t, r, "conn-a", "demo/gadget.failed|g-0", "demo/widget.failed|w-0|stale:relist")
	})
}

func TestAFindingThatIsStaleAlreadyKeepsItsReason(t *testing.T) {
	inBubble(t, checks.Options{}, func(t *testing.T, r *rig) {
		r.load(t, widgetCheck())
		r.inputs.Replace(connA(), widgetType, object("w-0", "failed"))
		r.observe(t, connA())
		silent := object("w-0", "ok")
		delete(silent.Facts, "status")
		r.inputs.Replace(connA(), widgetType, silent)
		before := r.live("conn-a")

		r.inputs.Partial(connA(), widgetType)

		if after := r.live("conn-a"); !slices.Equal(after, before) || len(after) != 1 {
			t.Fatalf("live findings = %v, want %v", after, before)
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
