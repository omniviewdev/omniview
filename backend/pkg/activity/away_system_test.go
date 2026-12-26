package activity_test

import (
	"errors"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/activity"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/internal/osnotice"
)

type system struct {
	shown   atomic.Int32
	refuses atomic.Bool
	takes   time.Duration
}

func (s *system) Allowed() bool { return true }
func (s *system) Remove(string) {}
func (s *system) Show(osnotice.Notice) error {
	time.Sleep(s.takes)
	if s.refuses.Load() {
		return errors.New("no")
	}
	s.shown.Add(1)
	return nil
}

// Each end is told by exactly one: a window in view that asks for as long as it does (NOTICE_TIMES of the windows), or the system.
func TestAnEndIsToldByExactlyOne(t *testing.T) {
	for name, tc := range map[string]struct {
		// leaves is when the person leaves Omniview after the end, and returns when they are back; 0 is never.
		leaves, returns, takes time.Duration
		refuses, isAway        bool
		bySystem               bool
	}{
		"away":                           {isAway: true, bySystem: true},
		"away, and the system is slow":   {isAway: true, takes: 4 * time.Second, bySystem: true},
		"leaves right after the end":     {leaves: 200 * time.Millisecond},
		"the system refuses":             {isAway: true, refuses: true},
		"the system refuses late":        {isAway: true, takes: 4 * time.Second, refuses: true},
		"comes back before it was told":  {isAway: true, returns: 500 * time.Millisecond},
		"comes back while it is shown":   {isAway: true, returns: 2 * time.Second, takes: 4 * time.Second, bySystem: true},
		"comes back while it is refused": {isAway: true, returns: 2 * time.Second, takes: 4 * time.Second, refuses: true},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s := activity.ServiceForTest(t)
				defer func() { require.NoError(t, s.Shutdown()) }()
				var front atomic.Bool
				front.Store(!tc.isAway)
				shown := &system{takes: tc.takes}
				shown.refuses.Store(tc.refuses)
				notices := osnotice.New(shown, osnotice.Host{
					Runs: s, On: func() bool { return true }, Front: front.Load, Place: func(string, string) string { return "" },
				})
				defer notices.Close()
				s.OnRunsChange(notices.Changed)
				synctest.Wait()
				time.Sleep(time.Second)

				window := invocation.NewScope(invocation.KindWindow).Principal()
				id := activity.EndedRunForTest(t, s, window)
				move := func(after time.Duration, to bool) {
					if after > 0 {
						time.AfterFunc(after, func() { front.Store(to); notices.Changed() })
					}
				}
				move(tc.leaves, false)
				move(tc.returns, true)

				byWindow := 0
				for range 6 {
					time.Sleep(1700 * time.Millisecond)
					turns := activity.WindowInViewForTest(s, window, id, front.Load())
					byWindow += len(turns.Mine)
					if len(turns.Later) == 0 {
						break
					}
				}
				time.Sleep(time.Minute)
				if tc.bySystem {
					require.Equal(t, []int{0, 1}, []int{byWindow, int(shown.shown.Load())})
				} else {
					require.Equal(t, []int{1, 0}, []int{byWindow, int(shown.shown.Load())})
				}
			})
		})
	}
}
