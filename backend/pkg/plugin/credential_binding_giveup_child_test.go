package plugin

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/credentialhost"
)

// A change of a binding whose caller gives up while it waits for the registration of its connection, with the real controller and a
// real plugin process that falls back to what it finds itself, so that a start of a connection that is bound to nothing is a start
// that goes through: the starts that are inside their registration, the ones that loaded the bindings of the connection and wait for
// the registration, and the ones of the plugin's other connections.

// loadNoted is the controller's hook with a note of each start whose bindings of its connection were loaded, which the controller
// does before it registers the start.
type loadNoted struct {
	*bindingHook
	loaded chan string
}

func (l *loadNoted) LoadCredentialBindings(ctx context.Context, pluginID, connectionID string) error {
	err := l.bindingHook.LoadCredentialBindings(ctx, pluginID, connectionID)
	l.loaded <- connectionID
	return err
}

// changeNoted is the controller's ordering of a change, with a note of each change that asks for the registration of its connection:
// the change is in the records by then.
type changeNoted struct {
	connectionCredentialChanges
	asked chan string
}

func (c *changeNoted) ChangeConnectionCredentials(
	ctx context.Context, pluginID, connectionID string, change func(context.Context) error,
) (bool, error) {
	c.asked <- connectionID
	return c.connectionCredentialChanges.ChangeConnectionCredentials(ctx, pluginID, connectionID, change)
}

// heldStarts holds the first start of each connection it is given between the question that the controller asks the manager and the
// attach that follows it, which is where a start holds the registration of its connection and has read what the connection is bound to.
type heldStarts struct {
	parked chan string
	gates  map[string]chan struct{}
	once   map[string]*sync.Once
	freed  sync.Once
}

func holdStarts(c *bindingChain, connections ...string) *heldStarts {
	h := &heldStarts{parked: make(chan string, len(connections)), gates: make(map[string]chan struct{}), once: make(map[string]*sync.Once)}
	for _, connection := range connections {
		h.gates[connection], h.once[connection] = make(chan struct{}), &sync.Once{}
	}
	c.questions.afterTheQuestion(func(connection string) {
		once, gate := h.once[connection], h.gates[connection]
		if once == nil {
			return
		}
		once.Do(func() {
			h.parked <- connection
			<-gate
		})
	})
	c.t.Cleanup(h.release)
	return h
}

// release lets every start go that is held, and every later one.
func (h *heldStarts) release() {
	h.freed.Do(func() {
		for _, gate := range h.gates {
			close(gate)
		}
	})
}

type startAnswer struct {
	connection string
	err        error
}

type changeAnswer struct {
	outcome BindingOutcome
	err     error
}

// clientsOf is how many clients the plugin made for the connection, as it wrote them down, whatever they ran on.
func clientsOf(made []string, connection string) int {
	n := 0
	for _, line := range made {
		if strings.HasPrefix(line, connection+"=") {
			n++
		}
	}
	return n
}

// heldChain is a loaded chain whose plugin runs conn-1 and conn-2, both bound to the first of two credentials, with a start of each of
// conn-1, conn-2 and conn-3 held where it holds its registration, and one more start of conn-1 that has loaded its bindings and
// waits for the registration that the first holds. The goroutine that finishes a change whose caller gave up is held until the starts
// are through (finish), so that the start that waits for the registration is the first to have it, whichever of the two the hand-off of
// the registration would wake, and the table does not change under it.
type heldChain struct {
	*bindingChain
	one, two credentialhost.CredentialID
	held     *heldStarts
	waiting  *changeNoted
	finisher *heldFinisher
	finished chan startAnswer
}

func newHeldChain(t *testing.T) *heldChain {
	t.Helper()
	c := newLoadedBindingChain(t, true)
	h := &heldChain{bindingChain: c, finished: make(chan startAnswer, 4)}
	h.one, h.two = c.enter("secret-1"), c.enter("secret-2")
	c.set("conn-1", h.one)
	c.set("conn-2", h.one)
	require.NoError(t, c.start("conn-1"))
	require.NoError(t, c.start("conn-2"))
	loads := &loadNoted{bindingHook: c.questions, loaded: make(chan string, 8)}
	c.setHook(loads)
	h.finisher = newHeldFinisher(c.pm.credentialBinds.changes)
	t.Cleanup(h.finisher.release)
	h.waiting = &changeNoted{connectionCredentialChanges: h.finisher, asked: make(chan string, 4)}
	c.pm.credentialBinds.changes = h.waiting
	h.held = holdStarts(c, "conn-1", "conn-2", "conn-3")
	for _, connection := range []string{"conn-1", "conn-2", "conn-3"} {
		h.startAsync(connection)
	}
	for range 3 {
		receive(t, h.held.parked, "a start to be held between its question and its attach")
	}
	before := waitersIn("(*connectionLife).beginConnectionCall")
	h.startAsync("conn-1")
	for range 4 {
		receive(t, loads.loaded, "a start to have loaded the bindings of its connection")
	}
	awaitMoreWaiters(t, before)
	return h
}

func (h *heldChain) startAsync(connection string) {
	go func() { h.finished <- startAnswer{connection, h.start(connection)} }()
}

// changeAsync makes the change of conn-1 that binds the second credential to the slot, and returns once it is in the records and asks
// for the registration of its connection, which a start holds.
func (h *heldChain) changeAsync(ctx context.Context, apply BindingApply) <-chan changeAnswer {
	answered := make(chan changeAnswer, 1)
	go func() {
		outcome, err := h.pm.SetCredentialBinding(ctx, credentialPluginID, "conn-1", api, h.two, apply)
		answered <- changeAnswer{outcome, err}
	}()
	require.Equal(h.t, "conn-1", receive(h.t, h.waiting.asked, "the change to be in the records and ask for the registration of its connection"))
	return answered
}

// finish lets the held starts go and requires that every start that was made went through, and then lets the goroutine that finishes a
// change go.
func (h *heldChain) finish() {
	h.t.Helper()
	h.held.release()
	var failed []string
	for range 4 {
		got := receive(h.t, h.finished, "a start that was held")
		if got.err != nil {
			failed = append(failed, got.connection+": "+got.err.Error())
		}
	}
	h.finisher.release()
	require.Empty(h.t, failed, "the starts that the change failed")
}

// landed waits for the changes whose callers gave up to be made to the table.
func (h *heldChain) landed() {
	h.t.Helper()
	awaitLanding(h.t, &h.pm.credentialBinds)
}

// The caller of a change gives up while the change waits for the registration of its connection, which a start holds. The change is in
// the records, and is made to the table all the same, once the start has let go: the table says what the records say, a connection
// that runs goes on as it was, and the next start of it takes the change. The change never reaches a start: nothing is told to retry,
// whatever the start is (the one that holds the registration, one that waits for it, one of another connection) and whatever it asks.
func TestAChangeWhoseCallerGivesUpWhileItWaitsForItsConnectionIsMadeAllTheSameAndFailsNoStart(t *testing.T) {
	h := newHeldChain(t)
	ctx, giveUp := context.WithCancel(h.hostContext())
	answered := h.changeAsync(ctx, BindingApplyNow)

	giveUp()

	got := receive(t, answered, "the change whose caller gave up")
	require.ErrorIs(t, got.err, context.Canceled, "the caller is told that it gave up")
	require.Equal(t, BindingOutcome{Applied: BindingSavedForNextStart, Restart: nil}, got.outcome, "and that the change is saved, whatever it asked for")
	h.finish()
	h.landed()
	require.Equal(t, 1, clientsOf(h.plugin(), "conn-1"), "the connection of the change was not started again for a caller that left")
	require.Equal(t, "ok:1:"+digestOf("secret-1"), h.check("conn-1"), "and it uses the first secret still")

	require.Equal(t, h.boundTo("conn-1", h.two), h.bindings("conn-1"), "the records hold the change")
	require.Equal(t, map[string]credentialhost.CredentialID{api: h.two}, h.pm.credentialBinds.boundTo(credentialPluginID, "conn-1"),
		"and so does the table, which no read of the records had to put right")
	require.True(t, h.pm.credentialBinds.bindingsRead(credentialPluginID), "the plugin's bindings are still known")
	require.Equal(t, "ok:1:"+digestOf("secret-1"), h.check("conn-2"), "the connection whose binding never changed runs on what it was bound to")
	require.Equal(t, 1, clientsOf(h.plugin(), "conn-2"), "and was not started again")
	require.Equal(t, "ambient", h.check("conn-3"), "the connection that is bound to nothing was started as it always is")

	require.NoError(t, h.start("conn-1"), "the next start of the connection that was changed")
	require.Equal(t, "ok:1:"+digestOf("secret-2"), h.check("conn-1"), "takes the change that its caller gave up on")
}

// A change that is not given up on is made when the start that holds the registration has let go, and the connection of the change is
// started once more for it, as it is for any change that applies now: the start of that connection that came before it is neither
// failed nor told to come again, and no other connection of the plugin is started or told anything.
func TestAChangeThatIsAppliedWhileStartsAreHeldRestartsItsOwnConnectionOnceAndNoOther(t *testing.T) {
	h := newHeldChain(t)
	answered := h.changeAsync(h.hostContext(), BindingApplyNow)

	h.finish()

	got := receive(t, answered, "the change")
	require.NoError(t, got.err)
	require.Equal(t, BindingRestarted, got.outcome.Applied)
	require.NoError(t, got.outcome.Restart)
	require.Equal(t, 2, clientsOf(h.plugin(), "conn-1"), "the connection of the change was started once more, and not again")
	require.Equal(t, 1, clientsOf(h.plugin(), "conn-2"))
	require.Equal(t, 1, clientsOf(h.plugin(), "conn-3"))
	require.Equal(t, "ok:1:"+digestOf("secret-2"), h.check("conn-1"), "and runs on the new set")
	require.Equal(t, "ok:1:"+digestOf("secret-1"), h.check("conn-2"))
}
