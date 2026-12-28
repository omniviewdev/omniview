package fix_test

import (
	"context"
	"encoding/json"
	"math/rand/v2"
	"strconv"
	"strings"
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
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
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
	// during runs inside a judgement, after what it answers was taken, with no lock of the test held.
	during func(ctx context.Context, finding string) error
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
	// firstObserver is that of the first run.
	firstObserver func(actions.ActionSnapshot)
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
	c := fix.New(&judging{g}, g.rig, fix.Options{Clock: clock, Published: func() { published.Add(1) }, PluginName: func(plugin string) string {
		return map[string]string{"acme": "Acme tools"}[plugin]
	}})
	t.Cleanup(c.Close)
	answer, err := c.Offers(window(t), finding)
	require.NoError(t, err)
	_, err = c.ApplyFix(window(t), finding, "resume", answer.Offers[0].Hash)
	require.NoError(t, err)
	require.NoError(t, g.runs[0].Fence(t.Context()))
	synctest.Wait()
	return verified{guarded: g, c: c, clock: clock, published: published, firstObserver: g.observer}
}

type judging struct{ g *guarded }

func (j *judging) Project(context.Context, string, string, string, []sdkaction.Change) (checks.Projection, error) {
	return checks.Projection{Finding: checks.ProjectedNothing}, nil
}

func (j *judging) Judge(ctx context.Context, _, _, finding string) (checks.Judgement, error) {
	j.g.mu.Lock()
	judged, during := j.g.judged, j.g.during
	j.g.mu.Unlock()
	if during != nil {
		if err := during(ctx, finding); err != nil {
			return checks.Judgement{}, err
		}
	}
	return judged, nil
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
		"a replacement that clears": {sdkaction.EventComplete, func(r *rig) {
			clearedOnAChangedObject(r)
			other := "uid-2"
			r.judged.Reference.Incarnation = &other
		}, fix.StateGone, fix.StateGone},
		"still fires on data older than the run": {sdkaction.EventComplete, func(r *rig) {
			r.judged.DataFrom = time.Now().Add(-time.Hour)
		}, fix.StateVerifying, fix.StateUnproven},
		"data as old as the end of the run": {sdkaction.EventComplete, func(r *rig) {
			clearedOnAChangedObject(r)
			r.judged.DataFrom = time.Now()
		}, fix.StateVerifying, fix.StateUnproven},
		"data just after the end of the run": {sdkaction.EventComplete, func(r *rig) {
			clearedOnAChangedObject(r)
			r.judged.DataFrom = time.Now().Add(time.Nanosecond)
		}, fix.StateCleared, fix.StateCleared},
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

var losses = map[string]func(c *fix.Coordinator){ //nolint:gochecknoglobals // The ways a source is lost.
	"retired":     func(c *fix.Coordinator) { c.Retired(finding.Plugin, finding.Connection) },
	"quarantined": func(c *fix.Coordinator) { c.Quarantined(finding.Plugin, finding.Connection, "fixture-plugin/stopped") },
}

func TestAVerifiedRunThatLosesItsSourceIsUnprovenAtOnce(t *testing.T) {
	for name, lose := range losses {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				v := running(t)
				v.end(sdkaction.EventComplete)

				lose(v.c)

				require.Equal(t, fix.StateUnproven, v.state(t))
				v.now(clearedOnAChangedObject)
				require.Equal(t, fix.StateUnproven, v.state(t))
			})
		})
	}
}

// The write is still under way: nothing may start beside it, and what becomes of it is not proven.
func TestARunningRunThatLosesItsSourceHoldsTheFindingUntilItEnds(t *testing.T) {
	for name, lose := range losses {
		for kind, state := range map[sdkaction.EventType]fix.State{ //nolint:exhaustive // The two ways a run ends here.
			sdkaction.EventComplete: fix.StateUnproven, sdkaction.EventError: fix.StateRunFailed,
		} {
			t.Run(name+", "+string(kind), func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					v := running(t)
					answer, err := v.c.Offers(window(t), finding)
					require.NoError(t, err)

					lose(v.c)

					during, err := v.c.Offers(window(t), finding)
					require.NoError(t, err)
					assert.Equal(t, fix.ReasonRunning, during.Offers[0].Reason)
					_, err = v.c.ApplyFix(window(t), finding, "resume", answer.Offers[0].Hash)
					require.Error(t, err)
					assert.Len(t, v.requests, 1, "one write")
					v.set(clearedOnAChangedObject)
					v.end(kind)
					require.Equal(t, state, v.state(t))
				})
			})
		}
	}
}

func TestARunThatStillAsksIsLeftAloneByAStop(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		c := r.coordinator()
		_, err := apply(t, c, offer(t, c).Hash)
		require.NoError(t, err)

		c.Retired(finding.Plugin, finding.Connection)

		runs, err := c.Runs(window(t), finding)
		require.NoError(t, err)
		require.Len(t, runs, 1)
		assert.Equal(t, fix.StateAsking, runs[0].State)
	})
}

// A question that was declined, that expired or whose window closed leaves nothing.
func TestARunThatEndsWhileItAsksIsForgotten(t *testing.T) {
	for _, kind := range []sdkaction.EventType{sdkaction.EventError, sdkaction.EventCancelled} {
		t.Run(string(kind), func(t *testing.T) {
			r := newRig(t)
			c := r.coordinator()
			hash := offer(t, c).Hash
			_, err := apply(t, c, hash)
			require.NoError(t, err)

			r.observer(ended(kind))

			runs, err := c.Runs(window(t), finding)
			require.NoError(t, err)
			assert.Empty(t, runs)
			assert.Equal(t, hash, offer(t, c).Hash)
		})
	}
}

func TestARunForgottenWhileAskedIsRefused(t *testing.T) {
	r := newRig(t)
	c := r.coordinator()
	_, err := apply(t, c, offer(t, c).Hash)
	require.NoError(t, err)

	c.Removed(finding.Plugin, finding.Connection)

	require.Error(t, r.runs[0].Fence(t.Context()))
}

// held makes the next judgements wait until the test lets them answer.
func (v verified) held() func() {
	gate := make(chan struct{})
	v.mu.Lock()
	defer v.mu.Unlock()
	v.during = func(context.Context, string) error {
		<-gate
		return nil
	}
	return func() {
		close(gate)
		synctest.Wait()
	}
}

func TestWhatDecidesARunWhileItIsJudgedStands(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		v := running(t)
		v.end(sdkaction.EventComplete)
		release := v.held()
		// A clear would be refused by the params that a decided run no longer holds: gone would not.
		v.now(func(r *rig) { r.judged.State = checks.JudgeGone })

		v.c.Retired(finding.Plugin, finding.Connection)
		release()

		require.Equal(t, fix.StateUnproven, v.state(t), "a late answer about a connection that stopped")
	})
}

func TestARunForgottenWhileItIsJudgedStaysForgotten(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		v := running(t)
		v.end(sdkaction.EventComplete)
		release := v.held()
		v.now(clearedOnAChangedObject)

		v.c.Removed(finding.Plugin, finding.Connection)
		release()

		runs, err := v.c.Runs(window(t), finding)
		require.NoError(t, err)
		assert.Empty(t, runs)
	})
}

func TestAJudgementThatWaitsHoldsNoOtherRunForLong(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		v := running(t)
		other := finding
		other.ID = "finding-2"
		answer, err := v.c.Offers(window(t), other)
		require.NoError(t, err)
		_, err = v.c.ApplyFix(window(t), other, "resume", answer.Offers[0].Hash)
		require.NoError(t, err)
		require.NoError(t, v.runs[1].Fence(t.Context()))
		second := v.observer
		v.set(func(*rig) {})
		v.mu.Lock()
		v.during = func(ctx context.Context, id string) error {
			if id != finding.ID {
				return nil
			}
			<-ctx.Done()
			return ctx.Err()
		}
		v.mu.Unlock()
		v.set(clearedOnAChangedObject)
		// The first run is the one whose population cannot be locked.
		first := v.firstObserver
		first(ended(sdkaction.EventComplete))
		second(ended(sdkaction.EventComplete))

		time.Sleep(time.Minute)
		synctest.Wait()

		runs, err := v.c.Runs(window(t), other)
		require.NoError(t, err)
		assert.Equal(t, fix.StateCleared, runs[0].State)
		assert.Equal(t, fix.StateVerifying, v.state(t), "a judgement that ran out of time proves nothing")
	})
}

// A signal check's first clear rests on data read before the run ended, and nothing changes to ask it again.
func TestAClearOnOldDataIsAskedAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		v := running(t)
		v.set(func(r *rig) {
			clearedOnAChangedObject(r)
			r.judged.DataFrom = time.Now().Add(-time.Second)
		})
		v.end(sdkaction.EventComplete)
		require.Equal(t, fix.StateVerifying, v.state(t))
		v.set(func(r *rig) { r.judged.DataFrom = time.Now().Add(30 * time.Second) })

		time.Sleep(90 * time.Second)
		synctest.Wait()

		require.Equal(t, fix.StateCleared, v.state(t))
	})
}

func TestTheOrderOfTransitionsChangesNoOutcome(t *testing.T) {
	for seed := range uint64(32) {
		synctest.Test(t, func(t *testing.T) {
			v := running(t)
			v.set(clearedOnAChangedObject)
			told := func() { v.c.Changed(finding.Plugin, finding.Connection, finding.ID) }
			events := []func(){
				func() { v.observer(ended(sdkaction.EventComplete)) }, told, told, told,
				func() { v.c.Changed(finding.Plugin, finding.Connection, "finding-2") },
				func() { v.c.Retired(finding.Plugin, "two") },
				func() { v.c.Quarantined(finding.Plugin, finding.Connection, "fixture-plugin/other") },
			}
			rand.New(rand.NewPCG(seed, 0)).Shuffle(len(events), func(i, j int) { events[i], events[j] = events[j], events[i] })

			for i, event := range events {
				event()
				if (seed+uint64(i))%2 == 0 {
					synctest.Wait()
				}
			}
			synctest.Wait()

			require.Equal(t, fix.StateCleared, v.state(t), "seed %d", seed)
		})
	}
}

func TestTheRunsOfAllConnectionsAreBounded(t *testing.T) {
	r := newRig(t)
	c := r.coordinator()
	for id := range 256 {
		require.NoError(t, applyTo(t, c, "connection-"+strconv.Itoa(id/32), id))
	}

	err := applyTo(t, c, "another", 256)

	assert.Equal(t, "RESOURCE_LIMIT", resourcev2.ErrorCode(err))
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

func TestTheOldestFinishedRunGivesWayToAnAdmittedOneAlone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		c := r.coordinator()
		approve := func() { require.NoError(t, r.runs[len(r.runs)-1].Fence(t.Context())) }
		// The first stays live. The others finish from the last to the second, so the oldest finished is not the oldest.
		var ends []func(actions.ActionSnapshot)
		for id := range 256 {
			require.NoError(t, applyTo(t, c, "connection-"+strconv.Itoa(id/32), id))
			approve()
			ends = append(ends, r.observer)
		}
		for id := 255; id > 0; id-- {
			ends[id](ended(sdkaction.EventError))
			time.Sleep(time.Second)
		}
		kept := func(id int) int {
			f := finding
			f.Connection, f.ID = "connection-"+strconv.Itoa(id/32), "finding-"+strconv.Itoa(id)
			if id >= 256 {
				f.Connection = "one"
			}
			runs, err := c.Runs(window(t), f)
			require.NoError(t, err)
			return len(runs)
		}

		// A stale offer and a declined question take no run's place.
		f := finding
		_, err := c.ApplyFix(window(t), f, "resume", strings.Repeat("a", 64))
		require.Error(t, err)
		require.NoError(t, applyTo(t, c, "one", 256))
		r.observer(ended(sdkaction.EventCancelled))
		assert.Equal(t, 1, kept(255), "nothing was admitted")

		require.NoError(t, applyTo(t, c, "one", 257))
		approve()

		assert.Equal(t, 1, kept(0), "a live run")
		assert.Zero(t, kept(255), "the oldest finished")
		assert.Equal(t, 1, kept(254))
		assert.Equal(t, 1, kept(257))
	})
}

// A list asks it of every finding: it reads the ledger and judges nothing.
func TestUnderWayNamesTheRunThatIsUnderWayAndNoEndedOne(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		v := running(t)
		state, err := v.c.UnderWay(window(t), finding)
		require.NoError(t, err)
		assert.Equal(t, fix.StateRunning, state)

		v.end(sdkaction.EventError)
		judged := v.judges.Load()
		state, err = v.c.UnderWay(window(t), finding)

		require.NoError(t, err)
		assert.Empty(t, state)
		assert.Equal(t, judged, v.judges.Load())
	})
}
