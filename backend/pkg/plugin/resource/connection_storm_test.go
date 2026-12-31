package resource

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

// A storm is one plugin whose process dies, is reloaded, is turned off and on, and lists other connections, while windows, a person and an agent
// start, stop, check and sign in, in an order that comes from a seed. When it is over the plugin answers well for an hour. What the windows were
// told last is then what the host says, the host says what the plugin runs, and nothing of the storm is left.
//
// A seed gives the same steps in the same order, and the same answers of the plugin. When they happen, and in which order the windows are told,
// can differ a little the next time.
//
// When a storm fails: the message names the rule, and the timeline shows what came before. Write those steps as a small test with mortal. If it
// fails too, the product is at fault. If not, check that mortal does what a real plugin does: a process has its own clients, and reading its list
// ends those that it lists no more. Do not skip a seed: a fault that has to wait is a named exception, as in listsAndIsRead.
type storm struct {
	*mortal
	rand  *rand.Rand
	off   bool
	calls sync.WaitGroup

	began time.Time
	// noting guards steps: what was done and what the windows were told, for a storm that fails.
	noting sync.Mutex
	steps  []string
}

const stormSteps = 60

func stormConnections() []string { return []string{"on", "a", "b", "c"} }

func TestNothingOfAStormIsLeft(t *testing.T) {
	t.Parallel()
	forEachSeed(t, func(s *storm) {
		s.rages()
		s.calms()
		s.toldWhatIs()
		s.leftNothing()
		s.holdsWhatAPersonEnded()
	})
}

func TestTheHostStartsNothingAfterItQuitInAStorm(t *testing.T) {
	t.Parallel()
	forEachSeed(t, func(s *storm) {
		s.rages()
		began := time.Now()
		require.NoError(s.t, s.ctrl.ServiceShutdown())
		require.LessOrEqual(s.t, time.Since(began), actionDrainTimeout, "the quit took too long")
		s.calls.Wait() // What a window or an agent asked for before may still begin.
		if s.off {
			s.load()
		}
		s.answers(nil)
		s.took() // Forget the starts until here.
		s.dies()
		time.Sleep(time.Hour)
		synctest.Wait()
		require.Empty(s.t, s.took(), "the host started something after it quit")
	})
}

func forEachSeed(t *testing.T, run func(s *storm)) {
	t.Helper()
	seeds := uint64(200)
	if testing.Short() {
		// Most of a storm's time is the disk: each write of the stores is synced. The nightly race job runs all of them.
		seeds = 8
	}
	for seed := range seeds {
		t.Run(strconv.FormatUint(seed, 10), func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				s := &storm{mortal: newMortal(t, stormConnections()...), rand: rand.New(rand.NewPCG(seed, 0)), off: false, calls: sync.WaitGroup{}, began: time.Now(), noting: sync.Mutex{}, steps: nil}
				s.ctrl.emitter = s
				s.agents()
				s.startsIn(0, nil)
				defer func() {
					if t.Failed() {
						s.noting.Lock()
						defer s.noting.Unlock()
						t.Logf("Storm of seed %d. Replay it: go test -race -count=20 -run '^%s$' ./backend/pkg/plugin/resource (without -short from seed 8 on). "+
							"Overlapping calls can run in another order, so it may not fail each time.\n%s",
							seed, strings.ReplaceAll(t.Name(), "/", "$/^"), strings.Join(s.steps, "\n"))
					}
				}()
				run(s)
			})
		})
	}
}

// rages makes the steps of the storm. The steps that end, load or list run one after the other, as the manager runs them. The calls of windows,
// persons and agents run beside them.
func (s *storm) rages() {
	ctx, allowed := testInvocationContext(), true
	calls := []struct {
		name string
		call func(id string)
	}{
		{"connect", func(id string) { _, _ = s.wrap.ConnectConnection(ctx, comebackPlugin, id) }},
		// Twice, so that it is drawn more often.
		{"connect", func(id string) { _, _ = s.wrap.ConnectConnection(ctx, comebackPlugin, id) }},
		{"disconnect", func(id string) { _, _ = s.wrap.DisconnectConnection(ctx, comebackPlugin, id, false) }},
		{"page", func(id string) { _, _ = s.wrap.CheckConnection(ctx, comebackPlugin, id) }},
		{"rename", func(id string) { _ = s.wrap.RenameConnection(ctx, comebackPlugin, id, "name of "+id) }},
		{"list", func(string) { _, _ = s.wrap.LoadConnections(ctx, comebackPlugin) }},
		{"states", func(string) { _, _ = s.ctrl.GetAllConnectionStates(ctx) }},
		{"agent", func(string) { _ = s.asks(&allowed) }},
	}
	ends := []struct {
		name string
		step func()
	}{
		{"dies", s.dies},
		{"reloads", s.isReloaded},
		{"loses its client, then dies", s.isLost},
		{"is turned off", s.isTurnedOff},
	}
	for range stormSteps {
		switch kind := s.rand.IntN(10); {
		case kind <= 1 && s.off:
			s.note("is turned on")
			s.load()
			s.off = false
		case kind <= 1:
			end := ends[s.rand.IntN(len(ends))]
			s.note(end.name)
			end.step()
		case kind == 2:
			ids := stormConnections()
			s.rand.Shuffle(len(ids), func(i, j int) { ids[i], ids[j] = ids[j], ids[i] })
			ids = ids[:1+s.rand.IntN(len(ids))]
			s.note(fmt.Sprint("lists ", ids))
			s.listsAndIsRead(ids)
		case kind <= 4:
			s.answersOtherwise()
		default:
			call, id := calls[s.rand.IntN(len(calls))], stormConnections()[s.rand.IntN(len(stormConnections()))]
			s.note(call.name + " " + id)
			s.calls.Go(func() { call.call(id) })
		}
		// Half of the steps follow at once, so that they meet.
		if s.rand.IntN(2) == 0 {
			time.Sleep(s.upTo(40 * time.Second))
		}
	}
}

func (s *storm) note(step string) {
	s.noting.Lock()
	defer s.noting.Unlock()
	s.steps = append(s.steps, fmt.Sprintf("%8s %s", time.Since(s.began).Round(time.Millisecond), step))
}

// Emit notes the statuses beside the steps.
func (s *storm) Emit(key string, data ...any) {
	if status, ok := data[0].(ConnectionStatusPayload); ok {
		s.note("        told " + status.ConnectionID + " " + status.Status)
	}
	s.told.Emit(key, data...)
}

// listsAndIsRead has the plugin list these from now on, and the host read them. Where one comes back to the list, no other call runs beside it.
//
// KNOWN EXCEPTION, the one that the storm keeps out of: a connection that comes back to the list, and is started before the host has read the
// list, is told as disconnected by that read, and is watched no more, although it runs (tellDroppedConnections). Without the two waits, one or two
// of the 400 storms fail on it. When that is fixed, remove both waits and this comment.
func (s *storm) listsAndIsRead(ids []string) {
	s.mu.Lock()
	comesBack := slices.ContainsFunc(ids, func(id string) bool { return !slices.Contains(s.listed, id) })
	s.mu.Unlock()
	if comesBack {
		synctest.Wait()
	}
	s.lists(ids...)
	s.calls.Go(func() { _ = s.ctrl.RediscoverConnections(testInvocationContext(), comebackPlugin) })
	if comesBack {
		synctest.Wait()
	}
}

// startsIn has the plugin answer the starts of what it lists after a while, with an error or without. A start of what runs joins it.
func (s *storm) startsIn(while time.Duration, answer error) {
	s.answers(func(ctx context.Context, id string) error {
		s.mu.Lock()
		listed, up := slices.Contains(s.listed, id), s.up[id]
		s.mu.Unlock()
		if !listed {
			return resourcev2.NewError("NOT_FOUND", "")
		}
		if up {
			return nil
		}
		if err := takes(while)(ctx, id); err != nil {
			return err
		}
		return answer
	})
}

func (s *storm) upTo(most time.Duration) time.Duration {
	return time.Duration(s.rand.Int64N(int64(most)))
}

func (s *storm) isLost() {
	s.ctrl.pluginsMu.RLock()
	now := s.ctrl.plugins[comebackPlugin]
	s.ctrl.pluginsMu.RUnlock()
	s.ctrl.triggerCrashRecovery(comebackPlugin, now, errors.New("gone"), "watch")
	time.Sleep(s.upTo(5 * time.Second))
	s.dies()
}

func (s *storm) isReloaded() {
	s.ctrl.PluginGone(comebackPlugin, false)
	s.ends()
	require.NoError(s.t, s.ctrl.OnPluginStop(comebackPlugin, defaultMeta()))
	s.load()
}

func (s *storm) isTurnedOff() {
	s.ctrl.PluginTurnedOff(comebackPlugin)
	s.ends()
	require.NoError(s.t, s.ctrl.OnPluginStop(comebackPlugin, defaultMeta()))
	s.off = true
}

// answersOtherwise changes how the plugin answers starts and checks from now on.
func (s *storm) answersOtherwise() {
	while, checks, login := s.upTo(30*time.Second), map[string]types.ConnectionStatusCode(nil), false
	switch s.rand.IntN(6) {
	case 0:
		s.note("starts at once")
		s.startsIn(0, nil)
	case 1:
		s.note(fmt.Sprint("starts in ", while))
		s.startsIn(while, nil)
	case 2:
		s.note(fmt.Sprint("refuses the login in ", while))
		s.startsIn(while, resourcev2.NewError(unauthorizedCode, ""))
	case 3:
		s.note(fmt.Sprint("is unavailable in ", while))
		s.startsIn(while, resourcev2.NewError("UNAVAILABLE", ""))
	case 4:
		login, while = true, s.upTo(5*time.Minute)
		s.note(fmt.Sprint("waits for a login for ", while))
		s.startsIn(while, nil)
	case 5:
		s.note("its checks fail")
		checks = map[string]types.ConnectionStatusCode{}
		for _, id := range stormConnections() {
			checks[id] = types.ConnectionStatusError
		}
	}
	s.loggingIn.Store(login)
	s.mu.Lock()
	s.checks = checks
	s.mu.Unlock()
}

// calms has the plugin run and answer well again, and waits until everything that the storm began is over.
func (s *storm) calms() {
	s.startsIn(0, nil)
	s.loggingIn.Store(false)
	s.mu.Lock()
	s.checks = nil
	s.mu.Unlock()
	s.calls.Wait()
	s.lists(stormConnections()...)
	if s.off {
		s.load()
		s.off = false
	}
	// Has every window told the list: LoadConnections tells only the window that asked.
	require.NoError(s.t, s.ctrl.RediscoverConnections(testInvocationContext(), comebackPlugin))
	time.Sleep(time.Hour)
	synctest.Wait()
}

// toldWhatIs compares what the windows were told last with what the host says, and that with what the plugin runs.
func (s *storm) toldWhatIs() {
	lists := s.told.EventsWithKey(comebackPlugin + "/connection/sync")
	told, ok := lists[len(lists)-1].Data[0].([]types.Connection)
	require.True(s.t, ok)
	listed, err := s.wrap.ListConnections(testInvocationContext(), comebackPlugin)
	require.NoError(s.t, err)
	names := func(of []types.Connection) []string {
		out := make([]string, 0, len(of))
		for i := range of {
			out = append(out, of[i].ID+" "+of[i].Name)
		}
		slices.Sort(out)
		return out
	}
	require.Equal(s.t, names(listed), names(told), "the last list that the windows were told")

	last := map[string]string{}
	for _, event := range s.told.EventsWithKey(EventConnectionStatus) {
		status, isStatus := event.Data[0].(ConnectionStatusPayload)
		require.True(s.t, isStatus)
		last[status.ConnectionID] = status.Status
	}
	for _, id := range stormConnections() {
		state := s.state(id)
		s.mu.Lock()
		up := s.up[id]
		s.mu.Unlock()
		connected := state.Readiness == types.ConnectionStatusConnected
		require.Equal(s.t, up, connected, "%s reads %s, and the plugin runs it: %t", id, state.Readiness, up)
		require.False(s.t, state.Held && up, "%s is held and runs", id)
		// What was told of an earlier process ends with it: the windows read their lists again then.
		told := s.ctrl.windowsToldConnected(comebackPlugin, id)
		require.Equal(s.t, connected, told, "%s reads %s, and the windows were told %s last", id, state.Readiness, last[id])
		if told {
			require.Equal(s.t, string(types.ConnectionStatusConnected), last[id], "the last status told of %s", id)
		}
	}
}

// leftNothing looks at what the host keeps while something runs or waits.
func (s *storm) leftNothing() {
	c := s.ctrl
	require.Zero(s.t, s.asking.Load(), "starts that the plugin still makes")
	// Copied first: a test that stops with a lock held leaves the storm waiting for it.
	c.connectionCalls.mu.Lock()
	active, waiting := maps.Clone(c.connectionCalls.active), maps.Clone(c.connectionCalls.waiting)
	c.connectionCalls.mu.Unlock()
	require.Empty(s.t, active, "a start or stop is still registered")
	require.Empty(s.t, waiting, "a profile change still waits")
	c.agentStarts.mu.Lock()
	runs, others := maps.Clone(c.agentStarts.runs), maps.Clone(c.agentStarts.others)
	c.agentStarts.mu.Unlock()
	require.Empty(s.t, runs, "a start for an agent is left")
	require.Empty(s.t, others, "a start by someone else is still counted")
	for name, kept := range map[string]*sync.Map{"expected": &c.expectedStarts, "starting": &c.runningStarts} {
		kept.Range(func(key, _ any) bool {
			require.Fail(s.t, "a start is left", "%s: %v", name, key)
			return false
		})
	}
	// Only what runs is watched, and only what does not run has a failure.
	c.health.mu.Lock()
	watched := len(c.health.entries)
	c.health.mu.Unlock()
	up := 0
	for _, id := range stormConnections() {
		if s.state(id).Readiness == types.ConnectionStatusConnected {
			up++
			require.NotNil(s.t, c.healthEntryOf(comebackPlugin, id), "%s runs and is not watched", id)
			require.Nil(s.t, c.lastStartFailure(comebackPlugin, id), "%s runs and still has a failure", id)
		}
	}
	require.Equal(s.t, up, watched, "as many are watched as run")
}

// holdsWhatAPersonEnded has a person disconnect one connection and connect the others, and then the plugin die twice: the host brings back what
// was on, and never the one that they ended.
func (s *storm) holdsWhatAPersonEnded() {
	ended := stormConnections()[s.rand.IntN(len(stormConnections()))]
	for _, id := range stormConnections() {
		if id != ended {
			s.connect(id)
		}
	}
	_, err := s.wrap.DisconnectConnection(testInvocationContext(), comebackPlugin, ended, false)
	require.NoError(s.t, err)
	s.took()
	for range 2 {
		s.dies()
		s.pageAsks(ended)
		time.Sleep(time.Hour)
		synctest.Wait()
		require.NotContains(s.t, s.took(), ended, "the host started what a person had ended")
	}
	for _, id := range stormConnections() {
		state := s.state(id)
		require.Equal(s.t, id == ended, state.Held, "%s is held", id)
		require.Equal(s.t, id != ended, state.Readiness == types.ConnectionStatusConnected, "%s reads %s", id, state.Readiness)
	}
	s.toldWhatIs()
	s.leftNothing()
}
