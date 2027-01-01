package resource

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

// What the controller does for a plugin whose connections are bound to credentials (connection_life_credentials.go): a client of a
// connection that runs on sources that an attach replaces is stopped before the attach; a connection that the list lost is
// attached all the same when the host holds or binds sources for it; a load or a watch refresh judges the sources of a
// connection by what they were attached under, and not by a list that a failed load empties; and a start that the plugin
// fails as unauthorized on sources the host took for current drops them. The hook is the manager's, which these tests do
// not have: theirs keeps what the manager keeps of a connection, the epoch and the binding of the set it attached, and says
// what an attach would do from that.

// CredentialSourcesAttachment is the answer of the hook of every other test of the package: nothing is bound and nothing is
// on record, so that an attach sends the empty set, as it did before the controller asked.
func (*fakeCredentialSources) CredentialSourcesAttachment(string, string, uint64) CredentialAttachment {
	return CredentialAttachmentNone
}

// attachedSet is what bindingHook recorded of an attach the plugin acknowledged.
type attachedSet struct {
	epoch   uint64
	binding string
}

// bindingHook is the fake hook with the manager's own bookkeeping of what is bound and what was attached.
type bindingHook struct {
	*fakeCredentialSources
	bindMu sync.Mutex
	// binding is the credential each connection is bound to; none binds nothing.
	binding map[string]string
	// recorded is the set the hook has on record for a connection.
	recorded map[string]attachedSet
}

func (b *bindingHook) bind(connection, credential string) {
	b.bindMu.Lock()
	defer b.bindMu.Unlock()
	b.binding[connection] = credential
}

func (b *bindingHook) CredentialSourcesAttachment(_, connection string, epoch uint64) CredentialAttachment {
	b.bindMu.Lock()
	defer b.bindMu.Unlock()
	desired := b.binding[connection]
	held, attached := b.recorded[connection]
	switch {
	case attached && held == attachedSet{epoch: epoch, binding: desired}:
		if desired == "" {
			return CredentialAttachmentNone
		}
		return CredentialAttachmentCurrent
	case desired == "" && (!attached || held.binding == ""):
		return CredentialAttachmentNone
	default:
		return CredentialAttachmentReplaced
	}
}

func (b *bindingHook) AttachCredentialSources(ctx context.Context, plugin, connection string, epoch uint64) error {
	err := b.fakeCredentialSources.AttachCredentialSources(ctx, plugin, connection, epoch)
	b.bindMu.Lock()
	defer b.bindMu.Unlock()
	desired := b.binding[connection]
	switch held, attached := b.recorded[connection]; {
	case err != nil:
		delete(b.recorded, connection)
	case !attached || held != attachedSet{epoch: epoch, binding: desired}:
		b.recorded[connection] = attachedSet{epoch: epoch, binding: desired}
	}
	return err
}

func (b *bindingHook) RevokeCredentialSources(plugin string, connections []string) {
	b.fakeCredentialSources.RevokeCredentialSources(plugin, connections)
	b.bindMu.Lock()
	defer b.bindMu.Unlock()
	for _, id := range connections {
		delete(b.recorded, id)
	}
}

func (b *bindingHook) hasRecorded(connection string) bool {
	b.bindMu.Lock()
	defer b.bindMu.Unlock()
	_, attached := b.recorded[connection]
	return attached
}

// bindingHarness is the plugin "p1" with a hook that is bound as the manager is, whose provider says in the log what it is
// asked: the stop, the readiness and the start of a connection, and the hook says what it is asked beside it.
type bindingHarness struct {
	*hookHarness
	binds *bindingHook
}

func newBindingHarness(t *testing.T, listed ...types.Connection) *bindingHarness {
	t.Helper()
	h := &bindingHarness{hookHarness: newHookHarness(t, listed...)}
	h.binds = &bindingHook{
		fakeCredentialSources: h.hook, binding: make(map[string]string), recorded: make(map[string]attachedSet),
	}
	h.ctrl.SetCredentialSources(h.binds)
	h.base.StopConnectionFunc = func(_ context.Context, id string) (types.Connection, error) {
		h.log.add("stop " + id)
		return h.connection(id), nil
	}
	h.provider.statusFunc = func(_ context.Context, id string) (types.ConnectionStatus, error) {
		h.log.add("readiness " + id)
		h.mu.Lock()
		defer h.mu.Unlock()
		return types.ConnectionStatus{Status: h.readiness}, nil
	}
	return h
}

func (h *bindingHarness) lifecycleEpoch(id string) uint64 {
	h.ctrl.pluginsMu.RLock()
	defer h.ctrl.pluginsMu.RUnlock()
	return h.ctrl.plugins[failurePlugin].connectionLifecycleEpoch[id]
}

func (h *bindingHarness) sourceEpoch(id string) uint64 {
	h.ctrl.pluginsMu.RLock()
	defer h.ctrl.pluginsMu.RUnlock()
	return h.ctrl.plugins[failurePlugin].sourceEpoch[id]
}

// recordedConfig is the configuration the controller holds the sources of a connection as attached under.
func (h *bindingHarness) recordedConfig(id string) (types.Connection, bool) {
	h.ctrl.pluginsMu.RLock()
	defer h.ctrl.pluginsMu.RUnlock()
	config, ok := h.ctrl.plugins[failurePlugin].credentialConfigs[id]
	return config, ok
}

// takeLog is what happened since the last time it was asked, and forgets it.
func (h *bindingHarness) takeLog() []string {
	h.log.mu.Lock()
	defer h.log.mu.Unlock()
	taken := h.log.entries
	h.log.entries = nil
	return taken
}

// without is the entries of a log but those of the verbs named.
func without(log []string, verbs ...string) []string {
	var kept []string
	for _, entry := range log {
		if verb, _, _ := strings.Cut(entry, " "); !slices.Contains(verbs, verb) {
			kept = append(kept, entry)
		}
	}
	return kept
}

// unauthorized is the error a provider answers a start with when the plugin has no source for the client it makes.
func unauthorized() error { return resourcev2.NewError("UNAUTHORIZED", "") }

// startsAs makes the provider say in the log that it was asked to start a connection, and answer as answer says.
func (h *bindingHarness) startsAs(answer func(id string) (types.ConnectionStatus, error)) {
	h.setStart(func(_ context.Context, id string) (types.ConnectionStatus, error) {
		h.log.add("start " + id)
		return answer(id)
	})
}

// failsAs makes the provider fail every start with err.
func (h *bindingHarness) failsAs(err error) {
	h.startsAs(func(string) (types.ConnectionStatus, error) { return types.ConnectionStatus{}, err })
}

// answersAs makes the provider answer every start, without an error, with status.
func (h *bindingHarness) answersAs(status types.ConnectionStatusCode) {
	h.startsAs(func(id string) (types.ConnectionStatus, error) {
		connection := h.connection(id)
		return types.ConnectionStatus{Status: status, Connection: &connection}, nil
	})
}

// restoresStart makes the provider start every connection it is asked to again.
func (h *bindingHarness) restoresStart() {
	h.startsAs(func(id string) (types.ConnectionStatus, error) { return h.connected(id), nil })
}

// A start that has to replace the sources of a connection whose client runs stops that client first, through the stop of
// StopConnection, moves the epoch the attach is made under, and goes on to attach and start. The client that runs is never
// left on a set that the attach replaced: the provider is asked to stop it before the hook is asked to attach.
func TestAReplacementOfTheSourcesOfARunningConnectionStopsItFirstAndAttachesUnderTheNewEpoch(t *testing.T) {
	h := newBindingHarness(t, listedConnection("c1", "One", "https://one"))
	h.binds.bind("c1", "cred-1")
	require.NoError(t, h.startErr("c1"))
	require.Equal(t, []string{"readiness c1", "attach c1", "attached c1", "start c1"}, h.takeLog(),
		"a first start asks whether a client runs, and there is none to stop")
	h.setReadiness(types.ConnectionStatusConnected)
	epoch := h.lifecycleEpoch("c1")

	require.NoError(t, h.startErr("c1"))
	require.Equal(t, []string{"attach c1", "attached c1", "start c1"}, h.takeLog(),
		"a start of a running connection whose sources are current stops nothing and asks nothing of the plugin's registry")

	h.binds.bind("c1", "cred-2")
	require.NoError(t, h.startErr("c1"))

	require.Equal(t, []string{"readiness c1", "stop c1", "attach c1", "attached c1", "start c1"}, h.takeLog(),
		"the client is stopped before the new set is attached, and the connection is started after")
	attaches := h.hook.attaches()
	require.Len(t, attaches, 3)
	require.Equal(t, epoch+1, attaches[2].epoch, "the attach is made under the epoch the stop moved")
	require.Equal(t, epoch+1, h.lifecycleEpoch("c1"))
	require.Empty(t, h.hook.revocations(), "the replacement revokes nothing itself: the attach does")
	var told []string
	for _, event := range h.statusEvents() {
		told = append(told, event.Status)
	}
	require.Equal(t, []string{"CONNECTED", "CONNECTED"}, told,
		"between the two the windows are told that it is being started (connection_life_held_test.go)")
	requireNoStartFailures(t, h.ctrl, "after a start that stopped the connection first")
	state := h.binds.CredentialSourcesAttachment(failurePlugin, "c1", h.lifecycleEpoch("c1"))
	require.Equal(t, CredentialAttachmentCurrent, state, "and the set that was attached is the connection's now")
}

// What decides whether the connection is stopped is the plugin's own account of its registry: a generation that is
// registered or starting is stopped, one that is not there is not, and a plugin that cannot say is taken to have one, which
// costs a stop that changes nothing.
func TestOnlyAGenerationThePluginSaysRunsOrCannotSayIsStoppedBeforeTheSourcesAreReplaced(t *testing.T) {
	notFound := resourcev2.NewError("NOT_FOUND", "Connection was not loaded.")
	for _, tc := range []struct {
		name      string
		readiness types.ConnectionStatusCode
		answers   error
		stops     bool
	}{
		{"connected", types.ConnectionStatusConnected, nil, true},
		{"starting", types.ConnectionStatusPending, nil, true},
		{"not running", types.ConnectionStatusDisconnected, nil, false},
		{"failed to start", types.ConnectionStatusFailed, nil, false},
		{"the plugin has no such connection", "", notFound, false},
		{"the plugin cannot be asked", "", errors.New("the plugin did not answer"), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newBindingHarness(t, listedConnection("c1", "One", "https://one"))
			h.binds.bind("c1", "cred-1")
			h.provider.statusFunc = func(context.Context, string) (types.ConnectionStatus, error) {
				h.log.add("readiness c1")
				return types.ConnectionStatus{Status: tc.readiness}, tc.answers
			}

			require.NoError(t, h.startErr("c1"))

			require.Equal(t, tc.stops, slices.Contains(h.takeLog(), "stop c1"))
		})
	}
	t.Run("the provider reports no readiness", func(t *testing.T) {
		h := newBindingHarness(t, listedConnection("c1", "One", "https://one"))
		h.binds.bind("c1", "cred-1")
		registerMockPlugin(h.ctrl, failurePlugin, h.base)

		require.NoError(t, h.startErr("c1"))

		require.Contains(t, h.takeLog(), "stop c1", "a provider that cannot say whether the connection runs is stopped, to be sure")
	})
}

// Nothing is stopped when the attach does not replace the sources of a client that runs: a set that is current, and a set of
// no sources over none, which is every connection of every plugin of today. The provider is not even asked for readiness.
func TestNothingIsStoppedWhereTheAttachEndsNoSourceOfARunningClient(t *testing.T) {
	h := newBindingHarness(t, listedConnection("c1", "One", "https://one"), listedConnection("c2", "Two", "https://two"))
	h.binds.bind("c1", "cred-1")
	h.setReadiness(types.ConnectionStatusConnected)
	require.NoError(t, h.startErr("c1"))
	require.NoError(t, h.startErr("c2"))
	h.takeLog()

	require.NoError(t, h.startErr("c1"))
	require.NoError(t, h.stopErr("c2"))
	require.NoError(t, h.startErr("c2"))
	require.NoError(t, h.startErr("c2"))

	log := h.takeLog()
	require.NotContains(t, log, "readiness c1", "a start whose set is current does not ask whether a client runs")
	require.NotContains(t, log, "readiness c2", "nor does one that sends the empty set over none")
	require.Equal(t, []string{"stop c2"}, without(log, "attach", "attached", "start"), "the one stop is the one the test asked for")
}

// A stop that fails fails the start with the error of the stop, and attaches and revokes nothing: the plugin may still run the
// client, on the set the host serves, and a start that attached over it would end that client's sources and answer connected.
// The failure is told as every failed start is. The next start stops the connection again, and goes on when the stop
// succeeds.
func TestAStopThatFailsFailsTheStartAndLeavesTheSourcesAsTheyWere(t *testing.T) {
	h := newBindingHarness(t, listedConnection("c1", "One", "https://one"))
	h.binds.bind("c1", "cred-1")
	require.NoError(t, h.startErr("c1"))
	h.setReadiness(types.ConnectionStatusConnected)
	h.binds.bind("c1", "cred-2")
	refused := resourcev2.NewError("UNAVAILABLE", "The plugin did not stop the connection.")
	stops := 0
	h.base.StopConnectionFunc = func(_ context.Context, id string) (types.Connection, error) {
		h.log.add("stop " + id)
		stops++
		if stops == 1 {
			return types.Connection{}, refused
		}
		return h.connection(id), nil
	}
	h.takeLog()
	events := len(h.statusEvents())

	err := h.startErr("c1")

	require.ErrorIs(t, err, refused, "the start fails with the error of the stop")
	require.Equal(t, "UNAVAILABLE", resourcev2.ErrorCode(err))
	require.Equal(t, []string{"readiness c1", "stop c1"}, h.takeLog(), "nothing is attached, and the provider is not asked to start")
	require.Len(t, h.hook.attaches(), 1, "only the first start attached")
	require.Empty(t, h.hook.revocations(), "and nothing is revoked: the client runs on the set that is served")
	require.True(t, h.binds.hasRecorded("c1"))
	published := h.statusEvents()[events:]
	require.Len(t, published, 1, "the failure is told once")
	require.Equal(t, string(types.ConnectionStatusFailed), published[0].Status)
	require.Equal(t, "UNAVAILABLE", published[0].Error.Code)
	kept := h.keptFailure("c1")
	require.NotNil(t, kept)
	require.Equal(t, "UNAVAILABLE", kept.Code)

	require.NoError(t, h.startErr("c1"))

	require.Equal(t, []string{"readiness c1", "stop c1", "attach c1", "attached c1", "start c1"}, h.takeLog(),
		"the next start stops the connection again, and attaches and starts when it is stopped")
	requireNoStartFailures(t, h.ctrl, "after the start that went through")
}

// A stop that does not go through leaves the connection as a plain failed stop does: the epoch has moved, and a start under it
// attaches nothing until the stop succeeds, however many times it is asked.
func TestAStartThatCannotStopTheConnectionAttachesNothingHoweverOftenItIsAsked(t *testing.T) {
	h := newBindingHarness(t, listedConnection("c1", "One", "https://one"))
	h.binds.bind("c1", "cred-1")
	require.NoError(t, h.startErr("c1"))
	h.setReadiness(types.ConnectionStatusConnected)
	h.base.StopConnectionFunc = func(context.Context, string) (types.Connection, error) {
		return types.Connection{}, resourcev2.NewError("UNAVAILABLE", "")
	}

	require.Error(t, h.stopErr("c1"), "the stop of the window fails")
	for range 3 {
		require.Equal(t, "UNAVAILABLE", resourcev2.ErrorCode(h.startErr("c1")))
	}

	require.Len(t, h.hook.attaches(), 1)
	require.Empty(t, h.hook.revocations())
	require.EqualValues(t, 1, h.startCalls.Load(), "the provider was asked to start the connection once, by the first start")
}

// The stop that a start makes is the stop of StopConnection: it fences the route (the epoch and the source epoch move once),
// closes the source interests, asks the provider, tells the list and the windows, and forgets a failure that was kept.
func TestTheStopOfAStartIsTheStopOfStopConnection(t *testing.T) {
	stopped := func(t *testing.T, run func(h *bindingHarness)) (uint64, uint64, types.Connection, []string, []string) {
		t.Helper()
		h := newBindingHarness(t, listedConnection("c1", "One", "https://one"))
		h.ctrl.AddConnectionChangeHook(func(_, connection string) { h.log.add("retire " + connection) })
		h.binds.bind("c1", "cred-1")
		require.NoError(t, h.startErr("c1"))
		h.setReadiness(types.ConnectionStatusConnected)
		h.failWith(errors.New("refused"))
		require.Error(t, h.startErr("c1"), "a failure is kept")
		require.NotNil(t, h.keptFailure("c1"))
		h.setStart(nil)
		h.binds.bind("c1", "cred-2")
		epoch, source := h.lifecycleEpoch("c1"), h.sourceEpoch("c1")
		events := len(h.statusEvents())
		h.takeLog()

		run(h)

		var told []string
		for _, event := range h.statusEvents()[events:] {
			told = append(told, event.Status)
		}
		stopCalls := without(h.takeLog(), "readiness", "attach", "attached", "start")
		return h.lifecycleEpoch("c1") - epoch, h.sourceEpoch("c1") - source, cachedConnection(t, h.ctrl, failurePlugin, "c1"), told, stopCalls
	}
	ownEpoch, ownSource, own, ownTold, ownCalls := stopped(t, func(h *bindingHarness) { require.NoError(t, h.stopErr("c1")) })
	startEpoch, startSource, started, startTold, startCalls := stopped(t, func(h *bindingHarness) { require.NoError(t, h.startErr("c1")) })

	require.EqualValues(t, 1, ownEpoch)
	require.Equal(t, ownEpoch, startEpoch)
	require.Equal(t, ownSource, startSource)
	require.Equal(t, []string{"retire c1", "stop c1"}, ownCalls, "the cancellation hook runs before the provider is asked, as it does for any stop")
	require.Equal(t, ownCalls, startCalls)
	require.Equal(t, []string{"DISCONNECTED"}, ownTold)
	require.Equal(t, []string{"CONNECTED"}, startTold, "that it is being started, and then the start that went on")
	require.True(t, own.LastRefresh.IsZero())
	require.False(t, started.LastRefresh.IsZero(), "the start that went on connected the connection again")
}

// A connection that the controller does not list is attached all the same when the host holds or binds sources for it. The
// list is empty because a load failed, and the plugin holds, and the host serves, what was attached before: a start that went
// on without the attach would run the connection on a set that the binding has since replaced. A connection that nobody
// lists and that the host has nothing for is the provider's to answer, as it always was.
func TestAStartOfAConnectionTheListLostIsAttachedWhenTheHostHoldsOrBindsSourcesForIt(t *testing.T) {
	h := newBindingHarness(t, listedConnection("c1", "One", "https://one"), listedConnection("c2", "Two", "https://two"))
	h.binds.bind("c1", "cred-1")
	require.NoError(t, h.startErr("c1"))
	require.NoError(t, h.stopErr("c1"))
	first := h.hook.attaches()[0]
	h.setListErr(errors.New("discovery failed"))
	_, err := h.ctrl.LoadConnections(testInvocationContext(), failurePlugin)
	require.Error(t, err)
	require.Empty(t, h.ctrl.getConnections(failurePlugin), "the list is empty")
	h.binds.bind("c1", "cred-2")
	h.binds.bind("c2", "cred-1")
	h.takeLog()

	require.NoError(t, h.startErr("c1"), "a connection the host holds a set for, bound to another credential now")
	require.NoError(t, h.startErr("c2"), "a connection the host binds a credential to and holds nothing for")
	require.NoError(t, h.startErr("c3"), "a connection nobody lists, bound to nothing and held nothing for")

	require.Equal(t, []string{
		"readiness c1", "attach c1", "attached c1", "start c1",
		"readiness c2", "attach c2", "attached c2", "start c2",
		"start c3",
	}, h.takeLog())
	attaches := h.hook.attaches()
	require.Len(t, attaches, 3)
	require.Greater(t, attaches[1].epoch, first.epoch, "the stop moved the epoch of the first, and the attach is under the new one")
	require.Equal(t, "https://one", recordedEndpoint(t, h, "c1"), "the record keeps the configuration the sources were attached under")
}

func recordedEndpoint(t *testing.T, h *bindingHarness, id string) string {
	t.Helper()
	config, ok := h.recordedConfig(id)
	require.True(t, ok, "the controller holds no record of %s", id)
	endpoint, _ := config.Data["endpoint"].(string)
	return endpoint
}

// A load that succeeds after a failed one does not retire a connection whose sources were attached under the configuration
// the plugin lists it with now: the failed load emptied the list, and the plugin ran on with its clients, so that the load
// finds every connection new. The sources of that connection are not revoked, its epoch and its source epoch stay, and the
// next start finds them current, which stops and restarts nothing. A connection the host attached nothing for is retired as
// it always was, and one the plugin changed or dropped meanwhile is retired whatever the list says.
func TestALoadAfterAFailedOneDoesNotRetireAConnectionWhoseSourcesWereAttachedUnderTheConfigurationItHasNow(t *testing.T) {
	scenario := func(t *testing.T, change func(h *bindingHarness)) *bindingHarness {
		t.Helper()
		h := newBindingHarness(t, listedConnection("c1", "One", "https://one"), listedConnection("c2", "Two", "https://two"),
			listedConnection("c3", "Three", "https://three"))
		h.binds.bind("c1", "cred-1")
		h.binds.bind("c3", "cred-1")
		h.setReadiness(types.ConnectionStatusConnected)
		for _, id := range []string{"c1", "c2", "c3"} {
			require.NoError(t, h.startErr(id))
		}
		h.setListErr(errors.New("discovery failed"))
		_, err := h.ctrl.LoadConnections(testInvocationContext(), failurePlugin)
		require.Error(t, err)
		require.Empty(t, h.ctrl.getConnections(failurePlugin), "the list is empty")
		h.setListErr(nil)
		change(h)
		h.takeLog()
		h.hook.mu.Lock()
		h.hook.revoked = nil
		h.hook.mu.Unlock()
		return h
	}
	revoked := func(h *bindingHarness) []string {
		var ids []string
		for _, call := range h.hook.revocations() {
			ids = append(ids, call.connections...)
		}
		slices.Sort(ids)
		return ids
	}

	t.Run("nothing changed", func(t *testing.T) {
		h := scenario(t, func(*bindingHarness) {})
		epoch, source := h.lifecycleEpoch("c1"), h.sourceEpoch("c1")

		h.load()

		require.Equal(t, []string{"c2"}, revoked(h), "only the connection nothing was attached for is revoked, as it always was")
		require.Equal(t, epoch, h.lifecycleEpoch("c1"), "the epoch of the connection that was attached did not move")
		require.Equal(t, source, h.sourceEpoch("c1"))
		require.True(t, h.binds.hasRecorded("c1"))
		require.Equal(t, "https://one", recordedEndpoint(t, h, "c1"))
		require.Len(t, h.ctrl.getConnections(failurePlugin), 3, "and the list is whole again")

		h.takeLog()
		require.NoError(t, h.startErr("c1"))
		require.Equal(t, []string{"attach c1", "attached c1", "start c1"}, h.takeLog(),
			"the next start finds the sources current: nothing is stopped, and the client that ran through both loads is the one started")
	})
	t.Run("the plugin changed one meanwhile", func(t *testing.T) {
		h := scenario(t, func(h *bindingHarness) {
			h.setList(listedConnection("c1", "One", "https://moved"), listedConnection("c2", "Two", "https://two"),
				listedConnection("c3", "Three", "https://three"))
		})
		epoch := h.lifecycleEpoch("c1")

		h.load()

		require.Equal(t, []string{"c1", "c2"}, revoked(h), "the connection whose configuration moved is revoked, and the one with nothing attached")
		require.Equal(t, epoch+1, h.lifecycleEpoch("c1"))
		_, recorded := h.recordedConfig("c1")
		require.False(t, recorded, "the record goes with the sources")
		require.False(t, h.binds.hasRecorded("c1"))
		_, recorded = h.recordedConfig("c3")
		require.True(t, recorded, "and the connection that did not move keeps its record")

		h.takeLog()
		require.NoError(t, h.startErr("c1"))
		require.Equal(t, []string{"readiness c1", "stop c1", "attach c1", "attached c1", "start c1"}, h.takeLog(),
			"the next start attaches again, and stops the client the plugin may still run")
	})
	t.Run("the plugin dropped one meanwhile", func(t *testing.T) {
		h := scenario(t, func(h *bindingHarness) {
			h.setList(listedConnection("c2", "Two", "https://two"), listedConnection("c3", "Three", "https://three"))
		})

		h.load()

		require.Equal(t, []string{"c1", "c2"}, revoked(h),
			"a connection the plugin dropped, which the list does not say, and the host holds sources for, is revoked as well")
		require.False(t, h.binds.hasRecorded("c1"))
		require.True(t, h.binds.hasRecorded("c3"))
	})
	t.Run("the list says the connection changed, whatever the sources were attached under", func(t *testing.T) {
		// The plugin retires the sources of a connection when its configuration changes, and a configuration that goes back does
		// not bring them back: where the list says the connection changed, the load retires it, whatever it is listed with now.
		h := newBindingHarness(t, listedConnection("c1", "One", "https://one"))
		h.binds.bind("c1", "cred-1")
		require.NoError(t, h.startErr("c1"))
		h.ctrl.connsMu.Lock()
		h.ctrl.connections[failurePlugin] = []types.Connection{listedConnection("c1", "One", "https://elsewhere")}
		h.ctrl.connsMu.Unlock()
		h.takeLog()

		h.load()

		require.Equal(t, []credentialCall{{plugin: failurePlugin, connections: []string{"c1"}}}, h.hook.revocations())
	})
	t.Run("a connection whose attach failed is held no sources for", func(t *testing.T) {
		h := newBindingHarness(t, listedConnection("c1", "One", "https://one"))
		h.binds.bind("c1", "cred-1")
		require.NoError(t, h.startErr("c1"))
		require.NoError(t, h.stopErr("c1"))
		h.binds.bind("c1", "cred-2")
		h.hook.attach = func(context.Context, string, string, uint64) error { return ErrCredentialRequired }
		require.Error(t, h.startErr("c1"))
		_, recorded := h.recordedConfig("c1")
		require.False(t, recorded, "the attach that failed left the host holding no set of the connection")
		h.setListErr(errors.New("discovery failed"))
		_, err := h.ctrl.LoadConnections(testInvocationContext(), failurePlugin)
		require.Error(t, err)
		h.setListErr(nil)

		h.load()

		require.Equal(t, []credentialCall{{plugin: failurePlugin, connections: []string{"c1"}}}, h.hook.revocations(), "so the load revokes it as new")
	})
	t.Run("a load that finds nothing amiss when the list was never lost", func(t *testing.T) {
		h := newBindingHarness(t, listedConnection("c1", "One", "https://one"))
		h.binds.bind("c1", "cred-1")
		require.NoError(t, h.startErr("c1"))
		h.load()
		require.Empty(t, h.hook.revocations())
	})
}

// The plugin retires the credential sources of a connection whose configuration it changes itself, and the watch refresh is
// how the host learns of it. The refresh revokes the sources the host attached for the connection, before the new list is
// published, and moves its epoch and its source epoch, as a change the host made does; the next start attaches a set again.
// What the host attached nothing for is as it always was: a refresh retires nothing of it.
func TestAWatchRefreshThatSeesAnAttachedConnectionChangedRevokesItsSourcesAndMovesItsEpoch(t *testing.T) {
	c1, c2, c3 := listedConnection("c1", "One", "https://one"), listedConnection("c2", "Two", "https://two"),
		listedConnection("c3", "Three", "https://three")
	scenario := func(t *testing.T) *bindingHarness {
		t.Helper()
		h := newBindingHarness(t, c1, c2, c3)
		h.binds.bind("c1", "cred-1")
		h.binds.bind("c2", "cred-1")
		for _, id := range []string{"c1", "c2", "c3"} {
			require.NoError(t, h.startErr(id))
		}
		h.takeLog()
		return h
	}

	t.Run("a connection whose configuration the plugin changed", func(t *testing.T) {
		h := scenario(t)
		epoch, source, other := h.lifecycleEpoch("c1"), h.sourceEpoch("c1"), h.lifecycleEpoch("c3")
		var listedWhenRevoked string
		h.hook.revoke = func(string, []string) {
			listedWhenRevoked, _ = h.ctrl.getConnections(failurePlugin)[0].Data["endpoint"].(string)
		}
		h.setList(listedConnection("c1", "One", "https://moved"), c2, listedConnection("c3", "Three", "https://moved-too"))

		h.watchRefresh()

		revoked := h.hook.revocations()
		require.Len(t, revoked, 1, "the hook is told once, of the connection the host attached sources for")
		require.Equal(t, credentialCall{plugin: failurePlugin, connections: []string{"c1"}}, revoked[0])
		require.Equal(t, "https://one", listedWhenRevoked, "the sources were revoked before the new list was published")
		require.Equal(t, epoch+1, h.lifecycleEpoch("c1"))
		require.Equal(t, source+1, h.sourceEpoch("c1"))
		require.Equal(t, "https://moved", cachedConnection(t, h.ctrl, failurePlugin, "c1").Data["endpoint"], "and the list says what the plugin lists")
		_, recorded := h.recordedConfig("c1")
		require.False(t, recorded)
		_, recorded = h.recordedConfig("c2")
		require.True(t, recorded, "the sources of a connection that did not change are as they were")
		require.Equal(t, other, h.lifecycleEpoch("c3"), "and a connection with nothing attached keeps its epoch, as a refresh always left it")

		h.takeLog()
		require.NoError(t, h.startErr("c1"))
		require.Equal(t, []string{"readiness c1", "attach c1", "attached c1", "start c1"}, h.takeLog(),
			"the next start attaches a set under the epoch that moved")
		require.Equal(t, epoch+1, h.hook.attaches()[len(h.hook.attaches())-1].epoch)
	})
	t.Run("a connection the plugin dropped", func(t *testing.T) {
		h := scenario(t)
		h.setList(c2, c3)

		h.watchRefresh()

		require.Equal(t, []credentialCall{{plugin: failurePlugin, connections: []string{"c1"}}}, h.hook.revocations())
	})
	t.Run("a refresh that finds nothing the plugin changed", func(t *testing.T) {
		h := scenario(t)
		epochs := h.lifecycleEpoch("c1") + h.lifecycleEpoch("c2")
		h.setList(c1, listedConnection("c2", "Renamed", "https://two"), c3)

		h.watchRefresh()
		h.watchRefresh()

		require.Empty(t, h.hook.revocations(), "a display-only change is no change of what the sources were attached under")
		require.Equal(t, epochs, h.lifecycleEpoch("c1")+h.lifecycleEpoch("c2"))
	})
	t.Run("a refresh after a failed one", func(t *testing.T) {
		h := scenario(t)
		epochs := h.lifecycleEpoch("c1") + h.lifecycleEpoch("c2")
		h.setListErr(errors.New("the plugin did not answer"))
		state := h.ctrl.plugins[failurePlugin]
		browser, ok := state.provider.(resourcev2.ConnectionBrowser)
		require.True(t, ok)
		_, err := h.ctrl.refreshWatchedConnections(testInvocationContext(), failurePlugin, browser, state)
		require.Error(t, err)
		require.Empty(t, h.ctrl.getConnections(failurePlugin), "the failed refresh emptied the list")
		h.setListErr(nil)

		h.watchRefresh()

		require.Empty(t, h.hook.revocations(), "the list was lost, and the plugin changed nothing: nothing is retired")
		require.Len(t, h.ctrl.getConnections(failurePlugin), 3)
		require.Equal(t, epochs, h.lifecycleEpoch("c1")+h.lifecycleEpoch("c2"))
	})
}

// A start that the plugin fails as unauthorized, on sources that the host took for current, drops them. The plugin retires
// the sources of a connection whose configuration it changes, and the host is not always told: without this every start
// would fail on a set that the host takes for current, until the connection is stopped, while the host went on serving the
// old references. The start itself fails as the plugin answered. The next start attaches a set again, under a greater
// revision, and goes through.
func TestAStartThePluginFailsAsUnauthorizedOnSourcesTheHostTookForCurrentDropsThemSoTheNextOneAttachesAgain(t *testing.T) {
	for _, tc := range []struct {
		name  string
		fails func(h *bindingHarness)
	}{
		{"the provider returns the error", func(h *bindingHarness) { h.failsAs(unauthorized()) }},
		{"the provider answers the status", func(h *bindingHarness) { h.answersAs(types.ConnectionStatusUnauthorized) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newBindingHarness(t, listedConnection("c1", "One", "https://one"))
			h.binds.bind("c1", "cred-1")
			require.NoError(t, h.startErr("c1"))
			h.takeLog()
			tc.fails(h)

			err := h.startErr("c1")

			if err != nil {
				require.Equal(t, "UNAUTHORIZED", resourcev2.ErrorCode(err), "the start fails as the plugin answered")
			}
			require.Equal(t, []string{"attach c1", "attached c1", "start c1", "revoke c1"}, h.takeLog(),
				"the attach found the sources current, the plugin failed the start, and the host dropped the sources")
			require.Equal(t, []credentialCall{{plugin: failurePlugin, connections: []string{"c1"}}}, h.hook.revocations())
			_, recorded := h.recordedConfig("c1")
			require.False(t, recorded)
			require.False(t, h.binds.hasRecorded("c1"))
			failure := h.keptFailure("c1")
			require.NotNil(t, failure, "the failure of the start is kept as every failed start's is")
			require.Equal(t, "UNAUTHORIZED", failure.Code)

			h.restoresStart()
			require.NoError(t, h.startErr("c1"), "the plugin is given its set again, and the start goes through")
			require.Equal(t, []string{"readiness c1", "attach c1", "attached c1", "start c1"}, h.takeLog())
			require.Len(t, h.hook.revocations(), 1, "and nothing more was dropped")
			requireNoStartFailures(t, h.ctrl, "after the start that went through")
		})
	}
}

// What drops the sources is a plugin that fails as unauthorized a start whose sources the host took for current, and nothing
// else: another class of failure, a start that attached its sources itself, a connection bound to nothing, a start that
// went through and a plugin that was loaded again meanwhile leave the sources as they were.
func TestOnlyAnUnauthorizedAnswerOnSourcesTheStartLeftAloneDropsThem(t *testing.T) {
	started := func(t *testing.T) *bindingHarness {
		t.Helper()
		h := newBindingHarness(t, listedConnection("c1", "One", "https://one"))
		h.binds.bind("c1", "cred-1")
		require.NoError(t, h.startErr("c1"))
		return h
	}
	for _, tc := range []struct {
		name  string
		fails func(h *bindingHarness)
	}{
		{"forbidden", func(h *bindingHarness) { h.failsAs(resourcev2.NewError("FORBIDDEN", "")) }},
		{"a failure of the plugin", func(h *bindingHarness) { h.failsAs(errors.New("the plugin failed")) }},
		{"an answered failure", func(h *bindingHarness) { h.answersAs(types.ConnectionStatusFailed) }},
		{"an answered forbidden", func(h *bindingHarness) { h.answersAs(types.ConnectionStatusForbidden) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := started(t)
			tc.fails(h)

			_ = h.startErr("c1")

			require.Empty(t, h.hook.revocations())
			require.True(t, h.binds.hasRecorded("c1"))
		})
	}
	t.Run("a start that attached the sources itself", func(t *testing.T) {
		h := started(t)
		require.NoError(t, h.stopErr("c1"), "the epoch moves: the next start attaches")
		h.failsAs(unauthorized())

		require.Error(t, h.startErr("c1"))

		require.Empty(t, h.hook.revocations(), "the plugin was just acknowledged a set: it is not the plugin that lost one")
		require.True(t, h.binds.hasRecorded("c1"))
	})
	t.Run("a connection bound to nothing", func(t *testing.T) {
		h := newBindingHarness(t, listedConnection("c1", "One", "https://one"))
		h.failsAs(unauthorized())

		require.Error(t, h.startErr("c1"))
		require.Error(t, h.startErr("c1"))

		require.Empty(t, h.hook.revocations(), "a connection that needs a credential and has none fails as it always did")
	})
	t.Run("a start that goes through", func(t *testing.T) {
		h := started(t)
		require.NoError(t, h.startErr("c1"))
		require.Empty(t, h.hook.revocations())
	})
	t.Run("a plugin that was loaded again during the start", func(t *testing.T) {
		h := started(t)
		h.startsAs(func(string) (types.ConnectionStatus, error) {
			registerMockPlugin(h.ctrl, failurePlugin, h.provider)
			return types.ConnectionStatus{}, unauthorized()
		})

		require.Error(t, h.startErr("c1"))

		require.Empty(t, h.hook.revocations(), "the sources of another generation of the plugin are not this start's to drop")
	})
}

// refreshCall is the sync the connection watch makes, as a call a test runs on its own goroutine.
func refreshCall(h *bindingHarness) func() error {
	return func() error {
		h.ctrl.pluginsMu.RLock()
		state := h.ctrl.plugins[failurePlugin]
		h.ctrl.pluginsMu.RUnlock()
		browser, ok := state.provider.(resourcev2.ConnectionBrowser)
		if !ok {
			return errors.New("the fixture provider is not a connection browser")
		}
		_, err := h.ctrl.refreshWatchedConnections(testInvocationContext(), failurePlugin, browser, state)
		return err
	}
}

// requireInLine waits until a profile transaction of the plugin has taken its place in line behind the calls that are
// registered, which is the moment it can no longer be overtaken by a start that begins later.
func requireInLine(t *testing.T, ctrl *controller, plugin string) {
	t.Helper()
	require.Eventually(t, func() bool {
		ctrl.connectionCalls.mu.Lock()
		defer ctrl.connectionCalls.mu.Unlock()
		return len(ctrl.connectionCalls.waiting[plugin]) == 1
	}, callTimeout, time.Millisecond, "the transaction takes its place in line")
}

// A watch refresh and a start of a connection of the same plugin never overlap, whichever begins first: the refresh waits
// for the start that is in flight, and a start that comes while the refresh runs waits for the refresh. So a start is attached
// under the state the refresh left, and what the refresh revokes is never revoked under an attach that is in flight.
func TestAWatchRefreshAndAStartNeverOverlapAndTheStartIsAttachedUnderWhatTheRefreshLeft(t *testing.T) {
	c1, c2 := listedConnection("c1", "One", "https://one"), listedConnection("c2", "Two", "https://two")
	t.Run("the start begins first", func(t *testing.T) {
		h := newBindingHarness(t, c1, c2)
		h.binds.bind("c1", "cred-1")
		h.binds.bind("c2", "cred-1")
		require.NoError(t, h.startErr("c1"))
		require.NoError(t, h.startErr("c2"))
		h.takeLog()
		scope := newCallScope(t)
		hold := scope.hold("attach c1")
		h.hook.attach = func(ctx context.Context, _, connection string, _ uint64) error {
			if connection == "c1" {
				hold.wait(ctx)
			}
			return nil
		}
		started := scope.goCall(startCall(h.ctrl, failurePlugin, "c1"))
		awaitSignal(t, hold.entered, "the start to be in its attach")
		h.setList(c1, listedConnection("c2", "Two", "https://moved"))

		refreshed := scope.goCall(refreshCall(h))
		requireInLine(t, h.ctrl, failurePlugin)
		require.Empty(t, h.hook.revocations(), "the refresh waits for the attach that is in flight, and revokes nothing meanwhile")
		hold.releaseRPC()

		require.NoError(t, awaitDone(t, started, "the start"))
		require.NoError(t, awaitDone(t, refreshed, "the refresh"))
		require.Equal(t, []string{"attach c1", "attached c1", "start c1", "revoke c2"}, h.takeLog(),
			"the start ended before the refresh ran")
		require.True(t, h.binds.hasRecorded("c1"), "the sources of the connection that was started are as it left them")
		require.False(t, h.binds.hasRecorded("c2"))
	})
	t.Run("the refresh begins first", func(t *testing.T) {
		h := newBindingHarness(t, c1, c2)
		h.binds.bind("c1", "cred-1")
		require.NoError(t, h.startErr("c1"))
		epoch := h.lifecycleEpoch("c1")
		h.takeLog()
		scope := newCallScope(t)
		hold := scope.hold("list")
		h.base.ListConnectionsFunc = func(ctx context.Context) ([]types.Connection, error) {
			h.log.add("list")
			hold.wait(ctx)
			h.mu.Lock()
			defer h.mu.Unlock()
			return append([]types.Connection(nil), h.listed...), nil
		}
		h.setList(listedConnection("c1", "One", "https://moved"), c2)
		refreshed := scope.goCall(refreshCall(h))
		awaitSignal(t, hold.entered, "the refresh to hold the plugin's list")

		started := scope.goCall(startCall(h.ctrl, failurePlugin, "c1"))
		hold.releaseRPC()

		require.NoError(t, awaitDone(t, refreshed, "the refresh"))
		require.NoError(t, awaitDone(t, started, "the start"))
		require.Equal(t, []string{"list", "revoke c1", "readiness c1", "attach c1", "attached c1", "start c1"}, h.takeLog(),
			"the start was attached after the refresh revoked what the plugin dropped")
		attaches := h.hook.attaches()
		require.Equal(t, epoch+1, attaches[len(attaches)-1].epoch, "under the epoch the refresh moved")
	})
}

// A plugin that holds credential sources and has nothing bound, which is every plugin of today that declares the capability, is
// asked and told exactly what it is where the controller has no hook: the same provider calls in the same order and the same
// events, through starts, stops, profile changes, loads and watch refreshes, the failed ones included. Nothing is stopped for it,
// nothing is asked whether it runs, and no list that a failure emptied makes the controller retire a connection.
func TestAPluginWithNothingBoundIsAsAlwaysThroughLoadsAndRefreshesTheFailedOnesIncluded(t *testing.T) {
	script := func(t *testing.T, hooked bool) ([]string, []string) {
		t.Helper()
		h := newBindingHarness(t, listedConnection("c1", "One", "https://one"), listedConnection("c2", "Two", "https://two"))
		if !hooked {
			h.ctrl.SetCredentialSources(nil)
		}
		h.setReadiness(types.ConnectionStatusConnected)
		h.base.ListConnectionsFunc = func(context.Context) ([]types.Connection, error) {
			h.log.add("list")
			h.mu.Lock()
			defer h.mu.Unlock()
			if h.listErr != nil {
				return nil, h.listErr
			}
			return append([]types.Connection(nil), h.listed...), nil
		}
		ctx := testInvocationContext()
		refresh := func() error { return refreshCall(h)() }
		for _, step := range []func() error{
			func() error { return h.startErr("c1") },
			func() error { return h.startErr("c1") },
			func() error { return h.startErr("c2") },
			func() error { return h.stopErr("c1") },
			func() error { return h.startErr("c1") },
			func() error {
				_, err := h.ctrl.SaveConnectionProfile(ctx, failurePlugin, listedConnection("c1", "One", "https://moved"), nil)
				return err
			},
			func() error { return h.startErr("c1") },
			func() error { return h.ctrl.RemoveConnection(ctx, failurePlugin, "c2") },
			func() error {
				_, err := h.ctrl.ResetConnectionProfile(ctx, failurePlugin, "c2")
				return err
			},
			func() error { return h.startErr("c2") },
			func() error { _, err := h.ctrl.LoadConnections(ctx, failurePlugin); return err },
			func() error {
				h.setList(listedConnection("c1", "One", "https://native"), listedConnection("c2", "Two", "https://two"))
				return refresh()
			},
			func() error { return h.startErr("c1") },
			func() error { h.setListErr(errors.New("failed")); return nil },
			func() error { _, err := h.ctrl.LoadConnections(ctx, failurePlugin); return err },
			func() error { return refresh() },
			func() error { h.setListErr(nil); return nil },
			func() error { _, err := h.ctrl.LoadConnections(ctx, failurePlugin); return err },
			func() error { return refresh() },
			func() error { return h.startErr("c1") },
			func() error { return h.stopErr("c1") },
			func() error { return h.startErr("c1") },
		} {
			// The failed ones fail here as they did without a hook: the transcript says how, and not whether the test passes.
			if err := step(); err != nil {
				h.log.add("failed " + resourcev2.ErrorCode(err))
			}
		}
		var events []string
		for _, event := range h.statusEvents() {
			events = append(events, event.ConnectionID+" "+event.Status)
		}
		return without(h.log.snapshot(), "attach", "attached", "revoke"), events
	}

	bare, bareEvents := script(t, false)
	hooked, hookedEvents := script(t, true)

	require.NotEmpty(t, bare)
	require.Equal(t, bare, hooked)
	require.Equal(t, bareEvents, hookedEvents)
}

// controllerLockHeld reports whether the goroutine that makes a call keeps the lock across it: a writer of the lock is still
// waiting for it when callTimeout has passed. Another goroutine of the controller may hold a lock for a moment, which the
// writer waits out, so what counts is a lock that is never let go and not one that is busy once.
func controllerLockHeld(lock sync.Locker) bool {
	free := make(chan struct{})
	go func() {
		lock.Lock()
		close(free)
		lock.Unlock()
	}()
	select {
	case <-free:
		return false
	case <-time.After(callTimeout):
		return true
	}
}

// heldControllerLocks names the locks of the controller that the goroutine of a call keeps across it, other than the ones
// that the caller says it takes itself.
func heldControllerLocks(c *controller, takenByTheCaller ...string) []string {
	var held []string
	for _, lock := range []struct {
		name string
		lock sync.Locker
	}{
		{"profiles", c.profileLocks.plugin("p1")},
		{"lifecycleMu", &c.lifecycleMu},
		{"pluginsMu", &c.pluginsMu},
		{"connsMu", &c.connsMu},
		{"autoConnectMu", &c.autoConnectMu},
		{"syncMu", &c.syncMu},
	} {
		if !slices.Contains(takenByTheCaller, lock.name) && controllerLockHeld(lock.lock) {
			held = append(held, lock.name)
		}
	}
	return held
}

// observedHook is the bound hook that says which locks of the controller were held when it was asked what an attach would do.
type observedHook struct {
	*bindingHook
	observe func()
}

func (o *observedHook) CredentialSourcesAttachment(plugin, connection string, epoch uint64) CredentialAttachment {
	o.observe()
	return o.bindingHook.CredentialSourcesAttachment(plugin, connection, epoch)
}

// Every call that the controller makes for a start that replaces the sources of a running client is made under the registration
// of that start and with no lock of the controller held: the question to the hook, the readiness of the plugin, its stop, the
// attach and the start itself. The plugin and the hook may call back into the controller, so none of them may wait on a lock that
// a call into the controller needs.
func TestEveryCallOfAStartThatReplacesSourcesIsMadeWithNoLockOfTheControllerHeld(t *testing.T) {
	h := newBindingHarness(t, listedConnection("c1", "One", "https://one"))
	h.binds.bind("c1", "cred-1")
	require.NoError(t, h.startErr("c1"))
	h.setReadiness(types.ConnectionStatusConnected)
	h.binds.bind("c1", "cred-2")
	type observation struct {
		call       string
		held       []string
		registered bool
	}
	var seen []observation
	var seenMu sync.Mutex
	observe := func(call string) {
		entry := observation{
			call: call, held: heldControllerLocks(h.ctrl),
			registered: h.ctrl.connectionCalls.registered(connectionCallKey{plugin: failurePlugin, connection: "c1"}),
		}
		seenMu.Lock()
		defer seenMu.Unlock()
		seen = append(seen, entry)
	}
	h.ctrl.SetCredentialSources(&observedHook{bindingHook: h.binds, observe: func() { observe("hook: what would the attach do") }})
	h.hook.attach = func(context.Context, string, string, uint64) error { observe("hook: attach"); return nil }
	h.provider.statusFunc = func(context.Context, string) (types.ConnectionStatus, error) {
		observe("plugin: readiness")
		return types.ConnectionStatus{Status: types.ConnectionStatusConnected}, nil
	}
	h.base.StopConnectionFunc = func(_ context.Context, id string) (types.Connection, error) {
		observe("plugin: stop")
		return h.connection(id), nil
	}
	h.startsAs(func(id string) (types.ConnectionStatus, error) {
		observe("plugin: start")
		return h.connected(id), nil
	})

	require.NoError(t, h.startErr("c1"))

	var calls []string
	for _, entry := range seen {
		calls = append(calls, entry.call)
		require.Empty(t, entry.held, "%s: these locks of the controller were held", entry.call)
		require.True(t, entry.registered, "%s: the start was not registered for its connection", entry.call)
	}
	require.Equal(t, []string{
		"hook: what would the attach do", "plugin: readiness", "plugin: stop", "hook: attach", "plugin: start",
	}, calls)
}

// What a watch refresh revokes is revoked under the profile lock, as the transaction that calls it holds it, and not under pluginsMu:
// the manager's registry is a leaf. What a start drops because its plugin lost the sources is dropped with no lock of the
// controller held.
func TestTheRevokesOfARefreshAndOfADroppedStartAreMadeUnderTheLocksTheyNeed(t *testing.T) {
	t.Run("a watch refresh", func(t *testing.T) {
		h := newBindingHarness(t, listedConnection("c1", "One", "https://one"))
		h.binds.bind("c1", "cred-1")
		require.NoError(t, h.startErr("c1"))
		var held []string
		var transaction bool
		h.hook.revoke = func(string, []string) {
			if transaction = !h.ctrl.profileLocks.plugin("p1").TryLock(); !transaction {
				h.ctrl.profileLocks.plugin("p1").Unlock()
			}
			held = heldControllerLocks(h.ctrl, "profiles")
		}
		h.setList(listedConnection("c1", "One", "https://moved"))

		h.watchRefresh()

		require.True(t, transaction, "the transaction holds the profile lock while it revokes")
		require.Empty(t, held, "and no other lock of the controller")
	})
	t.Run("a start the plugin failed as unauthorized", func(t *testing.T) {
		h := newBindingHarness(t, listedConnection("c1", "One", "https://one"))
		h.binds.bind("c1", "cred-1")
		require.NoError(t, h.startErr("c1"))
		held := []string{"not asked"}
		h.hook.revoke = func(string, []string) { held = heldControllerLocks(h.ctrl) }
		h.failsAs(unauthorized())

		require.Error(t, h.startErr("c1"))

		require.Empty(t, held)
	})
}

// The record that a watch refresh and a load judge the sources of a connection by is what the plugin answered the start that
// attached them with: the configuration its client was made from. The plugin may be ahead of the host's list (it changed the
// connection itself and nothing told the host), and a record taken from the list would differ from what the plugin lists
// afterwards, which reads as a change made after the start: the host would revoke the set that a live client runs on and go
// on saying that the connection is connected. A change that the plugin makes after the start is still a change.
func TestTheSourcesOfAStartAreRecordedUnderWhatThePluginAnsweredAndNotUnderWhatTheHostListed(t *testing.T) {
	behind := listedConnection("c1", "One", "https://one")
	ahead := listedConnection("c1", "One", "https://native")
	for _, tc := range []struct {
		name   string
		settle func(h *bindingHarness)
	}{
		{"a watch refresh", func(h *bindingHarness) { h.watchRefresh() }},
		{"a load", func(h *bindingHarness) { h.load() }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newBindingHarness(t, behind)
			h.binds.bind("c1", "cred-1")
			h.setList(ahead)
			require.NoError(t, h.startErr("c1"))
			epoch, source := h.lifecycleEpoch("c1"), h.sourceEpoch("c1")

			tc.settle(h)

			require.Empty(t, h.hook.revocations(), "the plugin retired nothing: a client runs on the set")
			require.True(t, h.binds.hasRecorded("c1"))
			require.Equal(t, []uint64{epoch, source}, []uint64{h.lifecycleEpoch("c1"), h.sourceEpoch("c1")})
			recorded, ok := h.recordedConfig("c1")
			require.True(t, ok)
			require.True(t, resourcev2.SameConnectionClientConfig(recorded, ahead), "the record is what the plugin answered the start with")

			h.setList(listedConnection("c1", "One", "https://native-again"))
			tc.settle(h)

			require.Equal(t, []credentialCall{{plugin: failurePlugin, connections: []string{"c1"}}}, h.hook.revocations(),
				"a change that the plugin makes after the start is a change")
			require.False(t, h.binds.hasRecorded("c1"))
			require.Greater(t, h.lifecycleEpoch("c1"), epoch)
		})
	}
}

// A start that answers no configuration leaves no record, which is the direction a doubt errs in: a watch refresh finds
// nothing to compare and revokes nothing, so the set of a client that may be live, of a plugin that may be ahead of the
// host's list, is never revoked on a guess (a load judges the connection by the list, as it did before sources were
// recorded). What it costs is a change that the plugin really made after the start, which the refresh then does not revoke:
// the next start finds the set gone, fails once as unauthorized and drops what the host served, and the start after it
// attaches again and records what the plugin answers. The record of the set that the start replaced goes with it.
func TestAStartThatAnswersNoConfigurationLeavesNothingForARefreshToRevoke(t *testing.T) {
	behind := listedConnection("c1", "One", "https://one")
	ahead := listedConnection("c1", "One", "https://native")
	for _, tc := range []struct {
		name  string
		start func(h *bindingHarness)
	}{
		{"the answer names no connection", func(h *bindingHarness) {
			h.startsAs(func(string) (types.ConnectionStatus, error) {
				return types.ConnectionStatus{Status: types.ConnectionStatusConnected}, nil
			})
			require.NoError(t, h.startErr("c1"))
		}},
		{"the start fails after the attach", func(h *bindingHarness) {
			h.failsAs(resourcev2.NewError("UNAVAILABLE", ""))
			require.Error(t, h.startErr("c1"))
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newBindingHarness(t, behind)
			h.binds.bind("c1", "cred-1")
			require.NoError(t, h.startErr("c1"))
			_, recorded := h.recordedConfig("c1")
			require.True(t, recorded)
			require.NoError(t, h.stopErr("c1"))
			h.binds.bind("c1", "cred-2")
			h.setList(ahead)

			tc.start(h)

			h.watchRefresh()
			require.Empty(t, h.hook.revocations(), "nothing is revoked on a guess")
			require.True(t, h.binds.hasRecorded("c1"), "the plugin acknowledged the set")
			_, recorded = h.recordedConfig("c1")
			require.False(t, recorded, "the record of the set that was replaced is gone, and none was made for the new one")

			h.setList(listedConnection("c1", "One", "https://native-again"))
			h.watchRefresh()
			require.Empty(t, h.hook.revocations(), "a change made after the start has nothing to be compared with either")
			h.failsAs(unauthorized())
			require.Error(t, h.startErr("c1"), "the plugin lost the set when it changed: the start finds out")
			require.Equal(t, []credentialCall{{plugin: failurePlugin, connections: []string{"c1"}}}, h.hook.revocations())
			h.restoresStart()
			require.NoError(t, h.startErr("c1"), "and the start after it attaches a set again")
			recorded2, ok := h.recordedConfig("c1")
			require.True(t, ok)
			require.True(t, resourcev2.SameConnectionClientConfig(recorded2, listedConnection("c1", "One", "https://native-again")))
			require.Len(t, h.hook.revocations(), 1)
		})
	}
}

// A start that fails after the plugin acknowledged its attach leaves the set attached; the retry finds it current and does not
// attach. It records what the plugin answered, there being no record of the connection: without one, the load that follows a
// failed one revokes the set under the client that runs, and a change that the plugin makes is not revoked at the refresh.
func TestAStartThatFailedAfterItsAttachAndWasRetriedRecordsWhatTheRetryAnswered(t *testing.T) {
	retried := func(t *testing.T) *bindingHarness {
		t.Helper()
		h := newBindingHarness(t, listedConnection("c1", "One", "https://one"))
		h.binds.bind("c1", "cred-1")
		h.failsAs(resourcev2.NewError("UNAVAILABLE", ""))
		require.Error(t, h.startErr("c1"))
		_, recorded := h.recordedConfig("c1")
		require.False(t, recorded, "the start that attached did not answer")
		require.True(t, h.binds.hasRecorded("c1"), "and the plugin acknowledged the set")
		h.restoresStart()
		require.NoError(t, h.startErr("c1"), "the retry finds the set current")
		t.Cleanup(func() {
			answered, ok := h.recordedConfig("c1")
			if !ok || !resourcev2.SameConnectionClientConfig(answered, h.connection("c1")) {
				t.Error("the retry did not record what the plugin answered, there being no record")
			}
		})
		return h
	}
	t.Run("a refresh that finds nothing changed", func(t *testing.T) {
		h := retried(t)
		epoch := h.lifecycleEpoch("c1")

		h.watchRefresh()

		require.Empty(t, h.hook.revocations())
		require.Equal(t, epoch, h.lifecycleEpoch("c1"))
	})
	t.Run("a failed load and a good one", func(t *testing.T) {
		h := retried(t)
		h.setListErr(errors.New("discovery failed"))
		_, err := h.ctrl.LoadConnections(testInvocationContext(), failurePlugin)
		require.Error(t, err)
		h.setListErr(nil)

		h.load()

		require.Empty(t, h.hook.revocations(), "the client that ran through both keeps its set")
	})
	t.Run("a change that the plugin makes", func(t *testing.T) {
		h := retried(t)
		h.setList(listedConnection("c1", "One", "https://moved"))

		h.watchRefresh()

		require.Equal(t, []credentialCall{{plugin: failurePlugin, connections: []string{"c1"}}}, h.hook.revocations())
		h.takeLog()
		require.NoError(t, h.startErr("c1"))
		require.Contains(t, h.takeLog(), "attached c1", "and the next start attaches afresh")
	})
}

// The answer of a start that found the set current says what the plugin is now, not what the set was attached under: it is put
// where the host has no record, and never over one, which would hide the change that the next refresh owes a revoke for.
func TestAStartThatLeftTheSetAloneRecordsNothingOverTheRecordThereIs(t *testing.T) {
	h := newBindingHarness(t, listedConnection("c1", "One", "https://one"))
	h.binds.bind("c1", "cred-1")
	require.NoError(t, h.startErr("c1"))
	h.setList(listedConnection("c1", "One", "https://native"))
	require.NoError(t, h.startErr("c1"), "the plugin answers with what it is now, and the set is current")

	recorded, ok := h.recordedConfig("c1")
	require.True(t, ok)
	require.True(t, resourcev2.SameConnectionClientConfig(recorded, listedConnection("c1", "One", "https://one")),
		"the record is still what the set was attached under")
	h.watchRefresh()

	require.Equal(t, []credentialCall{{plugin: failurePlugin, connections: []string{"c1"}}}, h.hook.revocations(),
		"so the change that the plugin made after the set was attached is found by the refresh")
}

// Only a connected answer that names the connection that was asked for is recorded: another connection's configuration is not
// this one's, and an answer that is a failure, or is not connected, says nothing of what a client was made from.
func TestOnlyAConnectedAnswerThatNamesTheConnectionAskedForIsRecorded(t *testing.T) {
	one, other := listedConnection("c1", "One", "https://one"), listedConnection("c2", "Two", "https://two")
	for _, tc := range []struct {
		name   string
		answer types.ConnectionStatus
	}{
		{"an answer that names another connection", types.ConnectionStatus{Status: types.ConnectionStatusConnected, Connection: &other}},
		{"an answer that is a failure", types.ConnectionStatus{Status: types.ConnectionStatusFailed, Connection: &one}},
		{"an answer that is not connected", types.ConnectionStatus{Status: types.ConnectionStatusDisconnected, Connection: &one}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newBindingHarness(t, one, other)
			h.binds.bind("c1", "cred-1")
			h.startsAs(func(string) (types.ConnectionStatus, error) { return tc.answer, nil })

			_ = h.startErr("c1")

			for _, id := range []string{"c1", "c2"} {
				_, recorded := h.recordedConfig(id)
				require.False(t, recorded, "%s is recorded", id)
			}
			require.True(t, h.binds.hasRecorded("c1"), "the plugin acknowledged the set")
		})
	}
}

// A start that is no longer admitted when the plugin answers (its caller gave up) records nothing: the answer is nobody's.
func TestAnAnswerThatComesAfterTheCallerGaveUpIsNotRecorded(t *testing.T) {
	h := newBindingHarness(t, listedConnection("c1", "One", "https://one"))
	h.binds.bind("c1", "cred-1")
	ctx, giveUp := context.WithCancel(testInvocationContext())
	t.Cleanup(giveUp)
	h.startsAs(func(id string) (types.ConnectionStatus, error) {
		giveUp()
		return h.connected(id), nil
	})

	_, err := h.ctrl.StartConnection(ctx, failurePlugin, "c1")

	require.ErrorIs(t, err, context.Canceled)
	_, recorded := h.recordedConfig("c1")
	require.False(t, recorded)
}

// A record is kept only in the generation of the plugin that is current: a generation that ended keeps none, and the one that
// replaced it holds none of it.
func TestARecordOfAGenerationThatEndedIsNotKept(t *testing.T) {
	h := newBindingHarness(t, listedConnection("c1", "One", "https://one"))
	h.ctrl.pluginsMu.RLock()
	ended := h.ctrl.plugins[failurePlugin]
	h.ctrl.pluginsMu.RUnlock()
	registerMockPlugin(h.ctrl, failurePlugin, h.provider)

	h.ctrl.rememberCredentialAttachment(failurePlugin, ended, listedConnection("c1", "One", "https://one"))

	_, recorded := h.recordedConfig("c1")
	require.False(t, recorded)
	h.ctrl.pluginsMu.RLock()
	defer h.ctrl.pluginsMu.RUnlock()
	require.Empty(t, ended.credentialConfigs)
}

// The record is made under pluginsMu, which guards it, and under no other lock of the controller: the start waits for pluginsMu
// to record what the plugin answered (the test holds a read lock from the moment the provider answers, so the start passes its
// admission check, which reads, and waits at the record, which writes) and holds nothing that a call into the controller needs.
// Another write of pluginsMu comes after the record, so where the start waits is told by the answer, which the start stamps right
// after the record: without the lock it would go on, stamp it, and wait later.
func TestTheRecordOfAnAttachmentIsMadeUnderPluginsMuAndNoOtherLockOfTheController(t *testing.T) {
	h := newBindingHarness(t, listedConnection("c1", "One", "https://one"))
	h.binds.bind("c1", "cred-1")
	answered := make(chan struct{})
	release := sync.OnceFunc(h.ctrl.pluginsMu.RUnlock)
	t.Cleanup(func() {
		select {
		case <-answered:
			release()
		default:
		}
	})
	answer := h.connection("c1")
	h.startsAs(func(string) (types.ConnectionStatus, error) {
		h.ctrl.pluginsMu.RLock()
		close(answered)
		return types.ConnectionStatus{Status: types.ConnectionStatusConnected, Connection: &answer}, nil
	})
	started := newCallScope(t).goCall(startCall(h.ctrl, failurePlugin, "c1"))
	awaitSignal(t, answered, "the provider to answer the start")
	require.Eventually(t, func() bool {
		if h.ctrl.pluginsMu.TryRLock() {
			h.ctrl.pluginsMu.RUnlock()
			return false
		}
		return true
	}, callTimeout, time.Millisecond, "the start to wait for pluginsMu to record what the plugin answered")
	require.True(t, answer.LastRefresh.IsZero(), "the start waits at the record, and has not gone on to stamp the answer")

	require.Empty(t, heldControllerLocks(h.ctrl, "pluginsMu"), "no other lock of the controller is held while the start waits")

	release()
	require.NoError(t, awaitDone(t, started, "the start"))
	_, recorded := h.recordedConfig("c1")
	require.True(t, recorded)
}
