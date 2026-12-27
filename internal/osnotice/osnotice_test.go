package osnotice

import (
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/activity"
)

var _ Runs = (*activity.Service)(nil)

// desk is a system, a host and its runs, which a test changes while nothing goes on.
type desk struct {
	t       *testing.T
	notices *Notices

	on, allowed, front, held bool
	refuses                  error
	refused                  int
	hangs                    chan struct{}
	runs                     []activity.AwayRun
	up                       map[string]Notice
	banners                  []string
	order                    []string
	settled                  map[string]bool
	left                     []string
}

func (d *desk) Allowed() bool { return d.allowed }
func (d *desk) Show(notice Notice) error {
	if d.hangs != nil {
		<-d.hangs
	}
	if d.refuses != nil {
		d.refused++
		return d.refuses
	}
	d.up[notice.ID] = notice
	d.banners = append(d.banners, notice.Title)
	d.order = append(d.order, strings.TrimPrefix(notice.ID, "run:"))
	return nil
}
func (d *desk) Remove(id string)             { delete(d.up, id) }
func (d *desk) AwayRuns() []activity.AwayRun { return slices.Clone(d.runs) }
func (d *desk) HoldNotices(since time.Time) {
	d.held = !since.IsZero()
	for i := range d.runs {
		if d.runs[i].Question == "" {
			d.runs[i].News = d.held && !d.settled[d.runs[i].ID] && !d.runs[i].EndedAt.Before(since)
		}
	}
}
func (d *desk) TakeAway(id string) bool { return !d.settled[id] }
func (d *desk) SettleAway(id string, told bool) {
	d.settled[id] = true
	if !told {
		d.left = append(d.left, id)
	}
	for i := range d.runs {
		if d.runs[i].ID == id {
			d.runs[i].News = false
		}
	}
}

// change changes something, says so, and gives it time.
func (d *desk) change(after time.Duration, change func()) {
	d.t.Helper()
	synctest.Wait()
	change()
	d.notices.Changed()
	time.Sleep(after)
	synctest.Wait()
}

func (d *desk) add(run activity.AwayRun) {
	if run.Question == "" {
		run.EndedAt = time.Now()
	}
	run.Plugin, run.Connection = "alpha", "c-1"
	run.Name = "Text of a plugin"
	run.News = true
	d.runs = append(d.runs, run)
}

func (d *desk) fail(id string) { d.add(activity.AwayRun{ID: id, State: "failed"}) }
func (d *desk) gone(id string) {
	d.runs = slices.DeleteFunc(d.runs, func(run activity.AwayRun) bool { return run.ID == id })
}

func (d *desk) ids() []string {
	ids := []string{}
	for id := range d.up {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}

func away(t *testing.T, test func(t *testing.T, d *desk)) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		d := &desk{t: t, on: true, allowed: true, up: map[string]Notice{}, settled: map[string]bool{}}
		d.notices = New(d, Host{
			Runs: d, On: func() bool { return d.on }, Front: func() bool { return d.front },
			Place: func(string, string) string { return "prod-eu" },
		})
		synctest.Wait()
		defer func() {
			d.notices.Close()
			require.False(t, d.held)
		}()
		test(t, d)
	})
}

func TestAFailureIsToldInTheWordsOfTheHost(t *testing.T) {
	away(t, func(t *testing.T, d *desk) {
		d.change(2*time.Second, func() { d.fail("a") })
		require.Equal(t, map[string]Notice{"run:a": {ID: "run:a", Title: "Activity failed", Body: "prod-eu"}}, d.up)
		require.True(t, d.settled["a"])
		require.Empty(t, d.left)
		d.change(time.Minute, func() {})
		require.Len(t, d.banners, 1)
		d.change(2*time.Second, func() { d.add(activity.AwayRun{ID: "b", State: "unknown"}) })
		require.Equal(t, "Outcome unknown", d.up["run:b"].Title)
	})
}

func TestWhatIsReadInAWindowIsTakenBack(t *testing.T) {
	away(t, func(t *testing.T, d *desk) {
		d.change(2*time.Second, func() { d.fail("a") })
		d.change(0, func() { d.gone("a") })
		require.Empty(t, d.up)
		d.change(500*time.Millisecond, func() { d.fail("b") })
		d.change(time.Minute, func() { d.gone("b") })
		require.Len(t, d.banners, 1, "read before it was told")
	})
}

func TestNothingIsToldWhileOmniviewIsInFront(t *testing.T) {
	away(t, func(t *testing.T, d *desk) {
		d.change(time.Minute, func() { d.front = true; d.fail("a") })
		require.False(t, d.held)
		d.change(time.Minute, func() { d.front = false })
		require.Empty(t, d.up, "it ended before the person left")
		require.True(t, d.held)
		d.change(500*time.Millisecond, func() { d.fail("b") })
		d.change(time.Minute, func() { d.front = true })
		require.Empty(t, d.up, "the person came back")
	})
}

func TestAQuestionIsToldOnceItIsLeftAndGoesWithItsAnswer(t *testing.T) {
	away(t, func(t *testing.T, d *desk) {
		d.change(time.Minute, func() { d.front = true; d.add(activity.AwayRun{ID: "a", Question: "q-1"}) })
		require.Empty(t, d.up)
		d.change(2*time.Second, func() { d.front = false })
		require.Equal(t, map[string]Notice{"run:a:asks": {ID: "run:a:asks", Title: "Needs an answer", Body: "prod-eu"}}, d.up)
		d.change(2*time.Second, func() { d.runs[0].Question = "q-2" })
		require.Len(t, d.banners, 2, "it asks another")
		d.change(0, func() { d.gone("a") })
		require.Empty(t, d.up)
	})
}

func TestManyAreOne(t *testing.T) {
	away(t, func(t *testing.T, d *desk) {
		for i := range 3 {
			d.change(2*time.Second, func() { d.fail(strconv.Itoa(i)) })
		}
		require.Len(t, d.up, 3)
		d.change(2*time.Second, func() { d.add(activity.AwayRun{ID: "3", State: "unknown"}) })
		require.Equal(t, map[string]Notice{"runs": {ID: "runs", Title: "3 failed, 1 unknown", Body: "prod-eu"}}, d.up)
		before := len(d.banners)
		for i := range 36 {
			d.change(time.Second, func() { d.fail(strconv.Itoa(10 + i)) })
		}
		require.Len(t, d.settled, 40, "no window waits for the next time")
		d.change(time.Minute, func() {})
		require.Equal(t, "39 failed, 1 unknown", d.up["runs"].Title)
		require.LessOrEqual(t, len(d.banners)-before, 3)
		d.change(time.Second, func() { d.runs = d.runs[8:] })
		require.Empty(t, d.up, "the person is back, and the bell has the others")
		d.change(2*time.Minute, func() {})
		d.change(2*time.Second, func() { d.fail("later") })
		require.Equal(t, []string{"run:later"}, d.ids())
	})
}

func TestWhatFailsAllDayIsToldMoreAndMoreSeldom(t *testing.T) {
	away(t, func(t *testing.T, d *desk) {
		for i := range 8 * 60 {
			d.change(time.Minute, func() { d.fail(strconv.Itoa(2 * i)); d.fail(strconv.Itoa(2*i + 1)) })
		}
		d.change(longest, func() {})
		require.Equal(t, "960 failed", d.up["runs"].Title)
		require.Less(t, len(d.banners), 60)
	})
}

func TestWhatWasOpenAtTheStartIsNoNews(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := &desk{t: t, on: true, allowed: true, up: map[string]Notice{}, settled: map[string]bool{}}
		d.fail("old")
		time.Sleep(time.Second)
		d.notices = New(d, Host{Runs: d, On: func() bool { return true }, Front: func() bool { return false }, Place: func(string, string) string { return "" }})
		time.Sleep(time.Minute)
		d.notices.Close()
		require.Empty(t, d.banners)
	})
}

func TestTheEndOfTheHostDoesNotWaitForTheSystem(t *testing.T) {
	away(t, func(t *testing.T, d *desk) {
		d.hangs = make(chan struct{})
		d.change(2*time.Second, func() { d.fail("a") })
		began := time.Now()
		d.notices.Close()
		require.LessOrEqual(t, time.Since(began), 2*time.Second)
		close(d.hangs)
		synctest.Wait()
	})
}

// The notice of many is put up again after a while only, and a window does not ask for as long.
func TestWhatJoinsTheManyIsAWindowsToTell(t *testing.T) {
	away(t, func(t *testing.T, d *desk) {
		d.change(2*time.Second, func() {
			for i := range 4 {
				d.fail(strconv.Itoa(i))
			}
		})
		require.Empty(t, d.left)
		d.change(2*time.Second, func() { d.fail("fifth") })
		require.Equal(t, []string{"fifth"}, d.left)
		d.change(time.Minute, func() { d.front = true })
		require.Equal(t, "4 failed", d.up["runs"].Title)
		d.change(time.Minute, func() { d.front = false })
		require.Equal(t, "5 failed", d.up["runs"].Title)
	})
}

func TestAQuestionDoesNotWaitForTheMany(t *testing.T) {
	away(t, func(t *testing.T, d *desk) {
		d.change(2*time.Second, func() {
			for i := range 9 {
				d.fail(strconv.Itoa(i))
			}
		})
		require.Equal(t, []string{"runs"}, d.ids())
		d.change(2*time.Second, func() { d.fail("x"); d.add(activity.AwayRun{ID: "a", Question: "q"}) })
		require.Equal(t, []string{"run:a:asks", "runs"}, d.ids())
		require.Equal(t, "9 failed", d.up["runs"].Title)
		d.change(10*time.Second, func() {})
		require.Equal(t, "10 failed", d.up["runs"].Title)
	})
}

func TestTheSwitchAndThePermission(t *testing.T) {
	for name, set := range map[string]func(d *desk, to bool){"switch": func(d *desk, to bool) { d.on = to }, "permission": func(d *desk, to bool) { d.allowed = to }} {
		t.Run(name, func(t *testing.T) {
			away(t, func(t *testing.T, d *desk) {
				d.change(2*time.Second, func() { set(d, false); d.fail("a") })
				require.Empty(t, d.up)
				require.False(t, d.held, "the windows tell")
				require.False(t, d.settled["a"])
				d.change(2*time.Second, func() { set(d, true) })
				require.Empty(t, d.up, "it ended while it was off")
				d.change(2*time.Second, func() { d.fail("b") })
				require.Len(t, d.up, 1)
				d.change(0, func() { set(d, false) })
				require.Empty(t, d.up)
			})
		})
	}
}

func TestWhatTheSystemDoesNotShowIsAWindowsToTell(t *testing.T) {
	away(t, func(t *testing.T, d *desk) {
		d.refuses = errors.New("no")
		d.change(time.Hour, func() { d.fail("a") })
		require.Equal(t, []string{"a"}, d.left)
		require.Equal(t, 1, d.refused)
		d.change(time.Hour, func() {})
		require.Equal(t, 1, d.refused, "it is asked once for each")
	})
}

func TestAManyThatIsNotShownLeavesTheOnesThatAre(t *testing.T) {
	away(t, func(t *testing.T, d *desk) {
		d.change(2*time.Second, func() { d.fail("a"); d.fail("b"); d.fail("c") })
		require.Equal(t, []string{"a", "b", "c"}, d.order)
		d.refuses = errors.New("no")
		d.change(2*time.Second, func() { d.fail("d") })
		require.Equal(t, []string{"run:a", "run:b", "run:c"}, d.ids())
		require.Equal(t, []string{"d"}, d.left)
		d.refuses = nil
		d.change(2*time.Second, func() { d.gone("a"); d.gone("d") })
		require.Equal(t, []string{"run:b", "run:c"}, d.ids())
		d.change(2*time.Second, func() { d.fail("e") })
		require.Equal(t, []string{"run:b", "run:c", "run:e"}, d.ids())
		d.change(2*time.Second, func() { d.fail("f") })
		require.Equal(t, "4 failed", d.up["runs"].Title)
		require.Len(t, d.up, 1)
	})
}

func TestASystemThatDoesNotAnswerIsAskedOnceForAll(t *testing.T) {
	away(t, func(t *testing.T, d *desk) {
		d.refuses = errors.New("no")
		d.change(2*time.Second, func() {
			for _, id := range []string{"q", "r"} {
				d.add(activity.AwayRun{ID: id, Question: "of " + id})
			}
			d.fail("a")
			d.fail("b")
		})
		require.Equal(t, 1, d.refused)
		require.ElementsMatch(t, []string{"q", "r", "a", "b"}, d.left)
	})
}

func TestTheEndOfTheHostLeavesNoQuestion(t *testing.T) {
	away(t, func(t *testing.T, d *desk) {
		d.change(2*time.Second, func() { d.fail("a"); d.add(activity.AwayRun{ID: "b", Question: "q"}) })
		require.Len(t, d.up, 2)
		d.notices.Close()
		require.Equal(t, []string{"run:a"}, d.ids())
	})
}

func TestANameSaysNoSecretAndNoPlugin(t *testing.T) {
	run := activity.AwayRun{ID: "a", State: "failed", Name: "Text of a plugin"}
	require.Empty(t, word(run, "Authorization: Bearer abcdefghijklmnopqrstuvwxyz0123456789").Body)
	require.Equal(t, Notice{ID: "run:a", Title: "Activity failed", Body: ""}, word(run, ""))
}
