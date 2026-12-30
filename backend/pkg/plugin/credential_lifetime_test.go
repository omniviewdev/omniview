package plugin

import (
	"context"
	"fmt"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/credentialhost"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/lifecycle"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	"github.com/omniviewdev/plugin-sdk/pkg/credential"
)

// The lifetime of a credential bind (credential_bind.go): the order in which the host retires it, the goroutine that waits
// for it to end, and what the host does when it ends without the host's having ended it. What needs no process runs over a
// fake of the SDK's client; the rest runs a real plugin process, through the loader's own createBackend.

// goroutineBlocks is the stack of each goroutine of the process, as runtime.Stack writes them: the lines of each, with the
// blank line between two of them cut.
func goroutineBlocks() []string {
	var dump string
	for size := 1 << 16; ; size *= 2 {
		buffer := make([]byte, size)
		if written := runtime.Stack(buffer, true); written < size {
			dump = string(buffer[:written])
			break
		}
	}
	return strings.Split(dump, "\n\n")
}

// bindWatchersOf is how many goroutines that wait for the end of a bind the manager has: the ones its bindCredential
// started. Each is told from another manager's by the manager it was started for, which its stack names as the receiver of
// watchCredential, so that the goroutines of another fixture of a test, which may still be ending, are not counted in this
// one's. A goroutine that has been started and has not run yet shows no receiver, and is counted when it does.
func bindWatchersOf(pm *pluginManager) int {
	waiting := "(*pluginManager).watchCredential(" + fmt.Sprintf("%p", pm)
	count := 0
	for _, block := range goroutineBlocks() {
		if strings.Contains(block, waiting) {
			count++
		}
	}
	return count
}

// requireBindWatchers waits until the manager has this many goroutines that wait for a bind to end. The time it gives is only
// the backstop that fails the test.
func requireBindWatchers(t *testing.T, pm *pluginManager, want int, why string) {
	t.Helper()
	require.Eventually(t, func() bool { return bindWatchersOf(pm) == want }, 30*time.Second, time.Millisecond, why)
}

// bindWatcherIDs is the numbers of the goroutines that bindCredential started and that have not ended, for whichever manager:
// a test sees by them whether a load started one, whatever goroutines of other fixtures are ending.
func bindWatcherIDs() map[string]bool {
	ids := make(map[string]bool)
	for _, block := range goroutineBlocks() {
		lines := strings.Split(block, "\n")
		for _, line := range lines {
			if strings.HasPrefix(line, "created by ") && strings.Contains(line, "(*pluginManager).bindCredential") {
				if fields := strings.Fields(lines[0]); len(fields) > 1 {
					ids[fields[1]] = true
				}
			}
		}
	}
	return ids
}

// countEvents is how many events of this name the window was sent.
func countEvents(events []testEmittedEvent, name string) int {
	count := 0
	for _, event := range events {
		if event.event == name {
			count++
		}
	}
	return count
}

// toldTheWindowOfACrash is how many times the window was told that the plugin was gone because it crashed.
func toldTheWindowOfACrash(t *testing.T, events []testEmittedEvent) int {
	t.Helper()
	return len(slices.DeleteFunc(toldUnloaded(t, events), func(told map[string]any) bool { return told["cause"] != string(UnloadCrashed) }))
}

// silentBind is the client of a bind that never says that it ended: only the host's retirement ends the goroutine that waits
// for it.
type silentBind struct{ *credentialClientFake }

func (silentBind) BindDone() <-chan struct{} { return nil }

// requireCrashPhases requires that the trace is the one of a plugin that was handed to recovery and recovered: the window told
// that it crashed and the plugin recovering first, and the plugin stopped, reloaded, running and recovered at the end.
func requireCrashPhases(t *testing.T, trace []string) {
	t.Helper()
	require.GreaterOrEqual(t, len(trace), 6)
	require.Equal(t, []string{
		EventCrash, fmt.Sprintf("plugin/unloaded %s", UnloadCrashed),
		fmt.Sprintf("state %s->%s", lifecycle.PhaseRunning, lifecycle.PhaseRecovering),
	}, trace[:3])
	require.Equal(t, []string{
		fmt.Sprintf("plugin/unloaded %s", UnloadReloaded),
		fmt.Sprintf("state %s->%s", lifecycle.PhaseStarting, lifecycle.PhaseRunning), EventRecovered,
	}, trace[len(trace)-3:])
}

// lostBindFixture is a manager whose plugin credbind is bound through a fake of the SDK's client, with the health checker
// that recovers a crashed plugin, the events it told the window and the log as the host wrote it. Each process that the
// plugin is made as has a fake of its own, as each has a client of its own: what happens to the bind of one reaches the
// bind of no other.
type lostBindFixture struct {
	t  *testing.T
	pm *pluginManager
	// fake is the client of the first process of the plugin, which is the one that is bound when the fixture is made.
	fake    *credentialClientFake
	events  *testRecordingEmitter
	log     *rawLogs
	checker *HealthChecker
	mu      sync.Mutex
	fakes   []*credentialClientFake
}

func newLostBindFixture(t *testing.T) *lostBindFixture {
	t.Helper()
	pm, recorder, _ := newCredentialBindManager(t)
	raw := &rawLogs{}
	pm.logger = logging.New(logging.Config{Name: "omniview", Backend: raw, Level: logging.NewLevelController(logging.LevelDebug)})
	checker := NewHealthChecker(testLogger(t), pm)
	pm.healthChecker = checker
	f := &lostBindFixture{t: t, pm: pm, events: recorder, log: raw, checker: checker}
	installCredentialFake(t, pm, func() plugintypes.PluginBackend {
		fake := &credentialClientFake{}
		f.mu.Lock()
		f.fakes = append(f.fakes, fake)
		f.mu.Unlock()
		return credentialFakeBackend(fake)
	})
	_, err := pm.LoadPlugin(credentialPluginID, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = pm.UnloadPlugin(credentialPluginID) })
	f.fake = f.backends()[0]
	requireBindWatchers(t, pm, 1, "the bound process has a goroutine that waits for its bind")
	return f
}

// backends is the client of each process the plugin was made as, in order.
func (f *lostBindFixture) backends() []*credentialClientFake {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.fakes)
}

// exhaustAttempts leaves the recovery of the plugin no attempt: a crash ends at once in a failed plugin, which is a recovery
// that a test can see begin and end without waiting for a backoff.
func (f *lostBindFixture) exhaustAttempts() {
	f.checker.mu.Lock()
	defer f.checker.mu.Unlock()
	f.checker.recoveryStates[credentialPluginID] = &CrashRecoveryState{Attempts: maxCrashRetries, NextBackoff: maxCrashBackoff}
}

// quickBackoff makes the first backoff of the recovery of the plugin a millisecond.
func (f *lostBindFixture) quickBackoff() {
	f.checker.mu.Lock()
	defer f.checker.mu.Unlock()
	f.checker.recoveryStates[credentialPluginID] = &CrashRecoveryState{NextBackoff: time.Millisecond}
}

// exhaustBudget leaves the plugin no crash to spend within the window of its budget.
func (f *lostBindFixture) exhaustBudget() {
	f.checker.mu.Lock()
	defer f.checker.mu.Unlock()
	f.checker.crashBudgets[credentialPluginID] = &crashBudget{count: maxTotalCrashes, windowStart: time.Now()}
}

func (f *lostBindFixture) charged() int {
	f.checker.mu.Lock()
	defer f.checker.mu.Unlock()
	if budget := f.checker.crashBudgets[credentialPluginID]; budget != nil {
		return budget.count
	}
	return 0
}

// awaitEvent waits until the window was told the event. The time it gives is only the backstop that fails the test.
func (f *lostBindFixture) awaitEvent(name string) {
	f.t.Helper()
	require.Eventually(f.t, func() bool { return countEvents(f.events.getEvents(), name) > 0 }, 30*time.Second, time.Millisecond,
		"the window was told: %s", name)
}

// awaitBindOutOfTheHolder waits until the holder has no bind of the plugin: the host has ended it, or the goroutine that waited
// for it has.
func (f *lostBindFixture) awaitBindOutOfTheHolder() {
	f.t.Helper()
	require.Eventually(f.t, func() bool {
		_, bound := boundCredentialOf(f.pm, credentialPluginID)
		return !bound
	}, 30*time.Second, time.Millisecond, "the bind has left the holder")
}

// awaitHandOverEnded waits until the host is recovering no plugin for a bind it lost.
func (f *lostBindFixture) awaitHandOverEnded() {
	f.t.Helper()
	require.Eventually(f.t, func() bool {
		f.pm.credentialBinds.mu.Lock()
		defer f.pm.credentialBinds.mu.Unlock()
		return len(f.pm.credentialBinds.recovering) == 0
	}, 30*time.Second, time.Millisecond, "the hand-over of the lost bind has ended")
}

// phase is the phase of the plugin's record, or none when the host holds none.
func (f *lostBindFixture) phase() lifecycle.PluginPhase {
	f.pm.recordsMu.RLock()
	defer f.pm.recordsMu.RUnlock()
	if record := f.pm.records[credentialPluginID]; record != nil {
		return record.Phase
	}
	return ""
}

func (f *lostBindFixture) record() *plugintypes.PluginRecord {
	f.pm.recordsMu.RLock()
	defer f.pm.recordsMu.RUnlock()
	return f.pm.records[credentialPluginID]
}

// holdLifecycle holds the lifecycle lock of the plugin, as a load, a reload, an unload and a shutdown do, and returns what
// gives it back. Whatever waits for the lock waits for the test.
func (f *lostBindFixture) holdLifecycle() func() {
	lock := f.pm.pluginOpsLock(credentialPluginID)
	lock.Lock()
	return sync.OnceFunc(lock.Unlock)
}

// The SDK's bind is fenced before the registry is closed, and both before the stop of the bind begins, and neither is done
// with a lock that a callback of the SDK or the release of a lease needs. When the host fences, the registry still serves a
// handler and the release of its lease, which need the registry's locks, and the holder's mutex is free and the bind has left
// the holder, so that the goroutine the fence wakes finds that the host ended the bind. When the stop begins, it does not.
func TestRetiringABindFencesTheSDKBeforeTheRegistryIsClosedAndNeitherIsDoneWithALockACallbackNeeds(t *testing.T) {
	pm, _, _ := newCredentialBindManager(t)
	book := newLeaseBook()
	book.set("cred-1", 1, "handle-1", "material-1")
	pm.credentialBinds.source = book
	fake := &credentialClientFake{}
	installCredentialFake(t, pm, func() plugintypes.PluginBackend { return credentialFakeBackend(fake) })
	_, err := pm.LoadPlugin(credentialPluginID, nil)
	require.NoError(t, err)
	gen := requireBoundCredential(t, pm, credentialPluginID).credentials
	set, err := gen.Prepare("conn-1", map[string]credentialhost.CredentialID{"api": "cred-1"})
	require.NoError(t, err)
	require.NoError(t, gen.Commit(set))
	ref := set.Sources()[0].Ref
	var mu sync.Mutex
	var order []string
	note := func(step string) {
		mu.Lock()
		defer mu.Unlock()
		order = append(order, step)
	}
	fake.mu.Lock()
	fake.fenceHook = func() {
		lease, getErr := gen.Get(context.Background(), ref, nil)
		gen.ReleaseLease(lease)
		_, bound := boundCredentialOf(pm, credentialPluginID)
		note(fmt.Sprintf("fence: the registry serves %t, the bind is in the holder %t", getErr == nil, bound))
	}
	fake.stopHook = func() {
		_, getErr := gen.Get(context.Background(), ref, nil)
		note(fmt.Sprintf("stop: the registry serves %t", getErr == nil))
	}
	fake.mu.Unlock()

	returned := make(chan struct{})
	go func() {
		defer close(returned)
		pm.retireCredential(credentialPluginID)
	}()
	receive(t, returned, "the retirement, which a lock held across a call that needs it would hold up")

	select {
	case <-gen.Done():
	default:
		require.FailNow(t, "the registry is not closed when the retirement returns")
	}
	select {
	case <-fake.BindDone():
	default:
		require.FailNow(t, "the SDK's bind is not fenced when the retirement returns")
	}
	require.Equal(t, 1, fake.fenced())
	requireStopsReturn(t, pm)
	require.Equal(t, []string{
		"fence: the registry serves true, the bind is in the holder false",
		"stop: the registry serves false",
	}, order)
	given, most := book.givenBack()
	require.Equal(t, 1, given, "the lease that the handler of the fence was given was given back")
	require.Equal(t, 1, most)
}

func TestAPluginThatDoesNotDeclareTheCapabilityHasNoGoroutineForABind(t *testing.T) {
	pm := newTestManager(t)
	fake := &credentialClientFake{}
	plain := plugintypes.NewInProcessBackend(plugintypes.InProcessBackendConfig{
		Providers: map[string]interface{}{"resource": "mock", credential.PluginID: fake},
	})
	installPluginFixture(t, pm, "plain", []string{"resource"}, true)
	pm.backendFactory = func(config.PluginMeta, string) (plugintypes.PluginBackend, error) { return plain, nil }
	before := bindWatcherIDs()

	_, err := pm.LoadPlugin("plain", nil)
	require.NoError(t, err)

	for id := range bindWatcherIDs() {
		require.True(t, before[id], "a plugin that has no bind has no goroutine that waits for one: goroutine %s is new", id)
	}
	require.Zero(t, bindWatchersOf(pm))
	require.NoError(t, pm.UnloadPlugin("plain"))
	require.Empty(t, fake.called())
}

func TestEachBoundProcessHasOneGoroutineThatWaitsForItsBindAndEveryRetirementEndsIt(t *testing.T) {
	t.Run("a hundred binds, each ended by the unload of its plugin", func(t *testing.T) {
		pm, _, _ := newCredentialBindManager(t)
		installCredentialFake(t, pm, func() plugintypes.PluginBackend { return credentialFakeBackend(&credentialClientFake{}) })

		for cycle := range 100 {
			_, err := pm.LoadPlugin(credentialPluginID, nil)
			require.NoError(t, err)
			requireBindWatchers(t, pm, 1, fmt.Sprintf("cycle %d: a bound process has one", cycle))
			require.NoError(t, pm.UnloadPlugin(credentialPluginID))
			requireBindWatchers(t, pm, 0, "the goroutine ends with the bind")
		}
	})
	t.Run("a bind whose SDK never says that it ended is ended by the host's retirement alone", func(t *testing.T) {
		pm, _, _ := newCredentialBindManager(t)
		installCredentialFake(t, pm, func() plugintypes.PluginBackend { return credentialFakeBackend(silentBind{&credentialClientFake{}}) })
		_, err := pm.LoadPlugin(credentialPluginID, nil)
		require.NoError(t, err)
		requireBindWatchers(t, pm, 1, "a bound process has one")

		require.NoError(t, pm.UnloadPlugin(credentialPluginID))

		requireBindWatchers(t, pm, 0, "the close of the bind's registry ends it")
	})
	for name, retire := range map[string]func(*pluginManager, *plugintypes.PluginRecord){
		"stopPlugin": func(pm *pluginManager, record *plugintypes.PluginRecord) { require.NoError(t, pm.stopPlugin(record)) },
		"shutdownPlugin": func(pm *pluginManager, record *plugintypes.PluginRecord) {
			require.NoError(t, pm.shutdownPlugin(credentialPluginID, record))
		},
		"the host's shutdown": func(pm *pluginManager, _ *plugintypes.PluginRecord) { pm.Shutdown() },
		"a crash that the host handles": func(pm *pluginManager, _ *plugintypes.PluginRecord) {
			ctx, cancel := context.WithCancel(t.Context())
			cancel() // the manager's own retry gives up at once
			pm.ctx = ctx
			pm.reportCrash(credentialPluginID)
		},
		"a fatal source transport": func(pm *pluginManager, record *plugintypes.PluginRecord) {
			pm.markFatalSourceTransport(credentialPluginID, record.Backend, func(commit func()) bool { commit(); return true })
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newLostBindFixture(t)

			retire(f.pm, f.record())

			requireBindWatchers(t, f.pm, 0, "the goroutine ends with the bind")
		})
	}
}

// A retirement by the host is not a loss. The fence that the retirement makes ends the bind for the SDK, which wakes the goroutine
// that waits for it, and it finds that the bind left the holder before: it does nothing, so that no stop, reload, shutdown or
// handled crash of the host makes a recovery of its own. The plugin of each has a recovery with no attempt left, so that a
// recovery that did begin ends at once, in a failed plugin and a crash that was counted and told to the window.
func TestAHostRetirementOfABindDoesNotHandThePluginToRecovery(t *testing.T) {
	for name, retire := range map[string]func(*lostBindFixture){
		"the plugin is stopped":   func(f *lostBindFixture) { require.NoError(t, f.pm.stopPlugin(f.record())) },
		"the plugin is shut down": func(f *lostBindFixture) { require.NoError(t, f.pm.shutdownPlugin(credentialPluginID, f.record())) },
		"the plugin is unloaded":  func(f *lostBindFixture) { require.NoError(t, f.pm.UnloadPlugin(credentialPluginID)) },
		"the host is shut down":   func(f *lostBindFixture) { f.pm.Shutdown() },
		"the plugin is reloaded":  func(f *lostBindFixture) { _, err := f.pm.ReloadPlugin(credentialPluginID); require.NoError(t, err) },
		"the plugin is stopped twice": func(f *lostBindFixture) {
			require.NoError(t, f.pm.stopPlugin(f.record()))
			require.NoError(t, f.pm.stopPlugin(f.record()))
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newLostBindFixture(t)
			f.exhaustAttempts()
			want := 0
			if strings.Contains(name, "reloaded") {
				want++ // the new process has its own
			}

			retire(f)

			requireBindWatchers(t, f.pm, want, "the goroutine that waited for the bind ended")
			f.awaitHandOverEnded()
			require.Zero(t, f.charged(), "no crash was counted")
			events := f.events.getEvents()
			require.Zero(t, countEvents(events, EventCrash), "and none was told: %v", names(events))
			require.Zero(t, countEvents(events, EventCrashRecoveryFailed), "no recovery was begun: %v", names(events))
			require.Zero(t, toldTheWindowOfACrash(t, events))
			require.NotEqual(t, lifecycle.PhaseRecovering, f.phase())
		})
	}
}

// A bind that ends while its process runs, and that the host did not end, is a lost bind: the host ends it as it ends any
// bind (the SDK is fenced, the registry is closed, the stop is made) and hands the plugin to the recovery that a crashed plugin
// gets, which marks it recovering, tells the window, counts the crash against its budget and reloads it as a new process with
// a new bind.
func TestABindTheHostDidNotEndIsLostAndThePluginIsRecoveredAsACrashedOneIs(t *testing.T) {
	f := newLostBindFixture(t)
	f.quickBackoff()
	before := requireBoundCredential(t, f.pm, credentialPluginID)
	from := len(f.events.getEvents())

	f.fake.lose()
	f.awaitEvent(EventRecovered)
	f.awaitHandOverEnded()

	after := requireBoundCredential(t, f.pm, credentialPluginID)
	require.NotEqual(t, before.generation, after.generation, "the plugin was bound again")
	_, err := before.credentials.Prepare("probe", nil)
	require.ErrorIs(t, err, credentialhost.ErrClosed, "the registry of the lost bind was closed")
	require.Equal(t, 1, f.fake.fenced(), "and its SDK was fenced")
	requireStopsReturn(t, f.pm)
	require.Equal(t, 1, f.fake.stopped(), "and its callback service stopped")
	require.Equal(t, 1, f.charged(), "the crash was counted against the budget, once")
	backends := f.backends()
	require.Len(t, backends, 2, "the plugin has the bind of a second process")
	require.Equal(t, 1, backends[1].services, "which its own client served")
	require.Equal(t, lifecycle.PhaseRunning, f.phase())
	events := f.events.getEvents()
	require.Equal(t, 1, toldTheWindowOfACrash(t, events))
	trace := make([]string, 0, len(events))
	for _, event := range events[from:] {
		trace = append(trace, event.event)
	}
	require.Equal(t, EventCrash, trace[0])
	require.Equal(t, EventRecovered, trace[len(trace)-1])
	lines := f.log.rendered()
	var lost []string
	for _, line := range lines {
		if strings.Contains(line, "credential bind lost") {
			lost = append(lost, line)
		}
	}
	require.Len(t, lost, 1)
	require.Contains(t, lost[0], "pluginID=credbind")
	require.Contains(t, lost[0], "reason=credential_bind_lost", "the reason is the fixed code")
	require.Equal(t, 2, strings.Count(lost[0], "="), "and the line has the plugin and the reason, nothing else")
}

// A plugin whose recovery has nothing left to spend is left as the existing recovery leaves a crashed plugin: failed, with
// the reason of the recovery that gave up, and the window told that the recovery failed. Nothing is reloaded.
func TestAPluginWhoseBindWasLostAndWhoseRecoveryIsSpentIsLeftAsTheRecoveryOfACrashLeavesIt(t *testing.T) {
	for name, test := range map[string]struct {
		spend  func(*lostBindFixture)
		reason string
	}{
		"its attempts are spent": {(*lostBindFixture).exhaustAttempts, "max crash recovery attempts reached"},
		"its budget is spent":    {(*lostBindFixture).exhaustBudget, "plugin keeps crashing (crash budget exhausted)"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newLostBindFixture(t)
			test.spend(f)

			f.fake.lose()
			// What the plugin is left as is read when the recovery is over, whatever it came to: a recovery that does not give
			// up fails the assertions below, where waiting for the event of one that did would wait for an event that never comes.
			f.awaitEvent(EventUnloaded)
			f.awaitHandOverEnded()

			require.Equal(t, lifecycle.PhaseFailed, f.phase(), "the plugin was left failed, for its recovery had nothing left to spend")
			record := f.record()
			require.NotNil(t, record)
			require.Equal(t, test.reason, record.LastError)
			require.Equal(t, 1, countEvents(f.events.getEvents(), EventCrashRecoveryFailed), "and the window was told that it gave up")
			require.Len(t, f.backends(), 1, "no second process was bound")
			_, bound := boundCredentialOf(f.pm, credentialPluginID)
			require.False(t, bound)
			require.Equal(t, 1, toldTheWindowOfACrash(t, f.events.getEvents()))
		})
	}
}

// A plugin whose bind was lost has no bind until the host has recovered it, and it is held to its sources all the same:
// what decides it is what its manifest declares, which the loss does not change. The attach refuses a start of one of its
// connections, with the class of a connection that has no credential, from the loss on; and a plugin that is left failed
// with no bind, for its recovery had nothing left to spend, is refused in the same way.
func TestAPluginWhoseBindWasLostIsHeldToItsSourcesFromTheLossOnAndWhileItHasNone(t *testing.T) {
	f := newLostBindFixture(t)
	f.exhaustAttempts()
	release := f.holdLifecycle()
	defer release()
	f.fake.lose()
	f.awaitBindOutOfTheHolder()

	require.True(t, f.pm.HoldsCredentialSources(credentialPluginID), "the plugin that lost its bind is held to its sources")
	require.Equal(t, resource.ErrCredentialRequired, f.pm.AttachCredentialSources(t.Context(), credentialPluginID, "c1", 0))

	release()
	f.awaitEvent(EventCrashRecoveryFailed)
	f.awaitHandOverEnded()
	require.Equal(t, lifecycle.PhaseFailed, f.phase())
	require.True(t, f.pm.HoldsCredentialSources(credentialPluginID), "and so is the plugin that was left failed")
	require.Equal(t, resource.ErrCredentialRequired, f.pm.AttachCredentialSources(t.Context(), credentialPluginID, "c1", 0))
}

// A bind that is lost while the host stops, reloads or shuts the plugin down, or while its load fails, is not recovered: the
// hand-over waits for the plugin's lifecycle lock, which those hold, and finds when it has it that the process the bind was
// lost in is not the plugin's running one. The bind of the process that replaced it is not touched.
func TestABindLostWhileTheHostReplacesOrRemovesThePluginIsNotRecovered(t *testing.T) {
	for name, replace := range map[string]func(*lostBindFixture) credentialProcess{
		"the plugin is reloaded": func(f *lostBindFixture) credentialProcess {
			_, err := f.pm.reloadPluginLocked(credentialPluginID)
			require.NoError(t, err)
			return requireBoundCredential(f.t, f.pm, credentialPluginID)
		},
		"the plugin is unloaded": func(f *lostBindFixture) credentialProcess {
			require.NoError(t, f.pm.unloadPluginLocked(credentialPluginID))
			return credentialProcess{}
		},
		"the load of the plugin fails": func(f *lostBindFixture) credentialProcess {
			f.pm.recordsMu.Lock()
			f.pm.records[credentialPluginID].Phase = lifecycle.PhaseFailed
			f.pm.recordsMu.Unlock()
			return credentialProcess{}
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newLostBindFixture(t)
			f.exhaustAttempts()
			release := f.holdLifecycle()
			defer release()

			f.fake.lose()
			f.awaitBindOutOfTheHolder()
			successor := replace(f)
			release()
			f.awaitHandOverEnded()

			require.Zero(t, f.charged(), "no crash was counted")
			events := f.events.getEvents()
			require.Zero(t, countEvents(events, EventCrash), "none was told: %v", names(events))
			require.Zero(t, countEvents(events, EventCrashRecoveryFailed), "no recovery was begun: %v", names(events))
			if successor.generation != "" {
				require.Equal(t, successor.generation, requireBoundCredential(t, f.pm, credentialPluginID).generation, "the new bind is the plugin's still")
				require.Equal(t, lifecycle.PhaseRunning, f.phase())
			}
		})
	}
}

// The report of a crash of a plugin whose lost bind the host is recovering is the same crash. The controller reports a plugin
// that died, and the bind of a plugin that died is lost, so that both come: whichever comes first is the one that is handled.
func TestTheReportOfACrashOfAPluginWhoseLostBindIsBeingRecoveredIsNotASecondCrash(t *testing.T) {
	f := newLostBindFixture(t)
	f.exhaustAttempts()
	release := f.holdLifecycle()
	defer release()
	f.fake.lose()
	f.awaitBindOutOfTheHolder()

	reported := make(chan struct{})
	go func() {
		defer close(reported)
		f.pm.reportCrash(credentialPluginID)
	}()
	receive(t, reported, "the report of the crash, which is the crash that the host is recovering")

	require.Zero(t, f.charged(), "the report was not a crash of its own")
	require.Zero(t, countEvents(f.events.getEvents(), EventCrash))
	release()
	f.awaitEvent(EventCrashRecoveryFailed)
	f.awaitHandOverEnded()
	require.Equal(t, 1, f.charged(), "the crash was counted once")
	require.Equal(t, 1, toldTheWindowOfACrash(t, f.events.getEvents()), "and told once")
}

// whatTheCrashHandlerRetires is what is bound to a plugin besides its credential bind, and is retired by the report of a
// crash: an extension install, whose life ends with it, and an activity producer, whose stop is called. They are the first
// and the last of what the crash handler retires, staged for a test to see whether it did.
type whatTheCrashHandlerRetires struct {
	extension *extensionInstall
	stops     atomic.Int32
}

func bindWhatTheCrashHandlerRetires(t *testing.T, pm *pluginManager) *whatTheCrashHandlerRetires {
	t.Helper()
	bound := &whatTheCrashHandlerRetires{extension: newExtensionInstall(credentialPluginID, nil, nil, "")}
	t.Cleanup(bound.extension.cancel)
	pm.recordsMu.Lock()
	pm.replaceExtensionLocked(credentialPluginID, bound.extension)
	pm.recordsMu.Unlock()
	pm.activities = &activityBinding{service: activityObserverService(t), processes: make(map[string]activityProcess)}
	pm.activities.processes[credentialPluginID] = activityProcess{generation: "generation", stop: func() { bound.stops.Add(1) }}
	return bound
}

// A report of a crash that is dropped, because it is the report of a loss that the host is recovering, changes nothing of
// the plugin: nothing that is bound to it is retired and nothing is told or counted. What is bound to a plugin that is being
// recovered may be bound to the process that the recovery has loaded, or is loading, and a report that retires it leaves a
// running plugin without it.
//
// No schedule of the host delivers such a report: it takes one from a callback goroutine that was held back for the whole
// restart, into the load of the new process between the binds that the loader makes. The state is put together by hand: the
// bind is lost as watchCredential loses it, and the recovery that it would be handed to is not started, so that the flag
// stays set and the holder has no bind. The control is the same report when the host is recovering nothing: a crash, which
// retires what is bound to the plugin, so that the staging is seen to see a retirement.
func TestAReportOfACrashThatIsDroppedAsTheReportOfALostBindChangesNothingOfThePlugin(t *testing.T) {
	t.Run("the host is recovering the plugin for the bind it lost", func(t *testing.T) {
		f := newLostBindFixture(t)
		f.exhaustAttempts()
		bound := bindWhatTheCrashHandlerRetires(t, f.pm)
		lost, held := f.pm.credentialBinds.lose(credentialPluginID, requireBoundCredential(t, f.pm, credentialPluginID).generation)
		require.True(t, held)
		f.pm.endCredential(credentialPluginID, lost)
		requireStopsReturn(t, f.pm)

		f.pm.reportCrash(credentialPluginID)

		require.NoError(t, bound.extension.life.Err(), "the plugin's extension was retired by a report that was dropped")
		require.Zero(t, bound.stops.Load(), "and so was its activity producer")
		events := f.events.getEvents()
		require.Zero(t, countEvents(events, EventCrash)+countEvents(events, EventUnloaded), "and the window was told of a crash: %v", names(events))
		require.Zero(t, f.charged(), "and a crash was counted")
		require.Equal(t, lifecycle.PhaseRunning, f.phase(), "and the plugin is no longer running")
	})
	t.Run("the host is recovering nothing", func(t *testing.T) {
		f := newLostBindFixture(t)
		f.exhaustAttempts()
		bound := bindWhatTheCrashHandlerRetires(t, f.pm)

		f.pm.reportCrash(credentialPluginID)

		require.Error(t, bound.extension.life.Err(), "the plugin's extension is retired by the report of a crash")
		require.EqualValues(t, 1, bound.stops.Load(), "and so is its activity producer")
		require.Equal(t, 1, toldTheWindowOfACrash(t, f.events.getEvents()))
	})
}

func TestTheLossOfABindThatTheHostEndedAsPartOfACrashIsNotAnotherCrash(t *testing.T) {
	f := newLostBindFixture(t)
	f.exhaustAttempts()

	f.pm.reportCrash(credentialPluginID)
	f.fake.lose()
	requireBindWatchers(t, f.pm, 0, "the goroutine that waited for the bind ended")
	f.awaitHandOverEnded()

	require.Equal(t, 1, f.charged(), "the crash was counted once")
	require.Equal(t, 1, toldTheWindowOfACrash(t, f.events.getEvents()), "and told once")
}

// The report of a crash and the loss of its bind come together, in whatever order they arrive: one recovery, one crash
// counted, one crash told. Together means within the one recovery: the lifecycle lock is held until both have come, so that
// a recovery that ends at once (this one has no attempt left) is not over before the second of them arrives, as a recovery
// that takes the time a process takes to start is not.
func TestACrashAndTheLossOfItsBindAtTheSameTimeAreOneRecovery(t *testing.T) {
	for range 25 {
		f := newLostBindFixture(t)
		f.exhaustAttempts()
		release := f.holdLifecycle()
		t.Cleanup(release)
		start := make(chan struct{})
		waiting, reported := make(chan struct{}), make(chan struct{})
		f.pm.crashReported = func() { close(waiting) }
		var wg sync.WaitGroup
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			f.fake.lose()
		}()
		go func() {
			defer close(reported)
			<-start
			f.pm.reportCrash(credentialPluginID)
		}()
		close(start)
		wg.Wait()
		// The report either waits for the lifecycle lock or was dropped because the loss arrived first.
		select {
		case <-waiting:
		case <-reported:
		}
		release()
		receive(t, reported, "the report of the crash")

		f.awaitEvent(EventCrashRecoveryFailed)
		requireBindWatchers(t, f.pm, 0, "the goroutine that waited for the bind ended")
		f.awaitHandOverEnded()
		require.Equal(t, 1, f.charged(), "the crash was counted once")
		require.Equal(t, 1, toldTheWindowOfACrash(t, f.events.getEvents()), "and told once")
		require.Equal(t, 1, countEvents(f.events.getEvents(), EventCrashRecoveryFailed), "and recovered once")
	}
}

// quickRecovery makes the first backoff of the plugin's recovery a millisecond, so that a test that waits for a recovery
// does not wait for the two seconds of the health checker's own. It needs the chain to be recoverable.
func (c *attachChain) quickRecovery() {
	c.t.Helper()
	checker := c.pm.healthChecker
	require.NotNil(c.t, checker, "the chain is recoverable")
	checker.mu.Lock()
	defer checker.mu.Unlock()
	checker.recoveryStates[credentialPluginID] = &CrashRecoveryState{NextBackoff: time.Millisecond}
}

// awaitRecovered waits until the manager has told the window that the plugin was recovered since the event from. The time
// it gives is only the backstop that fails the test.
func (c *attachChain) awaitRecovered(from int) {
	c.t.Helper()
	require.Eventually(c.t, func() bool {
		return slices.Contains(c.lifecycleTrace(from), EventRecovered)
	}, 60*time.Second, 5*time.Millisecond, "the plugin is recovered")
}

// awaitHandedToRecovery waits until the manager has told the window, since the event from, that the plugin is recovering: a
// crash of it, or the loss of its bind, was handled. What a recovery made of the plugin is for the test to read once it is
// over (awaitQuiet). The time it gives is only the backstop that fails the test.
func (c *attachChain) awaitHandedToRecovery(from int) {
	c.t.Helper()
	recovering := fmt.Sprintf("state %s->%s", lifecycle.PhaseRunning, lifecycle.PhaseRecovering)
	require.Eventually(c.t, func() bool {
		return slices.Contains(c.lifecycleTrace(from), recovering)
	}, 60*time.Second, 5*time.Millisecond, "the plugin was handed to recovery")
}

// awaitQuiet waits until no recovery loop of the plugin is running and none is being handed to the manager: whatever a crash
// of the plugin was going to start has started, and ended, so that what a test counts afterwards is all there was. The time
// it gives is only the backstop that fails the test.
func (c *attachChain) awaitQuiet() {
	c.t.Helper()
	checker := c.pm.healthChecker
	require.Eventually(c.t, func() bool {
		checker.mu.Lock()
		running := len(checker.recoveryCancels)
		checker.mu.Unlock()
		c.pm.credentialBinds.mu.Lock()
		handed := len(c.pm.credentialBinds.recovering)
		c.pm.credentialBinds.mu.Unlock()
		return running == 0 && handed == 0
	}, 60*time.Second, 5*time.Millisecond, "no recovery of the plugin is left")
}

// crashesCharged is how many crashes of the plugin the health checker has counted against its budget.
func (c *attachChain) crashesCharged() int {
	checker := c.pm.healthChecker
	checker.mu.Lock()
	defer checker.mu.Unlock()
	if budget := checker.crashBudgets[credentialPluginID]; budget != nil {
		return budget.count
	}
	return 0
}
