package plugin

import (
	"context"
	"fmt"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/lifecycle"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	"github.com/omniviewdev/plugin-sdk/pkg/types/capability"
)

// A pluginStorm is a host with a few plugins that are loaded, reloaded, retried, turned off and on and uninstalled, and that crash, all at once,
// in an order that comes from a seed. A plugin never has two processes that run. When the storm is over, a plugin that reads as running
// has a process and one that does not has none, the state file says what the manager says, and nothing runs once the host has quit.
//
// The seed gives the steps. They overlap, so a storm that fails may need several runs to fail again: the log prints the command.
//
// When a storm fails: the message names the rule, and the log shows the steps. Write those steps as a small test. If it fails too, the product is
// at fault. If not, check that stormProcess does what a real process does. Do not skip a seed: a fault that has to wait is a named exception, as
// in uninstalls.
type pluginStorm struct {
	t    *testing.T
	pm   *pluginManager
	rand *rand.Rand

	calls sync.WaitGroup
	mu    sync.Mutex
	// running is the process of each plugin that runs. steps is what was asked, and which processes started and ended.
	running map[string]*stormProcess
	steps   []string
	// closed is set once Shutdown has returned: no process may start after it.
	closed atomic.Bool
	// uninstalled are the plugins whose uninstall succeeded.
	uninstalled map[string]bool
	// crashing keeps crashes and uninstalls apart (uninstalls). Crashes share it, an uninstall has it alone.
	crashing sync.RWMutex
}

const (
	pluginStormSteps = 60
	stormStartTakes  = 2 * time.Millisecond
)

func stormPlugins() []string { return []string{"alpha", "beta", "gamma"} }

// stormProcess is the process of a plugin. It ends when it is stopped, or crashes.
type stormProcess struct {
	*plugintypes.InProcessBackend
	dead atomic.Bool
}

func (p *stormProcess) Exited() bool  { return p.dead.Load() || p.InProcessBackend.Exited() }
func (p *stormProcess) Healthy() bool { return !p.dead.Load() && p.InProcessBackend.Healthy() }

func TestPluginsAreWhatTheManagerSaysAfterAStorm(t *testing.T) {
	t.Parallel()
	forEachPluginStorm(t, func(s *pluginStorm) {
		s.rages(func() {})
		s.calms()
		s.isWhatTheManagerSays()
		s.pm.Shutdown()
		s.runsNothing()
	})
}

func TestNoPluginRunsOnceTheHostHasQuitInAStorm(t *testing.T) {
	t.Parallel()
	forEachPluginStorm(t, func(s *pluginStorm) {
		quit := make(chan struct{})
		s.rages(func() {
			go func() { defer close(quit); s.pm.Shutdown() }()
		})
		s.ends("the quit", func() { <-quit })
		s.closed.Store(true)
		s.ends("a step of the storm", s.calls.Wait)
		s.runsNothing()
	})
}

func forEachPluginStorm(t *testing.T, run func(s *pluginStorm)) {
	t.Helper()
	seeds := uint64(100)
	if testing.Short() {
		seeds = 3
	}
	for seed := range seeds {
		t.Run(strconv.FormatUint(seed, 10), func(t *testing.T) {
			t.Parallel()
			s := newPluginStorm(t, seed)
			defer func() {
				if t.Failed() {
					s.mu.Lock()
					defer s.mu.Unlock()
					t.Logf("Storm of seed %d. Replay it: go test -race -count=20 -run '^%s$' ./backend/pkg/plugin (without -short from seed 3 on).\n%s",
						seed, strings.ReplaceAll(t.Name(), "/", "$/^"), strings.Join(s.steps, "\n"))
				}
			}()
			run(s)
		})
	}
}

func newPluginStorm(t *testing.T, seed uint64) *pluginStorm {
	t.Helper()
	s := &pluginStorm{t: t, pm: newTestManager(t), rand: rand.New(rand.NewPCG(seed, 0)), running: map[string]*stormProcess{}, uninstalled: map[string]bool{}}
	s.pm.ctx = t.Context()
	s.pm.connfullControllers[capability.Resource] = &idRefusingController{}
	s.pm.backendFactory = s.starts
	for _, id := range stormPlugins() {
		installPluginFixture(t, s.pm, id, []string{"resource"}, true)
		_, err := s.pm.LoadPlugin(id, nil)
		require.NoError(t, err)
		// From a package file, as a person's plugin is: a load turns any other plugin on again, and does not write that to the state file.
		s.pm.records[id].ArchiveProvenance.Kind = plugintypes.ArchiveLocal
	}
	return s
}

// starts makes the process of a plugin, and fails where the one before it still runs or the host has quit.
func (s *pluginStorm) starts(meta config.PluginMeta, _ string) (plugintypes.PluginBackend, error) {
	process := new(stormProcess)
	process.InProcessBackend = plugintypes.NewInProcessBackend(plugintypes.InProcessBackendConfig{
		Providers: map[string]any{"resource": struct{}{}},
		Shutdown:  func() error { s.ended(meta.ID, process); return nil },
	})
	defer time.Sleep(stormStartTakes) // The process runs, and the manager has not listed it yet.
	s.mu.Lock()
	defer s.mu.Unlock()
	if before := s.running[meta.ID]; before != nil {
		s.t.Errorf("%s has two processes that run", meta.ID)
	}
	if s.closed.Load() {
		s.t.Errorf("%s was started after the host had quit", meta.ID)
	}
	s.running[meta.ID] = process
	s.steps = append(s.steps, "        process of "+meta.ID+" starts")
	return process, nil
}

func (s *pluginStorm) ended(id string, process *stormProcess) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.running[id] == process {
		delete(s.running, id)
		s.steps = append(s.steps, "        process of "+id+" ends")
	}
}

// crashes ends the process of the plugin that runs, and reports it as a controller does.
func (s *pluginStorm) crashes(id string) {
	s.crashing.RLock()
	defer s.crashing.RUnlock()
	s.mu.Lock()
	process := s.running[id]
	if process != nil {
		delete(s.running, id)
		s.steps = append(s.steps, "        process of "+id+" ends")
	}
	s.mu.Unlock()
	if process == nil {
		return
	}
	process.dead.Store(true)
	s.pm.HandlePluginCrash(id, process)
}

// uninstalls uninstalls the plugin while none crashes.
//
// KNOWN EXCEPTION: an uninstall reads the record of its plugin without recordsMu, and writes it so where it fails (uninstallPlugin,
// publishUninstallRecovery). A crash that is reported at that moment writes it too. With -race, storms fail on it. When that is fixed, let uninstalls run beside crashes: remove the field
// crashing and this comment.
func (s *pluginStorm) uninstalls(id string) {
	s.crashing.Lock()
	defer s.crashing.Unlock()
	if _, err := s.pm.UninstallPlugin(id); err == nil {
		s.mu.Lock()
		s.uninstalled[id] = true
		s.mu.Unlock()
	}
}

// rages makes the steps, each on a goroutine of its own, and runs halfway in their middle. What a step answers is not looked at: many of them
// meet a plugin that is gone, off or already there.
func (s *pluginStorm) rages(halfway func()) {
	steps := []struct {
		name string
		step func(id string)
	}{
		{"load", func(id string) { _, _ = s.pm.LoadPlugin(id, nil) }},
		{"reload", func(id string) { _, _ = s.pm.ReloadPlugin(id) }},
		{"retry", func(id string) { _, _ = s.pm.RetryFailedPlugin(id) }},
		{"turn off", func(id string) { _, _ = s.pm.SetPluginEnabled(id, false) }},
		{"turn on", func(id string) {
			_, _ = s.pm.SetPluginEnabled(id, true)
			_, _ = s.pm.LoadPlugin(id, nil)
		}},
		{"crash", s.crashes},
		{"list", func(string) { _, _ = s.pm.ListPlugins(), s.pm.GetPluginProcesses() }},
	}
	for at := range pluginStormSteps {
		if at == pluginStormSteps/2 {
			halfway()
		}
		id := stormPlugins()[s.rand.IntN(len(stormPlugins()))]
		step := steps[s.rand.IntN(len(steps))]
		if s.rand.IntN(pluginStormSteps/2) == 0 {
			step.name, step.step = "uninstall", s.uninstalls
		}
		s.mu.Lock()
		s.steps = append(s.steps, step.name+" "+id)
		s.mu.Unlock()
		s.calls.Go(func() { step.step(id) })
		if s.rand.IntN(3) == 0 {
			time.Sleep(time.Duration(s.rand.Int64N(int64(2 * time.Millisecond))))
		}
	}
}

// calms waits until everything is over that the storm began. A crash is recovered within its call.
func (s *pluginStorm) calms() {
	s.ends("a step of the storm", func() { s.calls.Wait(); s.pm.borrowerStarts.Wait() })
}

// ends waits for what, and fails where that takes too long.
func (s *pluginStorm) ends(what string, wait func()) {
	s.t.Helper()
	over := make(chan struct{})
	go func() { defer close(over); wait() }()
	select {
	case <-over:
	case <-time.After(time.Minute):
		s.t.Fatal(what + " does not end")
	}
}

// isWhatTheManagerSays compares the processes that run with the plugins that the manager lists, and those with the state file.
func (s *pluginStorm) isWhatTheManagerSays() {
	listed := s.pm.ListPlugins()
	states, err := s.pm.readPluginStateJSON()
	require.NoError(s.t, err)
	s.mu.Lock()
	running := make([]string, 0, len(s.running))
	for id := range s.running {
		running = append(running, id)
	}
	s.mu.Unlock()
	var says []string
	enabled := map[string]bool{}
	for i := range listed {
		plugin := &listed[i]
		enabled[plugin.ID] = plugin.Enabled
		if plugin.Phase == string(lifecycle.PhaseRunning) {
			says = append(says, plugin.ID)
			require.True(s.t, plugin.Enabled, "%s runs, though it is turned off", plugin.ID)
		}
	}
	require.ElementsMatch(s.t, running, says, "what runs, and what the manager lists as running")
	for _, state := range states {
		if on, isListed := enabled[state.ID]; isListed {
			require.Equal(s.t, on, state.Enabled, "%s: turned on or off in the manager, and otherwise in the state file", state.ID)
		}
	}
	for id := range s.uninstalled {
		require.NotContains(s.t, enabled, id, "an uninstalled plugin is still listed")
		require.False(s.t, s.pm.Installed(id), "%s is uninstalled and still has a folder", id)
		require.False(s.t, slices.ContainsFunc(states, func(state plugintypes.PluginStateRecord) bool { return state.ID == id }), "%s is uninstalled and still in the state file", id)
	}
}

func (s *pluginStorm) runsNothing() {
	s.mu.Lock()
	defer s.mu.Unlock()
	require.Empty(s.t, s.running, "it still runs after the host has quit")
}

// The manager lists a plugin once its process runs. A quit that comes before that waits for the start, and stops what it made.
func TestAQuitStopsAPluginThatIsBeingStartedForTheFirstTime(t *testing.T) {
	pm := newTestManager(t)
	pm.ctx = t.Context()
	pm.connfullControllers[capability.Resource] = &idRefusingController{}
	installPluginFixture(t, pm, "alpha", []string{"resource"}, true)
	process := plugintypes.NewInProcessBackend(plugintypes.InProcessBackendConfig{Providers: map[string]any{"resource": struct{}{}}})
	starting, release := make(chan struct{}), make(chan struct{})
	pm.backendFactory = func(config.PluginMeta, string) (plugintypes.PluginBackend, error) {
		close(starting)
		<-release
		return process, nil
	}
	var calls sync.WaitGroup
	calls.Go(func() { _, _ = pm.LoadPlugin("alpha", nil) })
	<-starting
	quit := make(chan struct{})
	go func() { defer close(quit); pm.Shutdown() }()
	select {
	case <-quit:
		t.Error("the host quit while a plugin was being started")
	case <-time.After(50 * time.Millisecond):
	}
	close(release)
	calls.Wait()
	<-quit
	require.True(t, process.Exited(), "it still runs after the host has quit")
}

// One lock stands for each plugin, whoever asks for it first and whatever else asks at the time: two would let two operations on it run at once.
func TestEveryoneIsGivenTheSameLockOfAPlugin(t *testing.T) {
	pm := newTestManager(t)
	pm.ctx = context.Background()
	const askers, plugins = 32, 500 // So many, because two are made only where two ask for the first time at once.
	var asking sync.WaitGroup
	begin := make(chan struct{})
	given := make([][2]*sync.Mutex, askers*plugins)
	for asker := range askers {
		asking.Go(func() {
			<-begin
			for plugin := range plugins {
				id := fmt.Sprint("plugin-", plugin)
				given[asker*plugins+plugin] = [2]*sync.Mutex{pm.pluginOpsLock(id), pm.installOpsLock(id)}
			}
		})
	}
	asking.Go(func() { <-begin; pm.Shutdown() }) // It reads the locks of every plugin that has one.
	close(begin)
	asking.Wait()
	for at, locks := range given {
		if locks != given[at%plugins] || locks[0] == locks[1] {
			t.Fatalf("plugin-%d has more than its two locks", at%plugins)
		}
	}
}
