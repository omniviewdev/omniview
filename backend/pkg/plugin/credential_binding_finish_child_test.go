package plugin

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/credentialhost"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
)

// What a connection runs on after the caller of a change that applies to it gave up, with the real controller and a real plugin
// process: the goroutine that makes the table of the change (finishLater) starts nothing; a start that begins after the caller was told
// that the change is saved waits for that goroutine, and runs on the change; and a caller that asks again for the change to apply now
// has a connection that runs on another set than the table binds started again, and no other.

// awaitLanding waits for the changes whose callers gave up to be made to the table, and fails when they are not.
func awaitLanding(t *testing.T, b *credentialBinds) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		b.landing.Wait()
		close(done)
	}()
	receive(t, done, "the change whose caller gave up to be made to the table")
}

// waiting is how many goroutines wait in a select inside each of some functions, by the name of the function as a stack has it.
type waiting map[string]int

// waitersIn counts the goroutines that wait in a select inside each of the functions.
func waitersIn(inside ...string) waiting {
	counts := make(waiting, len(inside))
	for _, frame := range inside {
		counts[frame] = 0
	}
	for _, block := range goroutineBlocks() {
		header, _, _ := strings.Cut(block, "\n")
		if !strings.Contains(header, "[select") {
			continue
		}
		for _, frame := range inside {
			if strings.Contains(block, frame) {
				counts[frame]++
			}
		}
	}
	return counts
}

// awaitMoreWaiters waits until more goroutines wait inside one of the functions than did when before was counted, and returns that
// function. The goroutine that is waited for is started after before was counted.
func awaitMoreWaiters(t *testing.T, before waiting) string {
	t.Helper()
	frames := make([]string, 0, len(before))
	for frame := range before {
		frames = append(frames, frame)
	}
	var found string
	require.Eventually(t, func() bool {
		after := waitersIn(frames...)
		for _, frame := range frames {
			if after[frame] > before[frame] {
				found = frame
				return true
			}
		}
		return false
	}, 30*time.Second, time.Millisecond, "a goroutine started to wait")
	return found
}

// heldFinisher is the controller's ordering of a change with the call of the goroutine that finishes a change for a caller that gave up
// held until a test lets it go: that call is the one whose context does not end. Every other call goes through.
type heldFinisher struct {
	connectionCredentialChanges
	held  chan struct{}
	let   chan struct{}
	once  sync.Once
	freed sync.Once
}

func newHeldFinisher(next connectionCredentialChanges) *heldFinisher {
	return &heldFinisher{connectionCredentialChanges: next, held: make(chan struct{}), let: make(chan struct{})}
}

func (h *heldFinisher) ChangeConnectionCredentials(
	ctx context.Context, pluginID, connectionID string, change func(context.Context) error,
) (bool, error) {
	if ctx.Done() == nil {
		h.once.Do(func() { close(h.held) })
		<-h.let
	}
	return h.connectionCredentialChanges.ChangeConnectionCredentials(ctx, pluginID, connectionID, change)
}

func (h *heldFinisher) release() { h.freed.Do(func() { close(h.let) }) }

// abandonedChange is a chain whose plugin runs conn-1 on the first of two credentials, with a start of conn-1 that holds its registration,
// a change of conn-1 to the second credential whose caller gave up while it waited for that registration, and the goroutine that
// finishes the change held where it asks for the registration of its own.
type abandonedChange struct {
	*bindingChain
	one, two credentialhost.CredentialID
	held     *heldStarts
	finisher *heldFinisher
	s1       chan error
}

func newAbandonedChange(t *testing.T, apply BindingApply) *abandonedChange {
	t.Helper()
	c := newLoadedBindingChain(t, true)
	a := &abandonedChange{bindingChain: c, s1: make(chan error, 1)}
	a.one, a.two = c.enter("secret-1"), c.enter("secret-2")
	c.set("conn-1", a.one)
	require.NoError(t, c.start("conn-1"))
	require.Equal(t, "ok:1:"+digestOf("secret-1"), c.check("conn-1"), "the connection runs on the first credential")
	a.finisher = newHeldFinisher(c.pm.credentialBinds.changes)
	waits := &changeNoted{connectionCredentialChanges: a.finisher, asked: make(chan string, 4)}
	c.pm.credentialBinds.changes = waits
	a.held = holdStarts(c, "conn-1")
	t.Cleanup(a.finisher.release)
	go func() { a.s1 <- a.start("conn-1") }()
	receive(t, a.held.parked, "a start of the connection to be held, holding its registration")

	ctx, giveUp := context.WithCancel(c.hostContext())
	answered := make(chan changeAnswer, 1)
	go func() {
		outcome, err := c.pm.SetCredentialBinding(ctx, credentialPluginID, "conn-1", api, a.two, apply)
		answered <- changeAnswer{outcome, err}
	}()
	receive(t, waits.asked, "the change to be in the records and ask for the registration of its connection")
	giveUp()
	got := receive(t, answered, "the change whose caller gave up")
	require.ErrorIs(t, got.err, context.Canceled, "the caller is told that it gave up")
	require.Equal(t, BindingOutcome{Applied: BindingSavedForNextStart, Restart: nil}, got.outcome, "and that the change is saved")
	receive(t, a.finisher.held, "the goroutine that finishes the change to ask for the registration of its connection")
	return a
}

// letGo lets the start that held the registration go on, and then the goroutine that finishes the change, and waits for the table to be
// made.
func (a *abandonedChange) letGo() {
	a.t.Helper()
	a.held.release()
	require.NoError(a.t, receive(a.t, a.s1, "the start that held the registration"))
	a.finisher.release()
	awaitLanding(a.t, &a.pm.credentialBinds)
}

// A start that begins after the caller of a change was told that it is saved waits for the goroutine that makes the table of the change,
// with its own context, and runs on the change: it is not attached the binding that the table still had. A start of another connection
// is not held up by it, and a start that began before the answer ran on what the connection was bound to.
func TestAStartThatBeginsAfterTheCallerOfAChangeWasToldItIsSavedWaitsForTheChangeAndRunsOnIt(t *testing.T) {
	a := newAbandonedChange(t, BindingApplyAtNextStart)
	require.NoError(t, a.start("conn-3"), "a start of another connection of the plugin is not held up by the change")

	// A start whose context ends while it waits leaves with it, and starts nothing.
	ctx, cancel := context.WithCancel(a.hostContext())
	t.Cleanup(cancel)
	before := waitersIn("(*pluginManager).LoadCredentialBindings", "(*connectionLife).beginConnectionCall")
	left := make(chan error, 1)
	go func() { left <- startUnder(ctx, a.bindingChain, "conn-1") }()
	require.Equal(t, "(*pluginManager).LoadCredentialBindings", awaitMoreWaiters(t, before),
		"a start of the connection waits for the change before it reads the bindings")
	cancel()
	require.ErrorIs(t, receive(t, left, "the start whose context ended"), context.Canceled)
	require.Equal(t, 1, clientsOf(a.plugin(), "conn-1"), "and nothing was started for it")

	// A start that has no deadline waits for the change, whatever the start that holds the registration does.
	before = waitersIn("(*pluginManager).LoadCredentialBindings", "(*connectionLife).beginConnectionCall")
	second := make(chan error, 1)
	go func() { second <- a.start("conn-1") }()
	require.Equal(t, "(*pluginManager).LoadCredentialBindings", awaitMoreWaiters(t, before),
		"a start of the connection waits for the change before it reads the bindings")
	a.held.release()
	require.NoError(t, receive(t, a.s1, "the start that held the registration"), "the start that began before the answer is through")
	require.Empty(t, second, "the start that began after it is not: it waits for the change")
	require.Equal(t, 1, clientsOf(a.plugin(), "conn-1"), "and the connection is as it was")
	a.finisher.release()

	require.NoError(t, receive(t, second, "the start that waited for the change"))
	awaitLanding(t, &a.pm.credentialBinds)
	require.Equal(t, "ok:1:"+digestOf("secret-2"), a.check("conn-1"), "it runs on the binding that its caller was told was saved")
	require.Equal(t, 2, clientsOf(a.plugin(), "conn-1"), "on a client of its own")
}

// The goroutine that makes the table of a change for a caller that gave up never starts the connection again, whatever the caller asked
// for: the connection runs on what it ran on. A caller that asks again for the change to apply now is not told that nothing is to be done:
// the connection is started again when it runs on another set than the table binds, once, and only when it does; the outcome says which.
func TestARetryOfAChangeThatAppliesNowStartsAConnectionThatRunsOnAnotherSetThanTheTableBindsAndNoOther(t *testing.T) {
	a := newAbandonedChange(t, BindingApplyNow)
	a.letGo()

	require.Equal(t, map[string]credentialhost.CredentialID{api: a.two}, a.pm.credentialBinds.boundTo(credentialPluginID, "conn-1"),
		"the table has the change")
	require.Equal(t, 1, clientsOf(a.plugin(), "conn-1"), "the connection was not started again for a caller that left")
	require.Equal(t, "ok:1:"+digestOf("secret-1"), a.check("conn-1"), "and it uses the first secret still")

	ctx := a.hostContext()
	change := func(id credentialhost.CredentialID, apply BindingApply) BindingOutcome {
		outcome, err := a.pm.SetCredentialBinding(ctx, credentialPluginID, "conn-1", api, id, apply)
		require.NoError(t, err)
		return outcome
	}
	require.Equal(t, BindingUnchanged, change(a.two, BindingApplyAtNextStart).Applied, "asked to wait for the next start, it is unchanged")
	require.Equal(t, 1, clientsOf(a.plugin(), "conn-1"), "and nothing is started")

	got := change(a.two, BindingApplyNow)
	require.Equal(t, BindingRestarted, got.Applied, "asked to apply now, the connection that runs on the other set is started again")
	require.NoError(t, got.Restart)
	require.Equal(t, 2, clientsOf(a.plugin(), "conn-1"))
	require.Equal(t, "ok:1:"+digestOf("secret-2"), a.check("conn-1"), "on the set that the table binds")

	require.Equal(t, BindingUnchanged, change(a.two, BindingApplyNow).Applied, "and once it runs on that set, asking again changes nothing")
	require.Equal(t, 2, clientsOf(a.plugin(), "conn-1"))

	require.Equal(t, BindingSavedForNextStart, change(a.one, BindingApplyAtNextStart).Applied, "a binding that is saved for the next start")
	require.NoError(t, a.stop("conn-1"))
	require.Equal(t, BindingUnchanged, change(a.one, BindingApplyNow).Applied, "is not applied to a connection that was stopped")
	require.Equal(t, 2, clientsOf(a.plugin(), "conn-1"), "which is left for its next start")
}

// A start made from inside a call of its own connection, with the mark of that call (resource.WithinConnectionCall, which the host's
// callback servers set), does not wait for the goroutine that makes the table of an abandoned change: that goroutine waits for the
// registration that the call holds, so the wait could end only with the start's context. The controller refuses such a start at once, as
// it does when no change is pending.
func TestAStartMadeFromInsideACallOfItsOwnConnectionIsRefusedAtOnceWhileTheTableOfAChangeIsBeingMade(t *testing.T) {
	a := newAbandonedChange(t, BindingApplyAtNextStart)
	inside := resource.WithinConnectionCall(a.hostContext(), credentialPluginID, "conn-1")
	refused := make(chan error, 1)
	go func() { refused <- startUnder(inside, a.bindingChain, "conn-1") }()

	err := receive(t, refused, "the start made from inside a call of its own connection")

	require.ErrorContains(t, err, "so it can never finish", "it is refused as a start that waits for itself, and does not wait")
	a.letGo()
	require.Equal(t, map[string]credentialhost.CredentialID{api: a.two}, a.pm.credentialBinds.boundTo(credentialPluginID, "conn-1"),
		"and the change is made to the table all the same")
}
