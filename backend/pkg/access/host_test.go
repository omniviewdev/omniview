package access_test

import (
	"context"
	"errors"
	"testing"
	"time"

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

// windows are the two windows a test calls with, and the realm that says which of them the host created: the first, which is the host's own, and the second, which is not (a
// page of a browser, or a session of the audit gateway).
type windows struct{ created, browser invocation.Principal }

func newWindows() windows { return windows{created: window(), browser: window()} }

// HostWindow says that the host created the one window of the realm that it created, which is what the realm of the host does.
func (w windows) HostWindow(principal invocation.Principal) bool {
	return principal == w.created
}

// hosted is a policy over the estate whose host also records one population of its own, in an environment that no connection reads, and whose realm made the window the
// test names.
func hosted(w windows, options ...access.Option) *access.Policy {
	options = append([]access.Option{
		access.WithAgents(accesstest.NewAgents(agentSession, key("p1", "a"), key("p2", "c"))),
		access.WithHost(accesstest.Hosted(hostedEnvironment, hostedType)),
		access.WithHostWindows(w),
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

func TestHostEnvironmentIsReadByTheHostAndByAWindowTheHostCreated(t *testing.T) {
	w := newWindows()
	for _, tc := range []struct {
		name   string
		caller invocation.Principal
	}{
		{"host", host()},
		{"a window the host created", w.created},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reach, err := hosted(w).Reach(t.Context(), tc.caller, targets(access.HostKey()))

			require.NoError(t, err)
			require.Equal(t, []access.Connection{{Key: access.HostKey(), Reason: access.Reads}}, reach.Connections())
			require.Equal(t, []graphhistory.Population{population(hostedEnvironment, hostedType)}, reach.Allow())
		})
	}
}

func TestHostEnvironmentIsReadByNoPluginNoAgentNoAutomationAndNoOtherWindow(t *testing.T) {
	w := newWindows()
	for _, tc := range []struct {
		name   string
		caller invocation.Principal
	}{
		{"plugin-ui of p1", pluginUI("p1")},
		{"plugin p1", plugin("p1")},
		{"agent", agent()},
		{"a window the host did not create: a page of a browser or a session of the audit gateway", w.browser},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := &askedOf{HostSource: accesstest.Hosted(hostedEnvironment, hostedType, "omniview/credential", "omniview/issuer")}
			policy := access.New(estate(), access.WithAgents(accesstest.NewAgents(agentSession, key("p1", "a"))), access.WithHost(source), access.WithHostWindows(w))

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

	t.Run("automation", func(t *testing.T) {
		_, err := hosted(w).Reach(t.Context(), invocation.Principal{}, targets(access.HostKey()))
		require.ErrorIs(t, err, access.ErrDenied)
	})

	t.Run("a policy with no realm of windows: only the host", func(t *testing.T) {
		policy := access.New(estate(), access.WithHost(accesstest.Hosted(hostedEnvironment, hostedType)))

		own, err := policy.Reach(t.Context(), host(), targets(access.HostKey()))
		require.NoError(t, err)
		require.Equal(t, access.Reads, own.Connections()[0].Reason)
		created, err := policy.Reach(t.Context(), w.created, targets(access.HostKey()))
		require.NoError(t, err)
		require.Equal(t, access.NotPermitted, created.Connections()[0].Reason, "no window is known to be the host's, so none reads it")
	})
}

// The policy for agents decides the connections of a session and not the host's own source: a policy that lets the session read the host's own key, as one that lets it read every connection
// would, gives the agent none of what the host records of itself, named or not, and the host is not asked.
func TestAnAgentWhosePolicyAllowsTheHostsOwnKeyStillReadsNoneOfTheHost(t *testing.T) {
	w := newWindows()
	source := &askedOf{HostSource: accesstest.Hosted(hostedEnvironment, hostedType)}
	policy := access.New(estate(), access.WithAgents(accesstest.NewAgents(agentSession, key("p1", "a"), access.HostKey())), access.WithHost(source), access.WithHostWindows(w))

	named, err := policy.Reach(t.Context(), agent(), targets(access.HostKey()))
	require.NoError(t, err)
	require.Equal(t, []access.Connection{{Key: access.HostKey(), Reason: access.NotPermitted}}, named.Connections())
	require.Empty(t, named.Allow())
	require.False(t, policy.Permits(agent(), access.HostKey()))

	expanded, err := policy.Reach(t.Context(), agent(), nil)
	require.NoError(t, err)
	require.Equal(t, []access.Key{key("p1", "a")}, keysOf(expanded), "a call that names none is not told of the host's own source")
	require.Zero(t, source.asked, "the host is not asked what it records of itself for an agent")
}

// What the host records of itself says what its connections are called and what they reach, so a caller that may not read it must not be told of it: the answer of such a
// caller is the same whether the host records a connection node, records nothing, or has no source of its own at all.
func TestHostEnvironmentTellsACallerThatMayNotReadItNothingWhateverTheHostRecords(t *testing.T) {
	w := newWindows()
	without := access.New(estate(), access.WithAgents(accesstest.NewAgents(agentSession, key("p1", "a"), key("p2", "c"))), access.WithHostWindows(w))
	for name, source := range map[string]access.HostSource{
		"the host records a node":   accesstest.Hosted(hostedEnvironment, hostedType),
		"the host records nothing":  accesstest.HostFailing(access.ErrNotConnected),
		"the host cannot be read":   accesstest.HostFailing(errors.New("not now")),
		"the host has listed none":  accesstest.HostFailing(nil),
		"the host has a second one": accesstest.Hosted("env-another", hostedType, "omniview/credential"),
	} {
		with := hosted(w, access.WithHost(source))
		for caller, principal := range map[string]invocation.Principal{
			"plugin-ui of p1": pluginUI("p1"), "plugin p2": plugin("p2"), "agent": agent(), "a window the host did not create": w.browser,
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

// Permits is the rule of a caller's kind for one connection without asking the host anything, and it says yes to no caller that a Reach lists as not permitted: the host's own
// source is narrowed to the host and the windows it created in both, so that they agree.
func TestPermitsAgreesWithTheReachOnTheHostEnvironmentForEveryKindOfCaller(t *testing.T) {
	w := newWindows()
	policy := hosted(w)
	callers := map[string]invocation.Principal{
		"host": host(), "a window the host created": w.created, "a window it did not": w.browser, "plugin-ui of p1": pluginUI("p1"), "plugin p1": plugin("p1"), "agent": agent(),
		"automation": invocation.ForAutomation(invocation.NewGrantHandle("grant-0001", "p1", "a")).Principal(),
	}
	for name, caller := range callers {
		reach, err := policy.Reach(t.Context(), caller, targets(access.HostKey()))

		require.NoError(t, err, name)
		require.Equal(t, reasons(reach)[access.HostKey()] != access.NotPermitted, policy.Permits(caller, access.HostKey()), name)
	}
	require.True(t, policy.Permits(host(), access.HostKey()))
	require.True(t, policy.Permits(w.created, access.HostKey()))
	require.False(t, policy.Permits(w.browser, access.HostKey()), "a page of a browser is a window, and the rule of its kind alone would say yes")
}

// deadlineProbe is a host source that notes the deadline of the context it was asked with.
type deadlineProbe struct {
	access.HostSource
	deadline time.Time
	had      bool
}

func (d *deadlineProbe) ObserveHost(ctx context.Context) (access.Observation, error) {
	d.deadline, d.had = ctx.Deadline()
	return d.HostSource.ObserveHost(ctx)
}

// The host's own source waits on no plugin, so the walk gives it none of the deadline it gives each connection's catalog, and none of the budget of the walk is cut for it: it is
// asked with the context of the call, and a host that cannot be read schedules no retry.
func TestHostEnvironmentIsAskedWithTheContextOfTheCallAndHasNoDeadlineOfItsOwn(t *testing.T) {
	w := newWindows()
	probe := &deadlineProbe{HostSource: accesstest.Hosted(hostedEnvironment, hostedType), deadline: time.Time{}, had: false}
	policy := access.New(estate(), access.WithHost(probe), access.WithHostWindows(w))

	_, err := policy.Reach(t.Context(), w.created, nil)
	require.NoError(t, err)
	require.False(t, probe.had, "a call with no deadline asks the host's own source with none")

	called, cancel := context.WithTimeout(t.Context(), time.Hour)
	defer cancel()
	want, _ := called.Deadline()
	_, err = policy.Reach(called, w.created, targets(access.HostKey(), key("p1", "a")))
	require.NoError(t, err)
	require.True(t, probe.had)
	require.Equal(t, want, probe.deadline, "the deadline is the call's, whole: no share of the budget of the walk is cut for the host's own source")

	failing := access.New(estate(), access.WithHost(accesstest.HostFailing(errors.New("not now"))), access.WithHostWindows(w))
	reach, err := failing.Reach(t.Context(), w.created, targets(access.HostKey()))
	require.NoError(t, err)
	require.Equal(t, access.NotObserved, reasons(reach)[access.HostKey()])
	require.True(t, reach.RetryAt().IsZero(), "nothing waits on the host's own source: no retry is scheduled for it")
}

// An admitted watch of every connection repeats the boundary's admission for the connections of plugins; the host's own source is no connection, so the rule of the caller's kind
// decides it, as for a read: a window the host created watches it, and no other window does.
func TestExpandedWatchReadsTheHostEnvironmentForAWindowTheHostCreatedAndForNoOtherWindow(t *testing.T) {
	allowAll := invocation.AuthorizeFunc(func(invocation.Principal, string, invocation.Target) error { return nil })
	admitted := func(scope *invocation.Scope) *invocation.Request {
		ctx, err := invocation.NewBoundary(allowAll).Admit(scope.Context(t.Context()), "graph.watch", invocation.Target{})
		require.NoError(t, err)
		request, ok := invocation.FromContext(ctx)
		require.True(t, ok)
		return &request
	}
	created, browser := invocation.ForWindow(nil, "", nil), invocation.ForWindow(nil, "", nil)
	policy := hosted(windows{created: created.Principal(), browser: browser.Principal()})

	reach, err := policy.ExpandedWatch(t.Context(), admitted(created))
	require.NoError(t, err)
	require.Equal(t, access.HostKey(), keysOf(reach)[len(keysOf(reach))-1])
	require.Contains(t, reach.Allow(), population(hostedEnvironment, hostedType))

	reach, err = policy.ExpandedWatch(t.Context(), admitted(browser))
	require.NoError(t, err)
	require.NotContains(t, keysOf(reach), access.HostKey())
	require.NotContains(t, reach.Allow(), population(hostedEnvironment, hostedType))
}

func TestHostEnvironmentIsReadLastByACallThatNamesNoTargetAndOnlyForACallerThatMay(t *testing.T) {
	w := newWindows()

	reach, err := hosted(w).Reach(t.Context(), w.created, nil)

	require.NoError(t, err)
	keys := keysOf(reach)
	require.Equal(t, access.HostKey(), keys[len(keys)-1])
	require.Equal(t, population(hostedEnvironment, hostedType), reach.Allow()[len(reach.Allow())-1])
	require.Len(t, keys, 5, "the four connections of the estate and the host's own source")

	elsewhere, err := hosted(w).Reach(t.Context(), w.browser, nil)
	require.NoError(t, err)
	require.NotContains(t, keysOf(elsewhere), access.HostKey())
	require.Len(t, elsewhere.Allow(), 3, "a page of a browser reads the connections of the estate as a window does, and not the host")
}

func TestHostEnvironmentNamesItsResourcesInTheHostsTerms(t *testing.T) {
	w := newWindows()
	reach, err := hosted(w).Reach(t.Context(), w.created, targets(access.HostKey()))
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
	w := newWindows()
	address := resourcev2.ResourceAddress{Provider: access.HostPlugin, Authority: access.HostAuthority, Type: hostedType, Scope: nil, ID: "p1/a"}
	reference := resourcev2.ResourceReference{Address: address, Incarnation: nil}
	route := resourcev2.AccessRoute{Connection: access.HostConnection}

	for _, caller := range []invocation.Principal{plugin("p1"), agent(), w.browser} {
		reach, err := hosted(w).Reach(t.Context(), caller, targets(access.HostKey(), key("p1", "a")))
		require.NoError(t, err)

		_, why := reach.Ref(access.HostPlugin, route, reference)
		_, located := reach.Locate(graphhistory.Ref{Environment: hostedEnvironment, Type: hostedType, Scope: "", Name: "p1/a"})

		require.Equal(t, access.NotPermitted, why)
		require.False(t, located, "what the host records of itself is named for no caller that may not read it")
	}
}

func TestHostEnvironmentIsNoConnectionOfThePerson(t *testing.T) {
	w := newWindows()
	nothingIsRecorded := func(string, string) bool { return false }

	reach, err := hosted(w, access.WithRecording(nothingIsRecorded)).Reach(t.Context(), w.created, nil)

	require.NoError(t, err)
	require.Equal(t, []graphhistory.Population{population(hostedEnvironment, hostedType)}, reach.Allow(),
		"the person's switch of the recording of a connection says nothing of what the host records of itself: the host says which of its populations are readable")
	reasons := reasons(reach)
	require.Equal(t, access.Reads, reasons[access.HostKey()])
	require.Equal(t, access.NotObserved, reasons[key("p1", "a")])
}

func TestHostEnvironmentIsNotCountedInTheBoundOnConnections(t *testing.T) {
	w := newWindows()
	policy := access.New(accesstest.NewSources(many(access.MaxConnections+1, "pods")...), access.WithHost(accesstest.Hosted(hostedEnvironment, hostedType)),
		access.WithHostWindows(w))

	reach, err := policy.Reach(t.Context(), w.created, nil)

	require.NoError(t, err)
	connections := reach.Connections()
	require.Len(t, connections, access.MaxConnections+2)
	require.Equal(t, access.Capped, connections[access.MaxConnections].Reason, "the connection that passes the bound is capped")
	require.Equal(t, access.Connection{Key: access.HostKey(), Reason: access.Reads}, connections[access.MaxConnections+1],
		"and the host's own source is read after it, for it is no connection")
	require.Contains(t, reach.Allow(), population(hostedEnvironment, hostedType))
}

func TestHostEnvironmentThatReadsNothingIsListedWhenNamedAndLeftOutOtherwise(t *testing.T) {
	w := newWindows()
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
			options := []access.Option{access.WithHostWindows(w)}
			if tc.source != nil {
				options = append(options, access.WithHost(tc.source))
			}
			policy := access.New(estate(), options...)

			named, err := policy.Reach(t.Context(), w.created, targets(access.HostKey()))
			require.NoError(t, err)
			require.Equal(t, []access.Connection{{Key: access.HostKey(), Reason: tc.want}}, named.Connections())
			require.Empty(t, named.Allow())

			expanded, err := policy.Reach(t.Context(), w.created, nil)
			require.NoError(t, err)
			require.Len(t, expanded.Allow(), 3, "the connections of the estate read as they did")
			require.NotContains(t, keysOf(expanded), access.HostKey(), "a call that names no source is told of none that reads nothing: it did not ask for it")
		})
	}
}

func TestHostEnvironmentNotListedYetIsLeftOutOfACallThatNamesNoTargetAndNotOneThatNamesIt(t *testing.T) {
	w := newWindows()
	policy := hosted(w, access.WithHost(accesstest.HostFailing(nil)))

	expanded, err := policy.Reach(t.Context(), w.created, nil)
	require.NoError(t, err)
	require.NotContains(t, keysOf(expanded), access.HostKey())

	named, err := policy.Reach(t.Context(), w.created, targets(access.HostKey()))
	require.NoError(t, err)
	require.Equal(t, []access.Connection{{Key: access.HostKey(), Reason: access.NeverRecorded}}, named.Connections(),
		"a call that asks for it is told why it reads nothing")
}
