package plugin

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/lifecycle"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	"github.com/omniviewdev/plugin-sdk/pkg/credential"
	"github.com/omniviewdev/plugin-sdk/pkg/types/capability"
)

// The lifetime of a credential bind with a real plugin process and the SDK's own client: what the SDK delivers once the host
// has retired the bind, and what the host does when the bind of a process that runs is lost or the process is killed.

// heldReply is a plugin of credentialModeSources that has asked the host for a credential through its bound source, whose Get
// has returned its lease from the registry and which the SDK has read and given back, and has not published the reply yet:
// the reply is held there, in the release of the lease, until the test lets it go. The host's copy of the lease is wiped by
// then, and the plugin has been given nothing.
type heldReply struct {
	h      *registryHarness
	book   *leaseBook
	parked *registryGate
	asked  chan error
}

func holdAReply(t *testing.T) *heldReply {
	t.Helper()
	book := newLeaseBook()
	book.set("cred-1", 1, "handle-1", "material-1")
	h := startRegistryHarness(t, book)
	h.attach("conn-1", onAPI("cred-1"))
	require.Equal(t, []string{"start conn-1=ok"}, h.must("start conn-1"))
	parked := newRegistryGate()
	h.service.holdReleases(parked.pass)
	t.Cleanup(parked.open)
	held := &heldReply{h: h, book: book, parked: parked, asked: make(chan error, 1)}
	go func() { held.asked <- h.send("get conn-1") }()
	receive(t, parked.entered, "the SDK has read the lease the registry returned, and has not published its reply")
	require.True(t, allZero(book.material(0)), "the host's copy of the lease was wiped when the SDK gave it back")
	return held
}

// retire retires the bind of the harness's process through the host's own code, as every stop, reload and shutdown does. The
// stop it holds is a no-op, and the harness stops the SDK's side when the test ends: the SDK's own teardown would refuse the
// held reply as well, a moment after the host asked for it, so that with it the test could not tell the fence from the stop.
func (r *heldReply) retire(t *testing.T) {
	t.Helper()
	r.h.pm.credentialBinds.mu.Lock()
	r.h.pm.credentialBinds.processes = map[string]credentialProcess{credentialPluginID: {
		generation: "the bind of the harness", client: r.h.client, credentials: r.h.gen, stop: func() {},
	}}
	r.h.pm.credentialBinds.mu.Unlock()
	r.h.pm.retireCredential(credentialPluginID)
}

// A Get that has returned its lease is parked, in the SDK's release of it, between the registry's last look and the SDK's
// last check. When the host retires the bind there, the SDK refuses the reply: the plugin is told that it is not
// authenticated and is given no material. The lease the registry returned is not one that anybody delivered, and the lease
// source has been given it back, once. The controls: with nothing retired the same reply is delivered, whole, though the
// host's copy was wiped before it was published (the SDK sent a copy of its own); and with the registry closed and the SDK's
// bind not fenced, which is the order the host retired a bind in before it fenced the SDK, it is delivered all the same.
func TestAReplyTheRegistryHasReturnedIsRefusedByTheSDKOnceTheHostHasRetiredTheBind(t *testing.T) {
	t.Run("the host retires the bind", func(t *testing.T) {
		held := holdAReply(t)

		held.retire(t)
		held.parked.open()

		require.Error(t, receive(t, held.asked, "the plugin's call, whose own reply the SDK refuses as well"))
		lines := held.h.writtenBy(2)
		require.Equal(t, "get conn-1=err:Unauthenticated", lines[0], "the plugin was told that it is not authenticated")
		for _, line := range lines {
			require.NotContains(t, line, "material-1")
			require.NotContains(t, line, digestOf("material-1"), "and was given nothing of the lease")
		}
		given, most := held.book.givenBack()
		require.Equal(t, 1, given, "the lease source was given the lease back")
		require.Equal(t, 1, most)
		requireStopsReturn(t, held.h.pm)
	})
	t.Run("nothing is retired: the reply is delivered, whole", func(t *testing.T) {
		held := holdAReply(t)

		held.parked.open()

		require.NoError(t, receive(t, held.asked, "the plugin's call"))
		lines, err := held.h.written()
		require.NoError(t, err)
		require.Equal(t, []string{"get conn-1=ok:1:" + digestOf("material-1")}, lines,
			"the plugin was given the material, though the host's copy of it was wiped before the reply was published")
	})
	t.Run("only the registry is closed: the reply is delivered", func(t *testing.T) {
		held := holdAReply(t)

		held.h.gen.Close()
		held.parked.open()

		require.NoError(t, receive(t, held.asked, "the plugin's call"))
		lines, err := held.h.written()
		require.NoError(t, err)
		require.Equal(t, []string{"get conn-1=ok:1:" + digestOf("material-1")}, lines,
			"a registry that is closed does not recall what has passed its last look: the SDK's fence does")
	})
}

// Every lease that the source makes is given back to it once, whatever becomes of the call, over the SDK's own adapter: by the
// SDK, which reads it, copies what it sends and gives it back, when the registry returned it, and by the registry when it
// refused it itself; and what the plugin is given is intact when the host has wiped its own copy, with the race detector on.
func TestEveryLeaseTheSourceMadeIsGivenBackOnceWhateverBecameOfTheCallOverTheSDKsAdapter(t *testing.T) {
	book := newLeaseBook()
	book.set("cred-1", 1, "handle-1", "material-1")
	book.set("cred-2", 1, "handle-2", "material-2")
	h := startRegistryHarness(t, book)
	h.attach("conn-1", onAPI("cred-1"))
	h.attach("conn-2", onAPI("cred-2"))

	lines := h.must("start conn-1", "get conn-1", "get conn-1", "get conn-1")
	require.Equal(t, []string{
		"start conn-1=ok", "get conn-1=ok:1:" + digestOf("material-1"), "get conn-1=ok:1:" + digestOf("material-1"),
		"get conn-1=ok:1:" + digestOf("material-1"),
	}, lines, "what the plugin was given is intact")
	require.EqualValues(t, 3, h.service.releases.Load(), "the SDK gave each of the three leases back")
	given, most := book.givenBack()
	require.Equal(t, 3, given)
	require.Equal(t, 1, most)
	for n := range 3 {
		require.True(t, allZero(book.material(n)), "the lease made %dth was wiped by the source", n)
	}

	book.mu.Lock()
	book.faults["cred-2"] = errors.New(registryCanarySource)
	book.mu.Unlock()
	require.Equal(t, []string{"start conn-2=ok", "get conn-2=err:Internal"}, h.must("start conn-2", "get conn-2")[:2], "a source that fails")
	require.EqualValues(t, 3, h.service.releases.Load(), "returned no lease for the SDK to give back")
	given, _ = book.givenBack()
	require.Equal(t, 3, given, "or for the registry")
	require.True(t, allZero(book.material(3)), "and wiped what it had made")

	gate := newRegistryGate()
	book.mu.Lock()
	book.leaseGate = gate
	book.mu.Unlock()
	defer gate.open()
	asked := make(chan error, 1)
	go func() { asked <- h.send("get conn-1") }()
	receive(t, gate.entered, "the handler is in the lease source")
	h.gen.Remove("conn-1")
	gate.open()
	_ = receive(t, asked, "the plugin's call")
	refused := h.writtenBy(2)
	require.Equal(t, "get conn-1=err:PermissionDenied", refused[0], "a reference that was revoked while the source worked")
	require.EqualValues(t, 3, h.service.releases.Load(), "the SDK was not asked to give back a lease that was never returned to it")
	given, most = book.givenBack()
	require.Equal(t, 4, given, "the registry gave it back itself")
	require.Equal(t, 1, most)
	require.Equal(t, given, book.givenBackIntact(), "each of the four as the source made it: the registry and the SDK wipe nothing")
	require.True(t, allZero(book.material(4)), "and the source wiped it")
	leases := book.made()
	require.Equal(t, 5, leases, "five leases were made in all: four were given back, and one failed")
}

// spendBudget leaves the plugin no crash to spend within the window of its budget.
func (c *attachChain) spendBudget() {
	c.t.Helper()
	checker := c.pm.healthChecker
	require.NotNil(c.t, checker, "the chain is recoverable")
	checker.mu.Lock()
	defer checker.mu.Unlock()
	checker.crashBudgets[credentialPluginID] = &crashBudget{count: maxTotalCrashes, windowStart: time.Now()}
}

// A plugin whose process is killed has its bind lost, and the controller reports the crash through its callback as soon as it
// finds the plugin gone: the two come within moments of each other, in either order. The plugin is recovered once, as a new
// process with a new bind, and the crash is counted and told once. (The orders are staged one at a time below, and this is
// the run that lets the schedule choose.)
func TestAPluginWhoseProcessIsKilledIsRecoveredOnceWhenItsLostBindAndTheControllersReportComeTogether(t *testing.T) {
	c := newUnloadedAttachChain(t, credential.PluginID, "resource")
	c.recoverable()
	c.quickRecovery()
	c.load()
	requireBindWatchers(t, c.pm, 1, "the bound process has a goroutine that waits for its bind")
	c.adopt()
	c.bind("conn-1", onAPI("cred-1"))
	require.NoError(t, c.start("conn-1"))
	before := requireBoundCredential(t, c.pm, credentialPluginID)
	from := len(c.events.getEvents())

	c.kill()
	reported := make(chan struct{})
	go func() {
		defer close(reported)
		c.pm.reportCrash(credentialPluginID)
	}()
	c.awaitRecovered(from)
	receive(t, reported, "the controller's report to be answered")
	c.awaitQuiet()

	trace := c.lifecycleTrace(from)
	requireCrashPhases(t, trace)
	require.Equal(t, 1, countOf(trace, EventCrash), "the crash was told to the window once: %v", trace)
	require.Equal(t, 1, countOf(trace, "plugin/unloaded crashed"), "and the plugin was taken away from it once: %v", trace)
	require.Equal(t, 1, c.crashesCharged(), "and counted against the budget once")
	require.Len(t, pidsIn(t, c.pids), 2, "the plugin was started again once")
	after := requireBoundCredential(t, c.pm, credentialPluginID)
	require.NotEqual(t, before.generation, after.generation, "with a bind of its own")
	requireBindWatchers(t, c.pm, 1, "the goroutine that waited for the lost bind ended, and the new process has its own")
}

// countOf is how many times the trace holds the step.
func countOf(trace []string, step string) int {
	count := 0
	for _, seen := range trace {
		if seen == step {
			count++
		}
	}
	return count
}

// The controller's report comes after the lost bind has been handed to recovery, which is waiting for the plugin's lifecycle
// lock behind a reload, say: the report is the same crash, and is not handled again. The plugin is recovered once.
func TestTheControllersReportOfAKilledPluginIsNotASecondCrashWhenTheLostBindIsHandedOverFirst(t *testing.T) {
	c := newUnloadedAttachChain(t, credential.PluginID, "resource")
	c.recoverable()
	c.quickRecovery()
	c.load()
	c.adopt()
	lock := c.pm.pluginOpsLock(credentialPluginID)
	lock.Lock()
	release := sync.OnceFunc(lock.Unlock)
	defer release()
	from := len(c.events.getEvents())

	c.kill()
	require.Eventually(t, func() bool {
		_, bound := boundCredentialOf(c.pm, credentialPluginID)
		return !bound
	}, 30*time.Second, time.Millisecond, "the host found the bind lost")
	reported := make(chan struct{})
	go func() {
		defer close(reported)
		c.pm.reportCrash(credentialPluginID)
	}()
	receive(t, reported, "the report of the crash, which is the crash that the host is recovering")

	require.Zero(t, c.crashesCharged(), "the report was not a crash of its own")
	require.Equal(t, lifecycle.PhaseRunning, c.record().phase, "and the recovery has not begun, for it waits for the lock")
	release()
	c.awaitRecovered(from)
	c.awaitQuiet()
	require.Equal(t, 1, c.crashesCharged())
	require.Len(t, pidsIn(t, c.pids), 2)
	requireCrashPhases(t, c.lifecycleTrace(from))
}

// The controller's report comes first, while the process still runs: the crash handling retires the bind, and the goroutine
// that waits for it finds that the host ended it.
func TestTheLostBindOfAPluginTheControllerReportedFirstIsNotAnotherCrash(t *testing.T) {
	c := newUnloadedAttachChain(t, credential.PluginID, "resource")
	c.recoverable()
	c.quickRecovery()
	c.load()
	requireBindWatchers(t, c.pm, 1, "the bound process has a goroutine that waits for its bind")
	c.adopt()
	from := len(c.events.getEvents())

	c.pm.reportCrash(credentialPluginID)
	c.awaitQuiet()

	require.Equal(t, 1, c.crashesCharged(), "the crash was counted once")
	trace := c.lifecycleTrace(from)
	requireCrashPhases(t, trace)
	require.Equal(t, 1, countOf(trace, "plugin/unloaded crashed"), "and told once: %v", trace)
	require.Len(t, pidsIn(t, c.pids), 2, "the plugin was started again once")
	requireBindWatchers(t, c.pm, 1, "the goroutine that waited for the first bind ended, and the new process has its own")
}

// A stop, a reload, an unload and a shutdown of a plugin that runs retire its bind, which the SDK tells the goroutine that
// waits for it: the host ended it, so the plugin is not recovered. It has the health checker that would recover it.
func TestAHostRetirementOfTheBindOfARunningPluginMakesNoRecovery(t *testing.T) {
	for name, retire := range map[string]struct {
		do       func(*attachChain)
		watchers int
	}{
		"the plugin is stopped":  {func(c *attachChain) { require.NoError(t, c.pm.stopPlugin(c.pm.records[credentialPluginID])) }, 0},
		"the plugin is unloaded": {func(c *attachChain) { require.NoError(t, c.pm.UnloadPlugin(credentialPluginID)) }, 0},
		"the host is shut down":  {func(c *attachChain) { c.pm.Shutdown() }, 0},
		"the plugin is reloaded": {func(c *attachChain) {
			_, err := c.pm.ReloadPlugin(credentialPluginID)
			require.NoError(t, err)
		}, 1},
	} {
		t.Run(name, func(t *testing.T) {
			c := newUnloadedAttachChain(t, credential.PluginID, "resource")
			c.recoverable()
			c.quickRecovery()
			c.load()
			requireBindWatchers(t, c.pm, 1, "the bound process has a goroutine that waits for its bind")
			from := len(c.events.getEvents())

			retire.do(c)

			requireBindWatchers(t, c.pm, retire.watchers, "the goroutine that waited for the bind ended")
			c.awaitQuiet()
			require.Zero(t, c.crashesCharged(), "no crash was counted")
			trace := c.lifecycleTrace(from)
			require.Zero(t, countOf(trace, EventCrash), "and none told: %v", trace)
			require.Zero(t, countOf(trace, EventRecovered), "nor any recovery: %v", trace)
		})
	}
}

// A plugin whose bind is lost and whose recovery has no crash left to spend is left as the recovery of a crash leaves a plugin
// whose process the health probe found unhealthy while it ran: failed, with the reason the recovery gave up for, the process
// that is still running left to its owner's retry, no process started and the window told that the recovery failed.
func TestAPluginWhoseBindWasLostAndWhoseCrashBudgetIsSpentIsLeftAsAFailedProbeLeavesIt(t *testing.T) {
	type left struct {
		phase     lifecycle.PluginPhase
		lastError string
		running   bool
		started   int
		told      int
	}
	leftBy := func(c *attachChain, from int) left {
		record := c.record()
		return left{
			phase: record.phase, lastError: record.lastError, running: record.backend != nil && !record.backend.Exited(),
			started: len(pidsIn(c.t, c.pids)),
			told:    countOf(c.lifecycleTrace(from), EventCrashRecoveryFailed),
		}
	}
	setup := func(t *testing.T) (*attachChain, int) {
		c := newUnloadedAttachChain(t, credential.PluginID, "resource")
		c.recoverable()
		c.quickRecovery()
		c.load()
		c.adopt()
		c.bind(credentialCloseBindConnection, onAPI("cred-1"))
		require.NoError(t, c.start(credentialCloseBindConnection))
		c.spendBudget()
		return c, len(c.events.getEvents())
	}
	var probed, lost left
	t.Run("the process is found unhealthy", func(t *testing.T) {
		c, from := setup(t)
		record := c.pm.records[credentialPluginID]

		c.pm.handleProbedCrash(credentialPluginID, record, record.Backend)
		c.awaitQuiet()

		probed = leftBy(c, from)
	})
	t.Run("its bind is lost", func(t *testing.T) {
		c, from := setup(t)

		_, err := c.ctrl.CheckConnection(c.hostContext(), credentialPluginID, credentialCloseBindConnection)
		require.NoError(t, err)
		// What the plugin is left as is read when the recovery is over, whatever it came to: a recovery that does not give up
		// leaves a plugin that runs again, which the assertions below say, where waiting for a plugin that failed would wait
		// for one that never does.
		c.awaitHandedToRecovery(from)
		c.awaitQuiet()

		lost = leftBy(c, from)
		require.Equal(t, lifecycle.PhaseFailed, lost.phase, "the recovery gave up, for the crash budget of the plugin was spent")
		require.Equal(t, 1, lost.started, "and it started no other process")
		_, bound := boundCredentialOf(c.pm, credentialPluginID)
		require.False(t, bound, "its bind was ended")
		asked := len(c.plugin())
		requireCode(t, "UNAUTHORIZED", c.start("conn-1"))
		require.Len(t, c.plugin(), asked, "a start of a connection of the plugin it was left as is refused by the host, whose provider is not asked")
	})
	if t.Failed() {
		return
	}

	require.Equal(t, probed, lost, "the plugin is left as the existing recovery leaves a plugin it could not recover")
	require.Equal(t, left{
		phase: lifecycle.PhaseFailed, lastError: "plugin keeps crashing (crash budget exhausted)", running: true, started: 1, told: 1,
	}, lost)
}

// askedSources is the manager's credential hook with a record of what the controller asked of it, in order, and of what each
// attach was answered. after, when set, runs when the first question has been answered and before the controller goes on, which
// is where a test makes something happen between the question and the attach.
type askedSources struct {
	resource.CredentialSources
	mu      sync.Mutex
	asked   []string
	answers []error
	after   func(holds bool)
}

func (a *askedSources) HoldsCredentialSources(plugin string) bool {
	holds := a.CredentialSources.HoldsCredentialSources(plugin)
	a.mu.Lock()
	a.asked = append(a.asked, fmt.Sprintf("holds %s %t", plugin, holds))
	after := a.after
	a.mu.Unlock()
	if after != nil {
		after(holds)
	}
	return holds
}

func (a *askedSources) AttachCredentialSources(ctx context.Context, plugin, connection string, epoch uint64) error {
	err := a.CredentialSources.AttachCredentialSources(ctx, plugin, connection, epoch)
	a.mu.Lock()
	a.asked = append(a.asked, fmt.Sprintf("attach %s %s", plugin, connection))
	a.answers = append(a.answers, err)
	a.mu.Unlock()
	return err
}

func (a *askedSources) calls() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]string(nil), a.asked...)
}

// holdTheRecovery holds the lifecycle lock of the plugin, which the recovery of a plugin waits for, so that a plugin whose bind
// was lost stays as the loss left it for as long as the test needs. It returns what gives the lock back.
func (c *attachChain) holdTheRecovery() func() {
	c.t.Helper()
	lock := c.pm.pluginOpsLock(credentialPluginID)
	lock.Lock()
	release := sync.OnceFunc(lock.Unlock)
	c.t.Cleanup(release)
	return release
}

// loseTheBind has the plugin close its side of the bind, as a plugin that loses its callback connection does, and waits until
// the host has found it out: the bind has left the holder. It asks the plugin's provider itself and not through the
// controller, so that it can be done in the middle of a start.
func (c *attachChain) loseTheBind() {
	c.t.Helper()
	_, err := c.provider().CheckConnection(c.hostContext(), credentialCloseBindConnection)
	require.NoError(c.t, err)
	require.Eventually(c.t, func() bool {
		_, bound := boundCredentialOf(c.pm, credentialPluginID)
		return !bound
	}, 30*time.Second, time.Millisecond, "the host found the bind lost")
}

// A plugin whose bind was lost runs on without it until the host has recovered it, and a start of one of its connections in
// the meantime fails at the host: the attach refuses it with the class of a connection that has no credential, and the
// provider of the plugin is not asked. What decides it is what the manifest of the plugin declares, which the loss does not
// change, and not whether the holder has a bind. A connection that nobody listed is still the provider's to answer. The
// recovery is held back by the plugin's lifecycle lock, so that the plugin is as the loss left it for as long as the test
// looks; once it is recovered, the first start attaches a set to its new bind and goes on to the provider.
func TestAStartOfAPluginWhoseBindWasLostFailsAtTheHostUntilItIsRecoveredAndNeverReachesItsProvider(t *testing.T) {
	c := newUnloadedAttachChain(t, credential.PluginID, "resource")
	c.recoverable()
	c.quickRecovery()
	c.load()
	c.adopt()
	c.bind("conn-1", onAPI("cred-1"))
	c.bind(credentialCloseBindConnection, onAPI("cred-1"))
	require.NoError(t, c.start(credentialCloseBindConnection))
	from := len(c.events.getEvents())
	release := c.holdTheRecovery()

	c.loseTheBind()
	asked, attached := len(c.plugin()), len(c.observer.attaches())

	requireCode(t, "UNAUTHORIZED", c.start("conn-1"))
	require.Len(t, c.plugin(), asked, "the provider of the plugin was not asked to start the connection")
	require.Len(t, c.observer.attaches(), attached, "and the plugin was not asked to take a set")
	requireCode(t, "NOT_FOUND", c.start("ghost"))
	require.Len(t, c.plugin(), asked, "a connection that nobody listed is answered by the provider, which creates no client for it")

	release()
	c.awaitRecovered(from)
	c.awaitQuiet()
	c.adopt()
	require.NoError(t, c.start("conn-1"))
	// The connection that was on when the bind was lost comes back by itself with the plugin, before or after this start.
	sets := slices.DeleteFunc(c.observer.attaches(), func(set credentialAttached) bool { return set.connection != "conn-1" })
	require.Len(t, sets, 1, "the first start after the recovery attaches a set to the new bind")
	require.Contains(t, c.plugin(), "conn-1=ok", "and goes on to the provider, which finds its source in it")
}

// A start that has been told that its plugin holds sources, and whose plugin then loses its bind before the attach, fails at
// the attach all the same: the attach does not take the plugin that has no bind for one that needs nothing attached. The
// provider is not asked.
func TestAStartThatPassedTheCheckOfItsPluginAndThenLosesTheBindFailsAtTheAttach(t *testing.T) {
	c := newUnloadedAttachChain(t, credential.PluginID, "resource")
	c.recoverable()
	c.quickRecovery()
	c.load()
	c.adopt()
	c.bind("conn-1", onAPI("cred-1"))
	c.bind(credentialCloseBindConnection, onAPI("cred-1"))
	require.NoError(t, c.start(credentialCloseBindConnection))
	asked := len(c.plugin())
	from := len(c.events.getEvents())
	release := c.holdTheRecovery()
	var once sync.Once
	hook := &askedSources{CredentialSources: c.pm}
	hook.after = func(holds bool) {
		if holds {
			once.Do(c.loseTheBind)
		}
	}
	c.setHook(hook)

	requireCode(t, "UNAUTHORIZED", c.start("conn-1"))

	require.Equal(t, []string{"holds credbind true", "attach credbind conn-1"}, hook.calls(), "the plugin held sources when it was asked, and was attached none")
	require.Equal(t, resource.ErrCredentialRequired, hook.answers[0], "the attach refused the start")
	require.Len(t, c.plugin(), asked, "and the provider of the plugin was not asked to start the connection")
	release()
	c.awaitRecovered(from)
	c.awaitQuiet()
}

// A plugin whose manifest does not declare the capability has no bind, and is not held to any: a start of it is asked one
// question, which says that it holds no sources, and goes on to the provider as it did before the host could bind a plugin, no
// matter how many starts there are. Nothing is attached, and the host dispenses nothing.
func TestAStartOfAPluginThatDoesNotDeclareTheCapabilityIsAskedOneQuestionAndGoesToItsProvider(t *testing.T) {
	c := newUnloadedAttachChain(t, "resource")
	hook := &askedSources{CredentialSources: c.pm}
	c.setHook(hook)
	c.load()

	requireCode(t, "UNAUTHORIZED", c.start("conn-1"))
	requireCode(t, "UNAUTHORIZED", c.start("conn-2"))

	require.Equal(t, []string{"holds credbind false", "holds credbind false"}, hook.calls(), "each start was asked one question, and nothing was attached")
	require.Equal(t, []string{"conn-1=err:credential-required", "conn-2=err:credential-required"}, c.plugin(),
		"and each reached the provider, which had no source to find")
	_, bound := boundCredentialOf(c.pm, credentialPluginID)
	require.False(t, bound)
}

// startingInsideItsStart is the resource controller with a start of a connection added to its OnPluginStart, once the
// controller has started the plugin: where the controller schedules the automatic starts of the connections of a plugin, and
// before the manager has stored the record of the plugin, which it does when the load is done.
type startingInsideItsStart struct {
	plugintypes.LifecycleController
	issue func()
}

func (s startingInsideItsStart) OnPluginStart(id string, meta config.PluginMeta, backend plugintypes.PluginBackend) error {
	if err := s.LifecycleController.OnPluginStart(id, meta, backend); err != nil {
		return err
	}
	s.issue()
	return nil
}

// A start that is issued while the load of a bound plugin is finishing is attached its sources, as one at any other time is.
// The manager stores the record of a plugin when its load is done, after the controllers have started it, and the controller
// issues the automatic starts of the connections of a plugin from its start: such a start finds the plugin bound and with no
// record, and what decides it is the bind the load made, and not what the manifest in a record declares. The plugin
// acknowledges the set and then creates its client, which finds its source in it, as it does for every start.
func TestAStartIssuedWhileTheLoadOfABoundPluginIsFinishingIsAttachedItsSourcesAndSucceeds(t *testing.T) {
	c := newUnloadedAttachChain(t, credential.PluginID, "resource")
	hook := &askedSources{CredentialSources: c.pm}
	c.setHook(hook)
	c.bind("conn-1", onAPI("cred-1"))
	var window struct {
		recorded, bound bool
		started         error
	}
	c.pm.connfullControllers[capability.Resource] = startingInsideItsStart{LifecycleController: c.ctrl, issue: func() {
		c.pm.recordsMu.RLock()
		_, window.recorded = c.pm.records[credentialPluginID]
		c.pm.recordsMu.RUnlock()
		_, window.bound = boundCredentialOf(c.pm, credentialPluginID)
		c.adopt()
		c.observer.arrange(c.acknowledge)
		window.started = c.start("conn-1")
	}}

	c.load()

	require.False(t, window.recorded, "the start was issued before the manager stored the record of the plugin")
	require.True(t, window.bound, "and the plugin was bound by then")
	require.NoError(t, window.started, "the start was attached its sources, and the provider found its source")
	require.Equal(t, []string{"holds credbind true", "attach credbind conn-1"}, hook.calls(), "the plugin held sources when it was asked, and was attached its set")
	require.NoError(t, hook.answers[0])
	require.Len(t, c.observer.attaches(), 1)
	require.Equal(t, []string{"acknowledged conn-1 1", "conn-1=ok"}, c.plugin(),
		"the plugin acknowledged the set, and then created its client, which found its source in it")
}
