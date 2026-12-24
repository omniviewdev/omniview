package access_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/access/accesstest"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func TestWideReachKeepsReaderPriorityAndNeverRestoresNarrowedTypes(t *testing.T) {
	kinds := typesOf(100)
	first := accesstest.Observing("p1", "a", "env-1", kinds...)
	first.Observed[0], first.Observed[99] = first.Observed[99], first.Observed[0]
	second := accesstest.Observing("p1", "b", "env-1", kinds...)
	all, err := access.New(accesstest.NewSources(first, second)).Reach(t.Context(), window(), nil)
	require.NoError(t, err)
	require.Equal(t, kinds[99], all.Allow()[0].Type)

	wide := all.Narrow(func(k access.Key, typ, _ string) bool {
		return typ != kinds[1] && (typ != kinds[0] || k.Connection == "b")
	})
	small := wide.Narrow(func(_ access.Key, typ, _ string) bool { return typ == kinds[0] })
	ref := graphhistory.Ref{Environment: "env-1", Type: kinds[0], Name: "item"}
	for _, reach := range []access.Reach{wide, small} {
		at, found := reach.Locate(ref)
		require.True(t, found)
		require.Equal(t, "b", at.Route.Connection)
		require.Equal(t, "authority-of-b", at.Reference.Address.Authority)
		back, why := reach.Ref(at.PluginID, at.Route, at.Reference)
		require.Equal(t, access.Reads, why)
		require.Equal(t, ref, back)
		require.False(t, reach.Observes(first.Key, kinds[0]))
		_, found = reach.Locate(graphhistory.Ref{Environment: "env-1", Type: kinds[1], Name: "item"})
		require.False(t, found)
	}
	original, found := all.Locate(ref)
	require.True(t, found)
	require.Equal(t, "a", original.Route.Connection)
}

func TestWideLocatorKeepsTheFirstMatchAcrossAnUnorderedTail(t *testing.T) {
	kinds := typesOf(80)
	source := accesstest.Observing("p1", "a", "env-1", kinds...)
	source.Observed[17].Scopes = []string{"n=one", "n=two"}
	source.Observed[78].Type = "apps"
	source.Observed[79].Type = kinds[17]
	reach, err := access.New(accesstest.NewSources(source)).Reach(t.Context(), window(), nil)
	require.NoError(t, err)
	locate := reach.Locator()
	for _, pop := range reach.Allow() {
		ref := graphhistory.Ref{Environment: pop.Environment, Type: pop.Type, Scope: pop.Scope}
		location, found := locate(ref)
		if ref.Type == kinds[17] && ref.Scope == "" {
			require.False(t, found, "a later observation cannot grant every scope of an earlier type")
			continue
		}
		require.True(t, found, "%+v", ref)
		require.Equal(t, ref.Type, location.Reference.Address.Type)
	}
	for _, typ := range []string{"apps", kinds[56], kinds[0], kinds[77]} {
		ref := graphhistory.Ref{Environment: "env-1", Type: typ, Name: "item"}
		location, found := locate(ref)
		require.True(t, found)
		back, why := reach.Ref(location.PluginID, location.Route, location.Reference)
		require.Equal(t, access.Reads, why)
		require.Equal(t, ref, back)
	}
}

func TestLocatorRequiresCanonicalScopeKeys(t *testing.T) {
	reach, err := access.New(estate()).Reach(t.Context(), window(), targets(key("p1", "a")))
	require.NoError(t, err)
	locate := reach.Locator()
	for _, scope := range []string{
		"n=", "n=one-_.~", "n=two+words", "n=a%26b", "n=a%3Db&x=3", "n%2Bx=v",
		"=empty", "missing", "n=a=b", "n=a&", "n=a&n=b", "x=a&n=b", "n=%61", "n=unescaped space",
	} {
		_, parseErr := graphhistory.ParseScopeKey(scope)
		location, found := locate(graphhistory.Ref{Environment: "env-1", Type: "pods", Scope: scope, Name: "web"})
		require.Equal(t, parseErr == nil, found, "scope %q", scope)
		if found {
			require.Equal(t, scope, access.ScopeKey(location.Reference.Address.Scope))
		}
	}
}

func TestLocatorPreservesFirstCoveringReaderAcrossScopeOrder(t *testing.T) {
	first := accesstest.Observing("p1", "a", "env-1", "pods", "sets")
	first.Observed[0].Scopes = []string{"n=one", "n=two"}
	first.Observed[1].Scopes = []string{"n=three", "n=four"}
	second := accesstest.Observing("p1", "b", "env-1", "pods", "sets")
	second.Observed[0].Scopes = []string{"n=two", "n=three"}
	reach, err := access.New(accesstest.NewSources(first, second)).Reach(t.Context(), window(), nil)
	require.NoError(t, err)
	locate := reach.Locator()

	for _, test := range []struct{ kind, scope, connection string }{
		{"pods", "n=one", "a"}, {"sets", "n=two", "b"}, {"pods", "n=three", "b"},
		{"pods", "n=one", "a"}, {"pods", "n=two", "a"}, {"pods", "n=one", "a"},
		{"pods", "n=four", ""}, {"sets", "n=four", "a"}, {"sets", "n=three", "a"},
	} {
		got, ok := locate(graphhistory.Ref{Environment: "env-1", Type: test.kind, Scope: test.scope, Name: "web"})
		require.Equal(t, test.connection != "", ok, "%+v", test)
		require.Equal(t, test.connection, got.Route.Connection, "%+v", test)
	}
}

func TestLocatorKeepsScopeAndEnvironmentChecksBetweenAdjacentReads(t *testing.T) {
	source := accesstest.Observing("p1", "a", "env-1", "pods", "sets")
	source.Observed[0].Scopes = []string{"n=one", "n=two"}
	reach, err := access.New(accesstest.NewSources(source)).Reach(t.Context(), window(), nil)
	require.NoError(t, err)
	locate := reach.Locator()
	for _, tc := range []struct {
		env, kind, scope string
		found            bool
	}{
		{"env-1", "pods", "n=one", true},
		{"env-2", "pods", "n=two", false},
		{"env-1", "pods", "", false},
		{"env-1", "sets", "", true},
		{"env-1", "pods", "n=three", false},
		{"env-1", "pods", "n=two", true},
	} {
		ref := graphhistory.Ref{Environment: graphhistory.Environment(tc.env), Type: tc.kind, Scope: tc.scope}
		got, ok := locate(ref)
		require.Equal(t, tc.found, ok, "%+v", tc)
		if ok {
			require.Equal(t, tc.kind, got.Reference.Address.Type)
			require.NotNil(t, got.Reference.Address.Scope)
			require.Equal(t, tc.scope, access.ScopeKey(got.Reference.Address.Scope))
		}
	}
}

func TestLocatorSingleScopeCostsOneLookup(t *testing.T) {
	reach, err := access.New(estate()).Reach(t.Context(), window(), targets(key("p1", "a")))
	require.NoError(t, err)
	ref := graphhistory.Ref{Environment: "env-1", Type: "pods", Scope: "namespace=shop", Name: "web"}
	var got access.Location
	var ok bool
	single := testing.AllocsPerRun(20, func() { got, ok = reach.Locate(ref) })
	require.True(t, ok)
	want := got
	sequence := testing.AllocsPerRun(20, func() { got, ok = reach.Locator()(ref) })
	require.True(t, ok)
	require.Equal(t, want, got)
	require.LessOrEqual(t, sequence, single, "the first scope should not need a decode map")
}

func TestLocatorRechecksTheReaderAndReturnsIndependentAddresses(t *testing.T) {
	pods := accesstest.Observing("p1", "a", "env-1", "pods")
	pods.Observed[0].Scopes = []string{"namespace=two+words"}
	sets := accesstest.Observing("p2", "b", "env-2", "sets")
	reach, err := access.New(accesstest.NewSources(pods, sets)).Reach(t.Context(), window(), nil)
	require.NoError(t, err)
	locate := reach.Locator()

	ref := graphhistory.Ref{Environment: "env-1", Type: "pods", Scope: "namespace=two+words", Name: "web"}
	pod, ok := locate(ref)
	require.True(t, ok)
	pod.Reference.Address.Scope[0].Value = "changed"
	ref.Type = "sets"
	_, ok = locate(ref)
	require.False(t, ok, "the same scope does not grant another type in this environment")
	ref.Environment, ref.Name = "env-2", "api"
	set, ok := locate(ref)
	require.True(t, ok)
	require.Equal(t, "b", set.Route.Connection)
	require.Equal(t, "authority-of-b", set.Reference.Address.Authority)
	require.Equal(t, "api", set.Reference.Address.ID)
	pod.Reference.Address.Scope = append(pod.Reference.Address.Scope, resourcev2.ScopeEntry{Dimension: "extra", Value: "local"})
	require.Equal(t, []resourcev2.ScopeEntry{{Dimension: "namespace", Value: "two words"}}, set.Reference.Address.Scope)

	ref.Scope = "namespace=two%20words"
	for range 2 {
		_, ok = locate(ref)
		require.False(t, ok, "a non-canonical key must never turn into a successful lookup")
	}
}

func TestReachNarrowIntersectsReadersAndPopulations(t *testing.T) {
	all, err := access.New(estate()).Reach(t.Context(), window(), nil)
	require.NoError(t, err)
	pods := all.Narrow(func(k access.Key, typ, _ string) bool {
		return k.Connection == "a" && typ == "pods"
	})
	require.Equal(t, []graphhistory.Population{population("env-1", "pods")}, pods.Allow())
	// Connection b observes the very same population. Neither another connection
	// nor a second filter can restore a reader that was removed.
	second := pods.Narrow(func(k access.Key, typ, _ string) bool {
		return k.Connection == "b" || typ == "nodes"
	})
	require.Empty(t, second.Allow())
	_, found := second.Locate(graphhistory.Ref{Environment: "env-1", Type: "pods", Name: "p"})
	require.False(t, found)
	require.Len(t, all.Allow(), 3)
	require.Len(t, pods.Allow(), 1)
}

func TestEachKindReadsWhatItsRuleAllowsAndNoMore(t *testing.T) {
	reading, idle := access.Reads, access.NeverRecorded
	jobs := []access.Unobserved{{Type: "jobs", Reason: access.Pending}}
	cluster1 := []graphhistory.Population{population("env-1", "nodes"), population("env-1", "pods")}
	everything := append(append([]graphhistory.Population(nil), cluster1...), population("env-2", "deployments"))
	for _, tc := range []struct {
		name   string
		caller invocation.Principal
		want   []access.Connection
		allow  []graphhistory.Population
	}{
		{"host", host(), []access.Connection{
			{Key: key("p1", "a"), Reason: reading}, {Key: key("p1", "b"), Reason: reading},
			{Key: key("p1", "idle"), Reason: idle, Unobserved: jobs}, {Key: key("p2", "c"), Reason: reading},
		}, everything},
		{"window", window(), []access.Connection{
			{Key: key("p1", "a"), Reason: reading}, {Key: key("p1", "b"), Reason: reading},
			{Key: key("p1", "idle"), Reason: idle, Unobserved: jobs}, {Key: key("p2", "c"), Reason: reading},
		}, everything},
		{"plugin-ui of p1", pluginUI("p1"), []access.Connection{
			{Key: key("p1", "a"), Reason: reading}, {Key: key("p1", "b"), Reason: reading}, {Key: key("p1", "idle"), Reason: idle, Unobserved: jobs},
		}, cluster1},
		{"plugin p1", plugin("p1"), []access.Connection{
			{Key: key("p1", "a"), Reason: reading}, {Key: key("p1", "b"), Reason: reading}, {Key: key("p1", "idle"), Reason: idle, Unobserved: jobs},
		}, cluster1},
		{"plugin p2", plugin("p2"), []access.Connection{{Key: key("p2", "c"), Reason: reading}},
			[]graphhistory.Population{population("env-2", "deployments")}},
		{"agent", agent(), []access.Connection{{Key: key("p1", "a"), Reason: reading}, {Key: key("p2", "c"), Reason: reading}}, everything},
		{"automation of a of p1", automation("p1", "a"), []access.Connection{{Key: key("p1", "a"), Reason: reading}}, cluster1},
		{"automation of c of p2", automation("p2", "c"), []access.Connection{{Key: key("p2", "c"), Reason: reading}},
			[]graphhistory.Population{population("env-2", "deployments")}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reach, err := withAgents(estate()).Reach(t.Context(), tc.caller, nil)

			require.NoError(t, err)
			require.Equal(t, tc.want, reach.Connections(), "a call that names none reads every connection the caller may read, and lists no other")
			require.Equal(t, tc.allow, reach.Allow())
		})
	}
}

// No principal that the host issues holds no kind, so one that does stands for a kind that has no rule: the table test of
// the package walks every kind the invocation package exports, and gives each a rule.
func TestAKindWithNoRuleIsDeniedAndReadsNothing(t *testing.T) {
	for _, tc := range []struct {
		name    string
		targets []invocation.Target
	}{
		{"names none", nil},
		{"names a connection", targets(key("p1", "a"))},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reach, err := withAgents(estate()).Reach(t.Context(), invocation.Principal{}, tc.targets)

			require.ErrorIs(t, err, access.ErrDenied)
			require.Empty(t, reach.Allow())
			require.Empty(t, reach.Connections(), "a caller that is refused learns of no connection")
		})
	}
}

// A grant is for one connection. An automation reads it, and a connection that it names and the grant does not is listed as not permitted, whether or not the
// host has it; the connections that it does not name are left out, so that it learns of none it may not read.
func TestAnAutomationReadsItsGrantsConnectionAndNoOther(t *testing.T) {
	policy := withAgents(estate())
	everyConnection := targets(key("p1", "a"), key("p1", "b"), key("p1", "idle"), key("p2", "c"), key("p9", "gone"))

	reach, err := policy.Reach(t.Context(), automation("p1", "a"), everyConnection)

	require.NoError(t, err)
	require.Equal(t, []access.Connection{
		{Key: key("p1", "a"), Reason: access.Reads},
		{Key: key("p1", "b"), Reason: access.NotPermitted},
		{Key: key("p1", "idle"), Reason: access.NotPermitted},
		{Key: key("p2", "c"), Reason: access.NotPermitted},
		{Key: key("p9", "gone"), Reason: access.NotPermitted},
	}, reach.Connections(), "a connection that the grant does not name is refused by the rules, not asked of the host, and is refused the same way whether or not the host has it")
	require.Equal(t, []graphhistory.Population{population("env-1", "nodes"), population("env-1", "pods")}, reach.Allow())

	reach, err = policy.Reach(t.Context(), automation("p1", "a"), nil)

	require.NoError(t, err)
	require.Equal(t, []access.Key{key("p1", "a")}, keysOf(reach), "a call that names none reads the grant's connection, and no other is listed")
}

func TestAnAutomationWhoseConnectionIsNotOpenReadsNothing(t *testing.T) {
	policy := withAgents(estate())
	gone := automation("p1", "gone")

	require.NoError(t, policy.Admits(gone), "the kind has a rule: whether its connection is open is for the host to say")
	reach, err := policy.Reach(t.Context(), gone, nil)

	require.NoError(t, err)
	require.Empty(t, reach.Connections(), "no connection is open that the grant names")
	require.Empty(t, reach.Allow())

	reach, err = policy.Reach(t.Context(), gone, targets(key("p1", "gone")))

	require.NoError(t, err)
	require.Equal(t, []access.Connection{{Key: key("p1", "gone"), Reason: access.NotConnected}}, reach.Connections())
	require.Empty(t, reach.Allow())
}

func TestAnAutomationAndAnAgentAreAdmittedByTheirOwnRules(t *testing.T) {
	require.NoError(t, access.New(estate()).Admits(automation("p1", "a")), "an automation needs no policy for agents")
	require.ErrorIs(t, access.New(estate()).Admits(agent()), access.ErrDenied)
	require.NoError(t, withAgents(estate()).Admits(agent()), "an agent is admitted once the host gave the policy a policy for agents")
	require.NoError(t, withAgents(estate()).Admits(agentOf("session-2")), "whichever session it is: what a session reads is the reach's to say, and admission asks the policy nothing")
	require.ErrorIs(t, withAgents(estate()).Admits(agentOf("")), access.ErrDenied, "but not an agent that has no session")
}

// An agent reads through its session. The policy for agents says what each session reads, so the call of another session lists as not permitted what a call of the first session reads, and a call
// of a session the policy does not know reads nothing: a call that names connections lists each as not permitted, and one that names none lists none.
func TestAnAgentReadsWhatThePolicyAllowsItsSessionAndAnotherSessionReadsNone(t *testing.T) {
	allowed := accesstest.NewAgents("session-1", key("p1", "a"), key("p2", "c")).Also("session-2", key("p1", "b"))
	policy := access.New(estate(), access.WithAgents(allowed))
	named := targets(key("p1", "a"), key("p1", "b"), key("p2", "c"))
	for _, tc := range []struct {
		name    string
		session string
		reads   []access.Key
		reasons []access.Reason
	}{
		{"the session that may read two connections", "session-1", []access.Key{key("p1", "a"), key("p2", "c")}, []access.Reason{access.Reads, access.NotPermitted, access.Reads}},
		{"a call of the same session reads the same", "session-1", []access.Key{key("p1", "a"), key("p2", "c")}, []access.Reason{access.Reads, access.NotPermitted, access.Reads}},
		{"a second session that may read another connection", "session-2", []access.Key{key("p1", "b")}, []access.Reason{access.NotPermitted, access.Reads, access.NotPermitted}},
		{"a session that the policy does not know", "session-3", nil, []access.Reason{access.NotPermitted, access.NotPermitted, access.NotPermitted}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			naming, err := policy.Reach(t.Context(), agentOf(tc.session), named)
			require.NoError(t, err)
			var got []access.Reason
			for _, connection := range naming.Connections() {
				got = append(got, connection.Reason)
			}
			require.Equal(t, tc.reasons, got, "each connection the call names is listed, as read or as not permitted")

			expanded, err := policy.Reach(t.Context(), agentOf(tc.session), nil)
			require.NoError(t, err)
			require.Equal(t, tc.reads, append([]access.Key(nil), keysOf(expanded)...), "a call that names none lists only what the session reads")
		})
	}
	_, err := policy.Reach(t.Context(), agentOf(""), named)
	require.ErrorIs(t, err, access.ErrDenied, "a call that names no session is refused as a kind that has no rule is")
}

// What an agent is told must not depend on what its session may not read: the answer is the same whether or not a connection the session may not read exists. The two worlds hold the
// connection the session reads, and one holds besides the connections that it may not read, which are open, observe types or are not open. The answers are compared for a call that names
// none, one that names each of them and one that names them with the connection it reads; the host is asked of the connection it reads and of no other.
func TestAnAgentIsAnsweredTheSameWhetherOrNotAConnectionItsSessionMayNotReadExists(t *testing.T) {
	allowed := accesstest.NewAgents(agentSession, key("p1", "a"))
	counted := &counting{Sources: accesstest.NewSources(accesstest.Observing("p1", "a", "env-1", "pods", "nodes")), observed: 0}
	without := access.New(counted, access.WithAgents(allowed))
	hidden := &counting{Sources: estate(), observed: 0}
	with := access.New(hidden, access.WithAgents(allowed))
	for name, asked := range map[string][]invocation.Target{
		"naming none": nil,
		"naming the connection the session reads":     targets(key("p1", "a")),
		"naming one it may not read that is open":     targets(key("p1", "b")),
		"naming one it may not read that is not open": targets(key("p1", "not-open")),
		"naming one that observes nothing":            targets(key("p1", "idle")),
		"naming one of another plugin":                targets(key("p2", "c")),
		"naming them all with the one it reads":       targets(key("p1", "b"), key("p2", "c"), key("p1", "idle"), key("p1", "a"), key("p1", "not-open")),
		"naming one type of one it may not read":      {narrowed("p1", "b", "pods")},
	} {
		t.Run(name, func(t *testing.T) {
			hidden.observed, counted.observed = 0, 0
			absent, err := without.Reach(t.Context(), agent(), asked)
			require.NoError(t, err)
			present, err := with.Reach(t.Context(), agent(), asked)
			require.NoError(t, err)

			require.Equal(t, absent.Connections(), present.Connections())
			require.Equal(t, absent.Allow(), present.Allow())
			require.Equal(t, counted.observed, hidden.observed, "the host is asked about the same connections in both worlds: the ones the session reads")
		})
	}
}

func TestANamedTargetThatTheRulesRefuseIsNotPermittedWhetherOrNotItExists(t *testing.T) {
	policy := withAgents(estate())
	named := []access.Key{key("p2", "c"), key("p2", "gone"), key("p1", "gone")}

	reach, err := policy.Reach(t.Context(), plugin("p1"), targets(named...))

	require.NoError(t, err)
	require.Equal(t, []access.Connection{
		{Key: key("p2", "c"), Reason: access.NotPermitted},
		{Key: key("p2", "gone"), Reason: access.NotPermitted},
		{Key: key("p1", "gone"), Reason: access.NotConnected},
	}, reach.Connections(), "the rules refuse a connection of another plugin the same way whether or not the host has it")
	require.Empty(t, reach.Allow())

	reach, err = policy.Reach(t.Context(), agent(), targets(key("p1", "b"), key("p1", "gone"), key("p1", "a")))

	require.NoError(t, err)
	require.Equal(t, []access.Connection{
		{Key: key("p1", "b"), Reason: access.NotPermitted},
		{Key: key("p1", "gone"), Reason: access.NotPermitted},
		{Key: key("p1", "a"), Reason: access.Reads},
	}, reach.Connections(), "an agent reads only what its policy allows")
	require.Equal(t, []graphhistory.Population{population("env-1", "nodes"), population("env-1", "pods")}, reach.Allow())

	reach, err = policy.Reach(t.Context(), window(), targets(key("p2", "c"), key("p9", "gone")))

	require.NoError(t, err)
	require.Equal(t, []access.Connection{{Key: key("p2", "c"), Reason: access.Reads}, {Key: key("p9", "gone"), Reason: access.NotConnected}},
		reach.Connections(), "a window may read any connection, and one the host does not have is not connected")
}

func TestAPluginThatHasNoNameAndAnAgentWithNoPolicyReadNothing(t *testing.T) {
	nameless := invocation.NewScope(invocation.KindPlugin).Principal()
	reach, err := access.New(estate()).Reach(t.Context(), nameless, targets(key("p1", "a"), key("", "a")))
	require.NoError(t, err)
	require.Equal(t, []access.Connection{
		{Key: key("p1", "a"), Reason: access.NotPermitted}, {Key: key("", "a"), Reason: access.NotPermitted},
	}, reach.Connections())

	for _, named := range [][]invocation.Target{nil, targets(key("p1", "a"))} {
		_, err = access.New(estate()).Reach(t.Context(), agent(), named)
		require.ErrorIs(t, err, access.ErrDenied, "a policy that was given no agent policy lets an agent read nothing, and refuses it")
		require.ErrorIs(t, access.New(estate()).Admits(agent()), access.ErrDenied)
	}
}

func TestAConnectionThatReadsNothingSaysWhy(t *testing.T) {
	jobs := []access.Unobserved{{Type: "jobs", Reason: access.Pending}}
	reach, err := access.New(estate()).Reach(t.Context(), window(), []invocation.Target{
		target("p1", "gone"),
		target("p1", "idle"),
		narrowed("p1", "idle", "jobs"),
		narrowed("p1", "idle", "pods"),
		narrowed("p1", "a", "jobs"),
		narrowed("p1", "a", "pods"),
	})

	require.NoError(t, err)
	require.Equal(t, []access.Connection{
		{Key: key("p1", "gone"), Reason: access.NotConnected},
		{Key: key("p1", "idle"), Reason: access.NeverRecorded, Unobserved: jobs},
		{Key: key("p1", "idle"), Reason: access.NotObserved, Unobserved: jobs},
		{Key: key("p1", "idle"), Reason: access.NeverRecorded, Unobserved: jobs},
		{Key: key("p1", "a"), Reason: access.NeverRecorded},
		{Key: key("p1", "a"), Reason: access.Reads},
	}, reach.Connections(), "a type of the plan that is not observed now is one to ask again, and any other was never recorded")
	require.Equal(t, []graphhistory.Population{population("env-1", "pods")}, reach.Allow())
}

func TestATargetNarrowsAConnectionToOneType(t *testing.T) {
	reach, err := access.New(estate()).Reach(t.Context(), window(), []invocation.Target{narrowed("p1", "a", "nodes"), target("p2", "c")})

	require.NoError(t, err)
	require.Equal(t, []graphhistory.Population{population("env-1", "nodes"), population("env-2", "deployments")}, reach.Allow())
	_, located := reach.Locate(graphhistory.Ref{Environment: "env-1", Type: "nodes", Scope: "", Name: "n"})
	require.True(t, located)
	_, located = reach.Locate(graphhistory.Ref{Environment: "env-1", Type: "pods", Scope: "", Name: "p"})
	require.False(t, located, "a type the target left out is not named")
	_, why := reach.Ref("p1", resourcev2.AccessRoute{Connection: "a"}, reference("pods", "p", nil))
	require.Equal(t, access.NeverRecorded, why, "nor is a root of that type")
}

func TestTwoConnectionsToOneClusterAreOneCopyOfEachResource(t *testing.T) {
	reach, err := access.New(estate()).Reach(t.Context(), window(), targets(key("p1", "a"), key("p1", "b"), key("p2", "c")))

	require.NoError(t, err)
	require.Equal(t, []graphhistory.Population{
		population("env-1", "nodes"), population("env-1", "pods"), population("env-2", "deployments"),
	}, reach.Allow(), "what both observe of one cluster is in the list once")
	require.Equal(t, map[access.Key]access.Reason{
		key("p1", "a"): access.Reads, key("p1", "b"): access.Reads, key("p2", "c"): access.Reads,
	}, reasons(reach), "and both connections read")
}

func TestTheOrderOfTheTargetsChoosesTheConnectionThatNamesAResourceAndNotTheSet(t *testing.T) {
	ref := graphhistory.Ref{Environment: "env-1", Type: "pods", Scope: "", Name: "web"}
	policy := access.New(estate())

	forward, err := policy.Reach(t.Context(), window(), targets(key("p1", "a"), key("p1", "b")))
	require.NoError(t, err)
	backward, err := policy.Reach(t.Context(), window(), targets(key("p1", "b"), key("p1", "a")))
	require.NoError(t, err)

	require.ElementsMatch(t, forward.Allow(), backward.Allow())
	first, found := forward.Locate(ref)
	require.True(t, found)
	second, found := backward.Locate(ref)
	require.True(t, found)
	require.Equal(t, resourcev2.AccessRoute{Connection: "a"}, first.Route)
	require.Equal(t, "authority-of-a", first.Reference.Address.Authority)
	require.Equal(t, resourcev2.AccessRoute{Connection: "b"}, second.Route)
	require.Equal(t, "authority-of-b", second.Reference.Address.Authority)
	require.Equal(t, first.Reference.Address.ID, second.Reference.Address.ID, "it is the same resource through either")
}

func TestALocationNamesOnlyWhatAConnectionThatReadsObserves(t *testing.T) {
	member := accesstest.Observing("p1", "member", "env-1", "pods")
	member.Observed[0].Scopes = []string{"namespace=shop", "namespace=ops"}
	policy := access.New(accesstest.NewSources(member, accesstest.Observing("p2", "c", "env-2", "deployments")))
	reach, err := policy.Reach(t.Context(), window(), targets(key("p1", "member")))
	require.NoError(t, err)

	location, found := reach.Locate(graphhistory.Ref{Environment: "env-1", Type: "pods", Scope: "namespace=shop", Name: "web"})

	require.True(t, found)
	require.Equal(t, access.Location{
		PluginID: "p1",
		Route:    resourcev2.AccessRoute{Connection: "member"},
		Reference: resourcev2.ResourceReference{Address: resourcev2.ResourceAddress{
			Provider: "p1", Authority: "authority-of-member", Type: "pods",
			Scope: []resourcev2.ScopeEntry{{Dimension: "namespace", Value: "shop"}}, ID: "web",
		}, Incarnation: nil},
	}, location)
	for name, ref := range map[string]graphhistory.Ref{
		"a scope the connection did not list":   {Environment: "env-1", Type: "pods", Scope: "namespace=other", Name: "web"},
		"a type it does not observe":            {Environment: "env-1", Type: "nodes", Scope: "namespace=shop", Name: "n"},
		"another environment":                   {Environment: "env-2", Type: "pods", Scope: "namespace=shop", Name: "web"},
		"a connection that was not a target":    {Environment: "env-2", Type: "deployments", Scope: "", Name: "d"},
		"a scope key that is not one":           {Environment: "env-1", Type: "pods", Scope: "namespace=%zz", Name: "web"},
		"a population of another environment":   {Environment: "env-3", Type: "pods", Scope: "namespace=ops", Name: "web"},
		"a scope of an unlisted type, in a key": {Environment: "env-1", Type: "events", Scope: "", Name: "e"},
	} {
		_, found = reach.Locate(ref)
		require.False(t, found, name)
	}
}

func TestALocationDropsAScopeKeyThatIsNotOneEvenWhenAConnectionObservesEveryScope(t *testing.T) {
	reach, err := access.New(estate()).Reach(t.Context(), window(), targets(key("p1", "a")))
	require.NoError(t, err)

	_, found := reach.Locate(graphhistory.Ref{Environment: "env-1", Type: "pods", Scope: "namespace=%zz", Name: "web"})

	require.False(t, found)
}

func TestARootIsNamedThroughTheConnectionThatObservesItsTypeAndScope(t *testing.T) {
	member := accesstest.Observing("p1", "member", "env-1", "pods")
	member.Observed[0].Scopes = []string{"namespace=shop"}
	reach, err := access.New(accesstest.NewSources(member, accesstest.Observing("p1", "a", "env-1", "nodes"))).Reach(
		t.Context(), window(), targets(key("p1", "member"), key("p1", "a")))
	require.NoError(t, err)
	shop := []resourcev2.ScopeEntry{{Dimension: "namespace", Value: "shop"}}

	ref, why := reach.Ref("p1", resourcev2.AccessRoute{Connection: "member"}, reference("pods", "web", shop))
	require.Equal(t, access.Reads, why)
	require.Equal(t, graphhistory.Ref{Environment: "env-1", Type: "pods", Scope: "namespace=shop", Name: "web"}, ref)

	for name, tc := range map[string]struct {
		connection string
		root       resourcev2.ResourceReference
		why        access.Reason
	}{
		"a scope the connection did not list": {
			"member", reference("pods", "web", []resourcev2.ScopeEntry{{Dimension: "namespace", Value: "ops"}}), access.Unlisted,
		},
		"a type it does not observe":           {"member", reference("nodes", "n", nil), access.NeverRecorded},
		"another connection of the call":       {"a", reference("pods", "web", shop), access.NeverRecorded},
		"a connection that is not in the call": {"b", reference("nodes", "n", nil), access.NotPermitted},
	} {
		_, why = reach.Ref("p1", resourcev2.AccessRoute{Connection: tc.connection}, tc.root)
		require.Equal(t, tc.why, why, name)
	}
	_, why = reach.Ref("p2", resourcev2.AccessRoute{Connection: "member"}, reference("pods", "web", shop))
	require.Equal(t, access.NotPermitted, why, "a plugin names a connection with the connection")
}

// A root says why it cannot be named: the connection that is not read gives its own reason, and of a type it plans and does not observe now it says to ask again.
func TestARootThatCannotBeNamedSaysWhy(t *testing.T) {
	idle := accesstest.Observing("p1", "idle", "env-1")
	idle.Unobserved = []access.Unobserved{{Type: "jobs", Reason: access.Refused}}
	reading := accesstest.Observing("p1", "reading", "env-1", "pods")
	reading.Unobserved = []access.Unobserved{{Type: "jobs", Reason: access.Pending}}
	reach, err := access.New(accesstest.NewSources(idle, reading)).Reach(
		t.Context(), window(), targets(key("p1", "idle"), key("p1", "reading"), key("p1", "gone")))
	require.NoError(t, err)

	for name, tc := range map[string]struct {
		connection string
		typ        string
		why        access.Reason
	}{
		"a type of the plan of a connection that reads nothing": {"idle", "jobs", access.NotObserved},
		"another type of a connection that reads nothing":       {"idle", "pods", access.NeverRecorded},
		"a type of the plan of a connection that reads":         {"reading", "jobs", access.NotObserved},
		"another type of a connection that reads":               {"reading", "secrets", access.NeverRecorded},
		"a connection that is not open":                         {"gone", "pods", access.NotConnected},
	} {
		_, why := reach.Ref("p1", resourcev2.AccessRoute{Connection: tc.connection}, reference(tc.typ, "x", nil))
		require.Equal(t, tc.why, why, name)
	}
	require.Equal(t, []access.Unobserved{{Type: "jobs", Reason: access.Refused}}, reach.Connections()[0].Unobserved, "and why the type is not read is told with the connection")
	require.Equal(t, []access.Unobserved{{Type: "jobs", Reason: access.Pending}}, reach.Connections()[1].Unobserved)
}

func TestAReachThatNamedNoConnectionThatReadsNamesNoResource(t *testing.T) {
	reach, err := access.New(estate()).Reach(t.Context(), plugin("p1"), targets(key("p2", "c"), key("p1", "idle")))
	require.NoError(t, err)

	require.Empty(t, reach.Allow())
	_, found := reach.Locate(graphhistory.Ref{Environment: "env-2", Type: "deployments", Scope: "", Name: "d"})
	require.False(t, found)
	_, why := reach.Ref("p2", resourcev2.AccessRoute{Connection: "c"}, reference("deployments", "d", nil))
	require.Equal(t, access.NotPermitted, why)
	var nothing access.Reach
	require.Empty(t, nothing.Allow())
	require.Empty(t, nothing.Connections())
	_, found = nothing.Locate(graphhistory.Ref{Environment: "env-1", Type: "pods", Scope: "", Name: "p"})
	require.False(t, found)
}

func TestAConnectionTheHostCannotObserveIsToAskAgainAndAnEndedCallFails(t *testing.T) {
	broken := failing{Sources: estate(), key: key("p1", "b"), err: errors.New("the catalog could not be read")}
	policy := access.New(broken)

	reach, err := policy.Reach(t.Context(), window(), targets(key("p1", "a"), key("p1", "b"), key("p2", "c")))

	require.NoError(t, err)
	require.Equal(t, access.NotObserved, reasons(reach)[key("p1", "b")], "one connection that cannot be read does not fail the call")
	require.Equal(t, access.Reads, reasons(reach)[key("p1", "a")])
	require.Equal(t, access.Reads, reasons(reach)[key("p2", "c")])
	require.Len(t, reach.Allow(), 3)

	ended, cancel := context.WithCancel(t.Context())
	cancel()
	broken.err = ended.Err()
	reach, err = access.New(broken).Reach(ended, window(), targets(key("p1", "a"), key("p1", "b"), key("p2", "c")))

	require.ErrorIs(t, err, context.Canceled, "a call that ended is failed, and not answered as one that reads nothing")
	require.Empty(t, reach.Allow())
}

func TestTheCapOnConnectionsIsToldAndEverythingAfterItIsNotAsked(t *testing.T) {
	sources := &counting{Sources: accesstest.NewSources(many(access.MaxConnections+8, "pods")...), observed: 0}

	reach, err := access.New(sources).Reach(t.Context(), host(), nil)

	require.NoError(t, err)
	require.Len(t, reach.Allow(), access.MaxConnections)
	require.Len(t, reach.Connections(), access.MaxConnections+8)
	for i, connection := range reach.Connections() {
		want := access.Reads
		if i >= access.MaxConnections {
			want = access.Capped
		}
		require.Equal(t, want, connection.Reason, "connection %d", i)
	}
	require.Equal(t, key("p1", "c032"), reach.Connections()[access.MaxConnections].Key, "the first one that would pass the bound is the first listed as capped")
	require.Equal(t, access.MaxConnections+1, sources.observed, "the host is asked about the one that passed the bound and about no one after it")
}

func TestFilteredWalkDoesNotObserveCatalogsAfterTheCap(t *testing.T) {
	scope := invocation.NewScope(invocation.KindHost)
	ctx, err := invocation.NewBoundary(nil).Admit(scope.Context(t.Context()), "graph.path", target("p1", "c000"))
	require.NoError(t, err)
	request, ok := invocation.FromContext(ctx)
	require.True(t, ok)
	connections := many(access.MaxConnections+2, "pods")
	last := connections[len(connections)-1].Key
	keep := func(access.Location) bool { return true }
	for _, linked := range []bool{false, true} {
		sources := &counting{Sources: failing{
			Sources: accesstest.NewSources(connections...), key: last, err: errors.New("catalog unavailable"),
		}}
		policy := access.New(sources)
		var reach access.Reach
		if linked {
			reach, err = policy.LinkWalk().Extend(ctx, request, access.Reach{}, sources.Connected(),
				func(string, string) bool { return true }, func(access.Key) bool { return false }, keep)
		} else {
			reach, err = policy.ExpandedWhere(ctx, &request, keep)
		}
		require.NoError(t, err)
		require.Equal(t, access.Capped, reasons(reach)[last], "an unavailable catalog after the cut is capped, not stalled")
		require.Equal(t, access.MaxConnections+1, sources.observed, "only the first connection over the limit is observed")
	}
}

func TestTheCapOnConnectionsCountsOnlyTheConnectionsThatRead(t *testing.T) {
	connections := many(access.MaxConnections, "pods")
	for i := range 10 {
		idle := accesstest.Observing("p1", "idle"+string(rune('a'+i)), "env-idle")
		connections = append(connections, idle)
	}

	reach, err := access.New(accesstest.NewSources(connections...)).Reach(t.Context(), host(), nil)

	require.NoError(t, err)
	require.Len(t, reach.Allow(), access.MaxConnections)
	reading, idle := 0, 0
	for _, connection := range reach.Connections() {
		switch connection.Reason {
		case access.Reads:
			reading++
		case access.NeverRecorded:
			idle++
		case access.NotConnected, access.NotObserved, access.NotPermitted, access.Capped:
			t.Errorf("%v is listed as %q", connection.Key, connection.Reason)
		}
	}
	require.Equal(t, access.MaxConnections, reading)
	require.Equal(t, 10, idle, "a connection that reads nothing is not one the cap cuts")
}

func TestTheCapOnPopulationsIsToldAndAConnectionReadsWholeOrNotAtAll(t *testing.T) {
	reachOf := func(second, third int) access.Reach {
		sources := accesstest.NewSources(
			accesstest.Observing("p1", "a", "env-a", typesOf(1000)...),
			accesstest.Observing("p1", "b", "env-b", typesOf(second)...),
			accesstest.Observing("p1", "c", "env-c", typesOf(third)...),
		)
		reach, err := access.New(sources).Reach(t.Context(), host(), nil)
		require.NoError(t, err)
		return reach
	}

	fits := reachOf(graphhistory.MaxAllow-1000, 0)
	require.Len(t, fits.Allow(), graphhistory.MaxAllow, "exactly as many populations as the history reads fit")
	require.Equal(t, access.Reads, reasons(fits)[key("p1", "b")])

	over := reachOf(graphhistory.MaxAllow-1000+1, 1)
	require.Len(t, over.Allow(), 1000, "a connection that would pass the bound adds none of its populations")
	require.Equal(t, access.Reads, reasons(over)[key("p1", "a")])
	require.Equal(t, access.Capped, reasons(over)[key("p1", "b")])
	require.Equal(t, access.Capped, reasons(over)[key("p1", "c")], "and neither does one after it, whatever it holds")
}

func TestTheCapOnPopulationsIsTheCapAfterTheUnion(t *testing.T) {
	sources := accesstest.NewSources(
		accesstest.Observing("p1", "a", "env-1", typesOf(1000)...),
		accesstest.Observing("p1", "b", "env-1", typesOf(1000)...),
		accesstest.Observing("p1", "c", "env-1", typesOf(1024)...),
		accesstest.Observing("p1", "d", "env-1", typesOf(1025)...),
	)

	reach, err := access.New(sources).Reach(t.Context(), host(), nil)

	require.NoError(t, err)
	require.Len(t, reach.Allow(), 1024, "three connections to one cluster hold 1,024 populations, where 3,024 would not fit")
	require.Equal(t, map[access.Key]access.Reason{
		key("p1", "a"): access.Reads, key("p1", "b"): access.Reads, key("p1", "c"): access.Reads, key("p1", "d"): access.Capped,
	}, reasons(reach))
}

func TestAnExpandedListFollowsTheOrderOfPluginAndConnection(t *testing.T) {
	reach, err := access.New(estate()).Reach(t.Context(), host(), nil)

	require.NoError(t, err)
	require.Equal(t, []access.Key{key("p1", "a"), key("p1", "b"), key("p1", "idle"), key("p2", "c")}, keysOf(reach))
	require.Equal(t, []graphhistory.Population{
		population("env-1", "nodes"), population("env-1", "pods"), population("env-2", "deployments"),
	}, reach.Allow(), "the union follows the same order")
}

func TestAReachDoesNotChangeWhatTheHostHolds(t *testing.T) {
	sources := estate()
	policy := access.New(sources)
	first, err := policy.Reach(t.Context(), window(), nil)
	require.NoError(t, err)
	allow := append([]graphhistory.Population(nil), first.Allow()...)

	second, err := policy.Reach(t.Context(), window(), targets(key("p1", "a"), key("p1", "b")))
	require.NoError(t, err)

	require.Equal(t, allow, first.Allow(), "a reach is not changed by another")
	require.Len(t, second.Allow(), 2)
	observed, err := sources.Observe(t.Context(), "p1", "a")
	require.NoError(t, err)
	require.Len(t, observed.Types, 2, "nor is what the host holds")
}

func TestAReachAllocatesTheSameOnEveryCall(t *testing.T) {
	policy := access.New(estate())
	caller := window()
	one := targets(key("p1", "a"))
	ask := func() {
		if _, err := policy.Reach(context.Background(), caller, one); err != nil {
			t.Error(err)
		}
	}
	ask()

	first := testing.AllocsPerRun(1, ask)
	later := testing.AllocsPerRun(1000, ask)

	require.InDelta(t, first, later, 0.5, "the allocations of a call do not grow with the calls before it")
}

func reference(typ, id string, scope []resourcev2.ScopeEntry) resourcev2.ResourceReference {
	return resourcev2.ResourceReference{
		Address:     resourcev2.ResourceAddress{Provider: "p1", Authority: "any", Type: typ, Scope: scope, ID: id},
		Incarnation: nil,
	}
}
