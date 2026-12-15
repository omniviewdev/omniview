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

const (
	hostedEnvironment = "env-host"
	hostedType        = "gadgets/connection"
)

// hosted is a policy over the estate whose host also records one population of its own, in an environment that no connection reads.
func hosted(options ...access.Option) *access.Policy {
	options = append([]access.Option{
		access.WithAgents(accesstest.NewAgents(key("p1", "a"), key("p2", "c"))),
		access.WithHost(accesstest.Hosted(hostedEnvironment, hostedType)),
	}, options...)
	return access.New(estate(), options...)
}

// askedOf is a host source that counts how often the host is asked what it records of itself.
type askedOf struct {
	access.HostSource
	asked int
}

func (a *askedOf) ObserveHost(ctx context.Context) (access.Observation, error) {
	a.asked++
	return a.HostSource.ObserveHost(ctx)
}

func TestHostEnvironmentIsReadByTheHostAndByAWindow(t *testing.T) {
	for _, tc := range []struct {
		name   string
		caller invocation.Principal
	}{
		{"host", host()},
		{"window", window()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reach, err := hosted().Reach(t.Context(), tc.caller, targets(access.HostKey()))

			require.NoError(t, err)
			require.Equal(t, []access.Connection{{Key: access.HostKey(), Reason: access.Reads}}, reach.Connections())
			require.Equal(t, []graphhistory.Population{population(hostedEnvironment, hostedType)}, reach.Allow())
		})
	}
}

func TestHostEnvironmentIsReadByNoPluginNoAgentAndNoAutomation(t *testing.T) {
	for _, tc := range []struct {
		name   string
		caller invocation.Principal
	}{
		{"plugin-ui of p1", pluginUI("p1")},
		{"plugin p1", plugin("p1")},
		{"agent", agent()},
		{"automation", automation("p1", "a")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := &askedOf{HostSource: accesstest.Hosted(hostedEnvironment, hostedType)}
			policy := access.New(estate(), access.WithAgents(accesstest.NewAgents(key("p1", "a"))), access.WithHost(source))

			named, err := policy.Reach(t.Context(), tc.caller, targets(access.HostKey()))
			require.NoError(t, err)
			require.Equal(t, []access.Connection{{Key: access.HostKey(), Reason: access.NotPermitted}}, named.Connections())
			require.Empty(t, named.Allow(), "the population of the host is not in what the caller may ask the history for")

			expanded, err := policy.Reach(t.Context(), tc.caller, nil)
			require.NoError(t, err)
			require.NotContains(t, keysOf(expanded), access.HostKey(), "a call that names none learns of no source the caller may not read")
			for _, read := range expanded.Allow() {
				require.NotEqual(t, graphhistory.Environment(hostedEnvironment), read.Environment)
			}
			require.Zero(t, source.asked, "the host is not asked what it records of itself for a caller that may not read it")
		})
	}
}

// What the host records of itself says what its connections are called and what they reach, so a caller that may not read a connection must not be told of it: the answer
// of such a caller is the same whether the host records a connection node, records nothing, or has no source of its own at all.
func TestHostEnvironmentTellsACallerThatMayNotReadItNothingWhateverTheHostRecords(t *testing.T) {
	without := access.New(estate(), access.WithAgents(accesstest.NewAgents(key("p1", "a"), key("p2", "c"))))
	for name, host := range map[string]access.HostSource{
		"the host records a node":   accesstest.Hosted(hostedEnvironment, hostedType),
		"the host records nothing":  accesstest.HostFailing(access.ErrNotConnected),
		"the host cannot be read":   accesstest.HostFailing(errors.New("not now")),
		"the host has listed none":  accesstest.HostFailing(nil),
		"the host has a second one": accesstest.Hosted("env-another", hostedType, "omniview/credential"),
	} {
		with := access.New(estate(), access.WithAgents(accesstest.NewAgents(key("p1", "a"), key("p2", "c"))), access.WithHost(host))
		for caller, principal := range map[string]invocation.Principal{
			"plugin-ui of p1": pluginUI("p1"), "plugin p2": plugin("p2"), "agent": agent(), "automation": automation("p1", "a"),
		} {
			for what, named := range map[string][]invocation.Target{
				"naming no target":                 nil,
				"naming the host":                  targets(access.HostKey()),
				"naming the host and a connection": targets(access.HostKey(), key("p1", "a")),
			} {
				want, err := without.Reach(t.Context(), principal, named)
				require.NoError(t, err)
				got, err := with.Reach(t.Context(), principal, named)
				require.NoError(t, err)
				require.Equal(t, want.Allow(), got.Allow(), "%s, %s, %s: the populations the history may be asked for", name, caller, what)
				require.Equal(t, want.Connections(), got.Connections(), "%s, %s, %s: the connections the call is told of", name, caller, what)
			}
		}
	}
}

func TestHostEnvironmentIsReadLastByACallThatNamesNoTargetAndOnlyForAKindThatMay(t *testing.T) {
	reach, err := hosted().Reach(t.Context(), window(), nil)

	require.NoError(t, err)
	keys := keysOf(reach)
	require.Equal(t, access.HostKey(), keys[len(keys)-1])
	require.Equal(t, population(hostedEnvironment, hostedType), reach.Allow()[len(reach.Allow())-1])
	require.Len(t, keys, 5, "the four connections of the estate and the host's own source")
}

func TestHostEnvironmentNamesItsResourcesInTheHostsTerms(t *testing.T) {
	reach, err := hosted().Reach(t.Context(), window(), targets(access.HostKey()))
	require.NoError(t, err)
	address := resourcev2.ResourceAddress{
		Provider: access.HostPlugin, Authority: access.HostAuthority, Type: hostedType, Scope: []resourcev2.ScopeEntry{{Dimension: "plugin", Value: "p1"}}, ID: "p1/a",
	}
	reference := resourcev2.ResourceReference{Address: address, Incarnation: nil}
	scope := access.ScopeKey(address.Scope)

	ref, why := reach.Ref(access.HostPlugin, resourcev2.AccessRoute{Connection: access.HostConnection}, reference)
	location, located := reach.Locate(graphhistory.Ref{Environment: hostedEnvironment, Type: hostedType, Scope: scope, Name: "p1/a"})

	require.Equal(t, access.Reads, why)
	require.Equal(t, graphhistory.Ref{Environment: hostedEnvironment, Type: hostedType, Scope: scope, Name: "p1/a"}, ref)
	require.True(t, located)
	require.Equal(t, access.Location{
		PluginID: access.HostPlugin, Route: resourcev2.AccessRoute{Connection: access.HostConnection}, Reference: reference,
	}, location)
}

func TestHostEnvironmentResourcesCannotBeNamedByACallerThatMayNotReadThem(t *testing.T) {
	address := resourcev2.ResourceAddress{Provider: access.HostPlugin, Authority: access.HostAuthority, Type: hostedType, Scope: nil, ID: "p1/a"}
	reference := resourcev2.ResourceReference{Address: address, Incarnation: nil}
	route := resourcev2.AccessRoute{Connection: access.HostConnection}

	for _, caller := range []invocation.Principal{pluginUI("p1"), plugin("p1"), agent(), automation("p1", "a")} {
		reach, err := hosted().Reach(t.Context(), caller, targets(access.HostKey(), key("p1", "a")))
		require.NoError(t, err)

		_, why := reach.Ref(access.HostPlugin, route, reference)
		_, located := reach.Locate(graphhistory.Ref{Environment: hostedEnvironment, Type: hostedType, Scope: "", Name: "p1/a"})

		require.Equal(t, access.NotPermitted, why)
		require.False(t, located, "what the host records of itself is named for no caller that may not read it")
	}
}

func TestHostEnvironmentIsNoConnectionOfThePerson(t *testing.T) {
	nothingIsRecorded := func(string, string) bool { return false }

	reach, err := hosted(access.WithRecording(nothingIsRecorded)).Reach(t.Context(), window(), nil)

	require.NoError(t, err)
	require.Equal(t, []graphhistory.Population{population(hostedEnvironment, hostedType)}, reach.Allow(),
		"the person's switch of the recording of a connection says nothing of what the host records of itself")
	reasons := reasons(reach)
	require.Equal(t, access.Reads, reasons[access.HostKey()])
	require.Equal(t, access.NotObserved, reasons[key("p1", "a")])
}

func TestHostEnvironmentIsNotCountedInTheBoundOnConnections(t *testing.T) {
	policy := access.New(accesstest.NewSources(many(access.MaxConnections+1, "pods")...), access.WithHost(accesstest.Hosted(hostedEnvironment, hostedType)))

	reach, err := policy.Reach(t.Context(), window(), nil)

	require.NoError(t, err)
	connections := reach.Connections()
	require.Len(t, connections, access.MaxConnections+2)
	require.Equal(t, access.Capped, connections[access.MaxConnections].Reason, "the connection that passes the bound is capped")
	require.Equal(t, access.Connection{Key: access.HostKey(), Reason: access.Reads}, connections[access.MaxConnections+1],
		"and the host's own source is read after it, for it is no connection")
	require.Contains(t, reach.Allow(), population(hostedEnvironment, hostedType))
}

func TestHostEnvironmentThatReadsNothingIsListedWhenNamedAndLeftOutOtherwise(t *testing.T) {
	for _, tc := range []struct {
		name   string
		source access.HostSource
		want   access.Reason
	}{
		{"it has no source", nil, access.NotConnected},
		{"it records none", accesstest.HostFailing(access.ErrNotConnected), access.NotConnected},
		{"it cannot be read just now", accesstest.HostFailing(errors.New("not now")), access.NotObserved},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var options []access.Option
			if tc.source != nil {
				options = append(options, access.WithHost(tc.source))
			}
			policy := access.New(estate(), options...)

			named, err := policy.Reach(t.Context(), window(), targets(access.HostKey()))
			require.NoError(t, err)
			require.Equal(t, []access.Connection{{Key: access.HostKey(), Reason: tc.want}}, named.Connections())
			require.Empty(t, named.Allow())

			expanded, err := policy.Reach(t.Context(), window(), nil)
			require.NoError(t, err)
			require.Len(t, expanded.Allow(), 3, "the connections of the estate read as they did")
			require.NotContains(t, keysOf(expanded), access.HostKey(), "a call that names no source is told of none that reads nothing: it did not ask for it")
		})
	}
}

func TestHostEnvironmentNotListedYetIsLeftOutOfACallThatNamesNoTargetAndNotOneThatNamesIt(t *testing.T) {
	nothingYet := accesstest.HostFailing(nil)
	policy := access.New(estate(), access.WithHost(nothingYet))

	expanded, err := policy.Reach(t.Context(), window(), nil)
	require.NoError(t, err)
	require.NotContains(t, keysOf(expanded), access.HostKey())

	named, err := policy.Reach(t.Context(), window(), targets(access.HostKey()))
	require.NoError(t, err)
	require.Equal(t, []access.Connection{{Key: access.HostKey(), Reason: access.NeverRecorded}}, named.Connections(),
		"a call that asks for it is told why it reads nothing")
}
