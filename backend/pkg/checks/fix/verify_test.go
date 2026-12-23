package fix_test

import (
	"context"
	"encoding/json"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/checks/fix"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
)

// timers counts the timers that are asked of the clock.
type timers struct {
	checks.Clock
	armed atomic.Int32
}

func (c *timers) After(delay time.Duration) <-chan time.Time {
	c.armed.Add(1)
	return c.Clock.After(delay)
}

// guarded lets a test change what the rig judges while the coordinator judges it.
type guarded struct {
	*rig
	mu sync.Mutex
}

func (g *guarded) set(change func(*rig)) {
	g.mu.Lock()
	defer g.mu.Unlock()
	change(g.rig)
}

type verified struct {
	*guarded
	c         *fix.Coordinator
	clock     *timers
	published *atomic.Int32
}

func ended(kind sdkaction.EventType) actions.ActionSnapshot {
	return actions.ActionSnapshot{Terminal: true, Event: actions.ActionEventDTO{Type: kind}}
}

// running is a coordinator with one approved run of the fix.
func running(t *testing.T, prepare ...func(*rig)) verified {
	t.Helper()
	g := &guarded{rig: newRig(t)}
	for _, change := range prepare {
		change(g.rig)
	}
	clock, published := &timers{Clock: checks.SystemClock()}, new(atomic.Int32)
	c := fix.New(&judging{g}, g.rig, fix.Options{Clock: clock, Published: func() { published.Add(1) }})
	t.Cleanup(c.Close)
	answer, err := c.Offers(window(t), finding)
	require.NoError(t, err)
	_, err = c.ApplyFix(window(t), finding, "resume", answer.Offers[0].Hash)
	require.NoError(t, err)
	require.NoError(t, g.runs[0].Fence(t.Context()))
	synctest.Wait()
	return verified{guarded: g, c: c, clock: clock, published: published}
}

type judging struct{ g *guarded }

func (j *judging) Judge(context.Context, string, string, string) (checks.Judgement, error) {
	j.g.mu.Lock()
	defer j.g.mu.Unlock()
	return j.g.judged, nil
}

func (v verified) end(kind sdkaction.EventType) {
	v.observer(ended(kind))
	synctest.Wait()
}

// judges as the check would after the change, and says the finding changed.
func (v verified) now(change func(*rig)) {
	v.set(change)
	v.c.Changed(finding.Plugin, finding.Connection, finding.ID)
	synctest.Wait()
}

func (v verified) state(t *testing.T) fix.State {
	t.Helper()
	runs, err := v.c.Runs(window(t), finding)
	require.NoError(t, err)
	require.Len(t, runs, 1)
	assert.Equal(t, "record-1", runs[0].Record)
	assert.Equal(t, "resume", runs[0].FixID)
	return runs[0].State
}

func deadline() {
	time.Sleep(5 * time.Minute)
	synctest.Wait()
}

func clearedOnAChangedObject(r *rig) { r.judged.State, r.judged.Version = checks.JudgeClear, 4 }

func TestARunIsVerifiedAfterItEnds(t *testing.T) {
	for name, tc := range map[string]struct {
		ended  sdkaction.EventType
		change func(*rig)
		now    fix.State
		later  fix.State
	}{
		"cleared":             {sdkaction.EventComplete, clearedOnAChangedObject, fix.StateCleared, fix.StateCleared},
		"a new body":          {sdkaction.EventComplete, func(r *rig) { r.judged.State, r.judged.BodyRevision = checks.JudgeClear, "2" }, fix.StateCleared, fix.StateCleared},
		"unknown outcome":     {sdkaction.EventUnknown, clearedOnAChangedObject, fix.StateCleared, fix.StateCleared},
		"failed":              {sdkaction.EventError, clearedOnAChangedObject, fix.StateRunFailed, fix.StateRunFailed},
		"cancelled":           {sdkaction.EventCancelled, clearedOnAChangedObject, fix.StateRunFailed, fix.StateRunFailed},
		"still fires":         {sdkaction.EventComplete, nil, fix.StateVerifying, fix.StateNotCleared},
		"clear and unchanged": {sdkaction.EventComplete, func(r *rig) { r.judged.State = checks.JudgeClear }, fix.StateVerifying, fix.StateUnproven},
		"a clock check":       {sdkaction.EventComplete, func(r *rig) { r.judged.State, r.judged.Clocked = checks.JudgeClear, true }, fix.StateCleared, fix.StateCleared},
		"another param": {sdkaction.EventComplete, func(r *rig) {
			clearedOnAChangedObject(r)
			r.judged.Params = map[string]json.RawMessage{"after": json.RawMessage(`50`)}
		}, fix.StateVerifying, fix.StateUnproven},
		"another check version": {sdkaction.EventComplete, func(r *rig) {
			clearedOnAChangedObject(r)
			r.judged.CheckVersion = "2.0.0"
		}, fix.StateVerifying, fix.StateUnproven},
		"data older than the run": {sdkaction.EventComplete, func(r *rig) {
			clearedOnAChangedObject(r)
			r.judged.DataFrom = time.Now().Add(-time.Hour)
		}, fix.StateVerifying, fix.StateUnproven},
		"gone": {sdkaction.EventComplete, func(r *rig) { r.judged.State = checks.JudgeGone }, fix.StateGone, fix.StateGone},
		"replaced": {sdkaction.EventComplete, func(r *rig) {
			other := "uid-2"
			r.judged.Reference.Incarnation = &other
		}, fix.StateGone, fix.StateGone},
		"unproven": {sdkaction.EventComplete, func(r *rig) { r.judged.State = checks.JudgeUnproven }, fix.StateVerifying, fix.StateUnproven},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				v := running(t)
				require.Equal(t, fix.StateRunning, v.state(t))
				if tc.change != nil {
					v.set(tc.change)
				}

				v.end(tc.ended)

				require.Equal(t, tc.now, v.state(t))
				deadline()
				require.Equal(t, tc.later, v.state(t))
				assert.Positive(t, v.published.Load())
				// A decided run is not judged again.
				v.now(func(r *rig) { r.judged.State = checks.JudgeFires })
				require.Equal(t, tc.later, v.state(t))
			})
		})
	}
}

func TestATransitionDecidesAWaitingRunAndOnlyOneDecisionIsMade(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		v := running(t)
		v.end(sdkaction.EventComplete)
		require.Equal(t, fix.StateVerifying, v.state(t))
		answer, err := v.c.Offers(window(t), finding)
		require.NoError(t, err)
		require.Equal(t, fix.ReasonRunning, answer.Offers[0].Reason)

		v.now(clearedOnAChangedObject)

		require.Equal(t, fix.StateCleared, v.state(t))
		v.now(func(r *rig) { r.judged.State = checks.JudgeFires })
		require.Equal(t, fix.StateCleared, v.state(t))
	})
}

func TestARunThatLosesItsSourceIsUnproven(t *testing.T) {
	for name, lose := range map[string]func(c *fix.Coordinator){
		"retired":     func(c *fix.Coordinator) { c.Retired(finding.Plugin, finding.Connection) },
		"quarantined": func(c *fix.Coordinator) { c.Quarantined(finding.Plugin, finding.Connection, "fixture-plugin/stopped") },
	} {
		for _, when := range []string{"running", "verifying"} {
			t.Run(name+" while "+when, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					v := running(t)
					if when == "verifying" {
						v.end(sdkaction.EventComplete)
					}

					lose(v.c)

					// At once, before anything judges.
					require.Equal(t, fix.StateUnproven, v.state(t))
					v.set(clearedOnAChangedObject)
					v.end(sdkaction.EventComplete)
					require.Equal(t, fix.StateUnproven, v.state(t))
				})
			})
		}
	}
}

func TestAnotherConnectionOrCheckLeavesARunAlone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		v := running(t)
		v.end(sdkaction.EventComplete)

		v.c.Retired(finding.Plugin, "two")
		v.c.Quarantined(finding.Plugin, finding.Connection, "fixture-plugin/other")

		require.Equal(t, fix.StateVerifying, v.state(t))
	})
}

func TestARemovedConnectionOrPluginIsForgotten(t *testing.T) {
	for name, connection := range map[string]string{"a connection": finding.Connection, "a plugin": ""} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				v := running(t)

				v.c.Removed(finding.Plugin, connection)
				// An event after it changes nothing.
				v.end(sdkaction.EventComplete)

				runs, err := v.c.Runs(window(t), finding)
				require.NoError(t, err)
				assert.Empty(t, runs)
			})
		})
	}
}

func TestNoTimerIsArmedWhileNothingIsVerified(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		v := running(t)
		require.Zero(t, v.clock.armed.Load())
		v.end(sdkaction.EventComplete)
		require.EqualValues(t, 1, v.clock.armed.Load())
		v.now(clearedOnAChangedObject)
		require.Equal(t, fix.StateCleared, v.state(t))
		armed := v.clock.armed.Load()

		v.c.Changed(finding.Plugin, finding.Connection, finding.ID)
		synctest.Wait()

		require.Equal(t, armed, v.clock.armed.Load())
	})
}

func TestNothingIsAppliedAfterClose(t *testing.T) {
	r := newRig(t)
	c := r.coordinator()
	hash := offer(t, c).Hash

	c.Close()
	_, err := apply(t, c, hash)

	require.Error(t, err)
	assert.Empty(t, r.requests)
}

func TestTheOldestFinishedRunGivesWayAndNeverALiveOne(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		c := r.coordinator()
		// The first stays live, the second is the first to finish.
		require.NoError(t, applyTo(t, c, "one", 0))
		for id := 1; id < 256; id++ {
			require.NoError(t, applyTo(t, c, "one", id))
			r.observer(ended(sdkaction.EventError))
			time.Sleep(time.Second)
		}

		require.NoError(t, applyTo(t, c, "one", 256))

		kept := func(id int) int {
			f := finding
			f.ID = "finding-" + strconv.Itoa(id)
			runs, err := c.Runs(window(t), f)
			require.NoError(t, err)
			return len(runs)
		}
		assert.Equal(t, 1, kept(0), "a live run")
		assert.Zero(t, kept(1), "the oldest finished")
		assert.Equal(t, 1, kept(2))
		assert.Equal(t, 1, kept(256))
	})
}
