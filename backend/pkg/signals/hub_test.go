package signals

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/signals/hubtest"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

func key(plugin, connection string) access.Key {
	return access.Key{Plugin: plugin, Connection: connection}
}

func newHub(t *testing.T, providers hubtest.Providers, policy Policy) *Hub {
	t.Helper()
	h, err := New(Config{Providers: providers, Policy: policy, Preferences: nil})
	require.NoError(t, err)
	return h
}

func TestNewRefusesAMissingPort(t *testing.T) {
	policy := hubtest.Policy(nil)
	_, err := New(Config{Providers: nil, Policy: policy, Preferences: nil})
	require.Error(t, err)
	_, err = New(Config{Providers: hubtest.Providers{}, Policy: nil, Preferences: nil})
	require.Error(t, err)
}

func testReach(t *testing.T, h *Hub, caller invocation.Principal, key access.Key) (signals.Provider, error) {
	t.Helper()
	r := newReader(t.Context(), caller, 0)
	defer h.release(r)
	return h.reach(r, key)
}

func TestAutomationCannotUseItsGrantToQueryAnotherConnection(t *testing.T) {
	fake := hubtest.NewFake()
	grantKey, other := key(hubtest.Alpha, "a1"), key(hubtest.Alpha, "other")
	h := newHub(t, hubtest.Providers{hubtest.Alpha: fake}, hubtest.Policy([]access.Key{grantKey, other}))
	caller := invocation.ForAutomation(invocation.NewGrantHandle("grant-0001", grantKey.Plugin, grantKey.Connection)).Principal()

	// A plugin-wide provider would let an external caller query "other" using only the grant for "a1".
	type rawLookup interface {
		Reach(context.Context, invocation.Principal, access.Key) (signals.Provider, error)
	}
	require.NotImplements(t, (*rawLookup)(nil), h)
	_, err := testReach(t, h, caller, grantKey)
	require.NoError(t, err)
	provider, err := testReach(t, h, caller, other)
	require.ErrorIs(t, err, NewError(ClassDenied))
	require.Nil(t, provider)
	require.Empty(t, fake.Queries())
}

func TestReachReturnsTheProviderForACallerThatMayReadTheConnection(t *testing.T) {
	fake := hubtest.NewFake()
	open := []access.Key{key(hubtest.Alpha, "a1")}
	h := newHub(t, hubtest.Providers{hubtest.Alpha: fake}, hubtest.Policy(open, open...))

	for _, caller := range []invocation.Principal{
		invocation.NewScope(invocation.KindHost).Principal(),
		invocation.ForPlugin(hubtest.Alpha).Principal(),
		invocation.ForAgent("session-1").Principal(),
	} {
		provider, err := testReach(t, h, caller, open[0])
		require.NoError(t, err)
		require.Same(t, fake, provider)
	}
}

// A caller that may not read the connection must learn nothing of it: the answer is the same for a connection that is open with a provider, one that is open without one, and
// one that does not exist, and the rules answer before the providers are asked.
func TestReachAnswersTheRulesBeforeAnythingTheHostKnows(t *testing.T) {
	open := []access.Key{key(hubtest.Alpha, "a1"), key(hubtest.Beta, "b1")}
	asked := &askedProviders{inner: hubtest.Providers{hubtest.Alpha: hubtest.NewFake()}}
	h := mustNew(t, Config{Providers: asked, Policy: hubtest.Policy(open), Preferences: nil})
	caller := invocation.ForPlugin(hubtest.Alpha).Principal() // Reads alpha only.

	var answers []error
	for _, refused := range []access.Key{key(hubtest.Beta, "b1"), key(hubtest.Beta, "not-open"), key("gamma", "g1")} {
		_, err := testReach(t, h, caller, refused)
		answers = append(answers, err)
	}

	for _, err := range answers {
		require.ErrorIs(t, err, NewError(ClassDenied))
		require.ErrorIs(t, err, access.ErrNotPermitted)
		require.Equal(t, answers[0].Error(), err.Error())
	}
	require.Zero(t, asked.calls.Load(), "the providers are asked only for a connection the rules allow")
}

func TestReachDeniesAnAgentThatHasNoPolicyAndAKindWithNoRule(t *testing.T) {
	fake := hubtest.NewFake()
	open := []access.Key{key(hubtest.Alpha, "a1")}
	h := newHub(t, hubtest.Providers{hubtest.Alpha: fake}, hubtest.Policy(open)) // The agents' policy reads nothing.

	agent := invocation.ForAgent("session-1").Principal()
	_, err := testReach(t, h, agent, open[0])
	require.ErrorIs(t, err, NewError(ClassDenied))

	var zero invocation.Principal
	_, err = testReach(t, h, zero, open[0])
	require.ErrorIs(t, err, NewError(ClassDenied))
	require.ErrorIs(t, err, access.ErrNotPermitted)
}

func TestReachSaysUnavailableForAConnectionThatMayBeReadAndHasNoProvider(t *testing.T) {
	open := []access.Key{key(hubtest.Alpha, "a1")}
	h := newHub(t, hubtest.Providers{}, hubtest.Policy(open))
	host := invocation.NewScope(invocation.KindHost).Principal()

	_, err := testReach(t, h, host, open[0])

	require.ErrorIs(t, err, NewError(ClassUnavailable))
}

func TestReachAfterCloseIsUnavailableButStillDeniedForACallerThatMayNotRead(t *testing.T) {
	open := []access.Key{key(hubtest.Alpha, "a1")}
	h := newHub(t, hubtest.Providers{hubtest.Alpha: hubtest.NewFake()}, hubtest.Policy(open))
	h.Close()
	h.Close()

	_, err := testReach(t, h, invocation.NewScope(invocation.KindHost).Principal(), open[0])
	require.ErrorIs(t, err, NewError(ClassUnavailable))

	_, err = testReach(t, h, invocation.ForPlugin(hubtest.Beta).Principal(), open[0])
	require.ErrorIs(t, err, NewError(ClassDenied))
}

func TestPreferTakesThePreferencesChoiceAndFallsBackToNativeFirst(t *testing.T) {
	native := hubtest.Source(hubtest.Beta)
	remote := signals.Source{PluginID: hubtest.Alpha, ConnectionID: "", ProviderID: hubtest.Alpha, DatasourceUID: "d1", DatasourceKind: "k", Native: false}
	candidates := []signals.Source{remote, native}
	policy := hubtest.Policy(nil)

	byDefault := newHub(t, hubtest.Providers{}, policy)
	require.Equal(t, 1, byDefault.Prefer(key(hubtest.Alpha, "a1"), "cpu", candidates), "a native source comes first, though its plugin id is later")

	chosen := mustNew(t, Config{Providers: hubtest.Providers{}, Policy: policy, Preferences: fixedChoice(0)})
	require.Equal(t, 0, chosen.Prefer(key(hubtest.Alpha, "a1"), "cpu", candidates))

	outOfRange := mustNew(t, Config{Providers: hubtest.Providers{}, Policy: policy, Preferences: fixedChoice(7)})
	require.Equal(t, 1, outOfRange.Prefer(key(hubtest.Alpha, "a1"), "cpu", candidates))
}

func TestNativeFirstOrdersByPluginThenDatasource(t *testing.T) {
	source := func(plugin, datasource string, native bool) signals.Source {
		return signals.Source{PluginID: plugin, ConnectionID: "", ProviderID: plugin, DatasourceUID: datasource, DatasourceKind: "k", Native: native}
	}
	candidates := []signals.Source{source("beta", "d2", false), source("beta", "d1", false), source("alpha", "d9", false)}
	require.Equal(t, 2, NativeFirst{}.Prefer(key("x", "y"), "cpu", candidates))
	require.Equal(t, 1, NativeFirst{}.Prefer(key("x", "y"), "cpu", candidates[:2]))
}

func mustNew(t *testing.T, config Config) *Hub {
	t.Helper()
	h, err := New(config)
	require.NoError(t, err)
	return h
}

// askedProviders counts the questions put to the providers.
type askedProviders struct {
	inner hubtest.Providers
	calls atomic.Int64
}

func (a *askedProviders) Provider(plugin string) (signals.Provider, bool) {
	a.calls.Add(1)
	return a.inner.Provider(plugin)
}

type fixedChoice int

func (f fixedChoice) Prefer(access.Key, string, []signals.Source) int { return int(f) }
