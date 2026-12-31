package actions

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	hostactivity "github.com/omniviewdev/omniview/backend/pkg/activity"
	"github.com/omniviewdev/omniview/backend/pkg/runs"
	"github.com/omniviewdev/omniview/internal/appstate"
	logging "github.com/omniviewdev/plugin-sdk/log"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// foundAgain is a plugin that answers each look with work that goes on.
type foundAgain struct{ looks chan struct{} }

func (s foundAgain) LookAtRun(context.Context, runs.File) (resourcev2.RunAnswer, error) {
	s.looks <- struct{}{}
	return resourcev2.RunAnswer{Report: new(resourcev2.Going(resourcev2.Handle{}, resourcev2.RunStatus{AgainMS: 3_600_000}))}, nil
}
func (foundAgain) RunNow(context.Context, runs.File, RunAccount) runs.Now { return runs.Now{Up: true} }
func (foundAgain) FindNamed(context.Context, runs.File) (*resourcev2.ResourceReference, error) {
	return nil, nil
}
func (foundAgain) RunWrote(runs.File) {}

// quietHost logs nothing.
type quietHost struct{ Host }

func (quietHost) Log(context.Context, logging.Level, string, ...logging.Field) {}

// followsOne is a hub that follows one run that goes on.
func followsOne(t *testing.T, source RunSource, rows RunRows) (*Hub, *runs.Store, runs.File) {
	t.Helper()
	files, err := runs.Open(appstate.NewTestService(t).RootDir())
	require.NoError(t, err)
	hub := New(quietHost{}, func(string, ActionSnapshot) {})
	hub.SetRunSource(source)
	t.Cleanup(hub.FollowRuns(files, rows, nil))
	var f runs.File
	f.Format, f.RunID, f.Press, f.Asked, f.Plugin, f.By, f.Lane, f.Open = 1, resourcev2.NewRunID(), "press-aaaaaaaaaaaaaaaaaaaaaaaa", "asked", "alpha", runs.ByPerson, runs.LaneWrite, true
	f.Began, f.Effect = time.Now().UnixMilli(), string(resourcev2.EffectUnknown)
	f.Head = resourcev2.WriteHead{Route: resourcev2.AccessRoute{Connection: "one"}, RunID: f.RunID, Verb: resourcev2.VerbCreate, Target: resourcev2.TypeActionTarget{Provider: "alpha", Type: "widget"}, Name: "db-1"}
	require.NoError(t, files.Begin(f))
	return hub, files, f
}

// The host has decided to look, and has not begun, when the person presses "Stop checking": nothing may find the run again.
func TestALookThatWasDecidedBeforeStopCheckingDoesNotCount(t *testing.T) {
	source := foundAgain{looks: make(chan struct{}, 8)}
	hub, files, f := followsOne(t, source, nil)
	decided := files.Runs("")
	hub.stopFollowing(f, runs.EndedByPerson)
	hub.startLooks(decided)
	hub.follow.looks.Wait()
	require.Empty(t, source.looks, "no look follows by itself")
	after, _ := files.Run(f.RunID)
	require.False(t, after.Open)
	require.Equal(t, runs.EndedByPerson, after.EndedBy)
	// A person can still ask.
	hub.lookNow(t.Context(), after)
	after, _ = files.Run(f.RunID)
	require.True(t, after.Open)
}

// held answers a look when it is let go.
type held struct {
	foundAgain
	let chan struct{}
}

func (s held) LookAtRun(ctx context.Context, f runs.File) (resourcev2.RunAnswer, error) {
	answer, err := s.foundAgain.LookAtRun(ctx, f)
	<-s.let
	return answer, err
}

func looked(t *testing.T, looks <-chan struct{}, why string) {
	t.Helper()
	select {
	case <-looks:
	case <-time.After(5 * time.Second):
		t.Fatal("no look: " + why)
	}
}

// A tick that read the runs before the newest one began must not take the timer of that one away.
func TestARunThatBeginsBesideOtherTicksKeepsItsTimer(t *testing.T) {
	hub, files, old := followsOne(t, foundAgain{looks: make(chan struct{}, 8)}, nil)
	w := &hub.follow
	for i := range 40 {
		begun := old
		begun.RunID, begun.Press = resourcev2.NewRunID(), fmt.Sprintf("press-%024d", i)
		begun.Head.RunID = begun.RunID
		w.mu.Lock()
		w.watchOf(old.RunID).stopped = true
		w.watchOf(begun.RunID).due = w.clock.Now().Add(time.Hour)
		w.mu.Unlock()
		hub.tick() // No run is due now, so there is no timer.
		old = begun
		over := make(chan struct{})
		var ticks sync.WaitGroup
		for range 8 {
			ticks.Go(func() {
				for {
					select {
					case <-over:
						return
					default:
						hub.tick()
					}
				}
			})
		}
		require.NoError(t, files.Begin(begun))
		close(over)
		hub.tick()
		ticks.Wait()
		w.mu.Lock()
		planned := w.timer != nil
		w.mu.Unlock()
		require.True(t, planned)
	}
}

func TestAWakeDuringALookIsNotLost(t *testing.T) {
	source := held{foundAgain{looks: make(chan struct{}, 8)}, make(chan struct{})}
	hub, _, _ := followsOne(t, source, nil)
	hub.tick()
	looked(t, source.looks, "the first")
	hub.RunsAwake()
	close(source.let)
	looked(t, source.looks, "the plugin said to wait an hour, and the computer woke since")
}

// The page that asked is gone before the answer, which opens the run again.
func TestALookThatNobodyWaitsForIsFollowedByTheNext(t *testing.T) {
	source := held{foundAgain{looks: make(chan struct{}, 8)}, make(chan struct{})}
	hub, files, f := followsOne(t, source, nil)
	hub.stopFollowing(f, runs.EndedByPerson)
	f, _ = files.Run(f.RunID)
	gone, leave := context.WithCancel(t.Context())
	leave()
	hub.lookNow(gone, f)
	looked(t, source.looks, "the one that was asked for")
	close(source.let)
	looked(t, source.looks, "the one that follows")
}

func TestAStopAfterACheckVoidsItAlsoBeforeItBegins(t *testing.T) {
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(1)) // So that the check has not begun when the stop comes.
	gone, leave := context.WithCancel(t.Context())
	leave()
	for range 20 {
		hub, files, f := followsOne(t, foundAgain{looks: make(chan struct{}, 8)}, nil)
		hub.lookNow(gone, f)
		hub.stopFollowing(f, runs.EndedByPerson)
		hub.follow.looks.Wait()
		after, _ := files.Run(f.RunID)
		require.False(t, after.Open)
	}
}

// failingRows takes no row until it is mended.
type failingRows struct {
	mu     sync.Mutex
	broken bool
	last   hostactivity.RunRow
}

func (r *failingRows) PutRun(row hostactivity.RunRow) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.broken {
		return errors.New("disk full")
	}
	r.last = row
	return nil
}

// onceClock is a clock whose timers go off by hand.
type onceClock struct {
	wallClock

	mu     sync.Mutex
	timers []func()
}

func (c *onceClock) AfterFunc(_ time.Duration, f func()) func() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.timers = append(c.timers, f)
	return func() bool { return true }
}

func (c *onceClock) all() {
	c.mu.Lock()
	timers := c.timers
	c.timers = nil
	c.mu.Unlock()
	for _, f := range timers {
		f()
	}
}

func TestARowThatCouldNotBeWrittenIsWrittenLater(t *testing.T) {
	rows := &failingRows{}
	hub, _, f := followsOne(t, foundAgain{looks: make(chan struct{}, 8)}, rows)
	hub.follow.looks.Wait()
	clock := &onceClock{}
	hub.SetRunClock(clock)
	rows.mu.Lock()
	rows.broken = true
	rows.mu.Unlock()
	hub.stopFollowing(f, runs.EndedByPerson)
	clock.all()
	rows.mu.Lock()
	require.Equal(t, hostactivity.RunGoesOn, rows.last.State)
	rows.broken = false
	rows.mu.Unlock()
	clock.all()
	require.Equal(t, hostactivity.RunUnknown, rows.last.State, "nothing more happens to the run")
	require.Empty(t, hub.follow.owed)

	// One that is forgotten while its row waits leaves nothing.
	rows.mu.Lock()
	rows.broken = true
	rows.mu.Unlock()
	hub.follow.mu.Lock()
	hub.follow.shown = nil
	hub.follow.mu.Unlock()
	hub.putRow(f.RunID, false)
	require.Len(t, hub.follow.owed, 1)
	hub.follow.forget(f.RunID)
	require.Empty(t, hub.follow.owed)
	clock.all()
	require.Empty(t, hub.follow.owed)
}

// The connection is removed between the decision to look and the look: the plugin is not asked for it any more.
func TestALookThatWasDecidedBeforeTheRemovalIsNotMade(t *testing.T) {
	source := foundAgain{looks: make(chan struct{}, 8)}
	hub, files, f := followsOne(t, source, nil)
	w := &hub.follow
	w.mu.Lock()
	decided := w.decideLocked(w.watchOf(f.RunID))
	w.mu.Unlock()
	require.NoError(t, hub.RunsRemoved("alpha", "one")())
	hub.look(f, decided)
	decided.over()
	require.Empty(t, source.looks)
	after, _ := files.Run(f.RunID)
	require.Equal(t, runs.EndedByRemoved, after.EndedBy)
}
