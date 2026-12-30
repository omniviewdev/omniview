package mcprelay

import (
	"context"
	"sync"
	"testing"
	"testing/synctest"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/access/accesstest"
	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory/graphhistorytest"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// reachFixture is an authority whose relay is on, with the settings that it holds: every plugin and every connection is open to an agent until a test says otherwise.
func reachFixture(t *testing.T) (*Authority, Config) {
	t.Helper()
	authority := NewAuthority()
	config := DefaultConfig("shared-secret")
	config.Enabled = true
	config.GraphReads = true
	config.ids = listedAs(map[string][]string{"p1": {"a", "b"}, "p2": {"a", "c"}}) // The plugins list what the tests ask about.
	authority.UpdatePolicy(config)
	t.Cleanup(authority.Retire)
	return authority, config
}

// openedSession is a session that the authority knows, opened over the SDK's in-memory transport as the relay's listener opens one for a client.
type openedSession struct {
	// id is what the principal of every call of the session names as its session.
	id string
	// ctx is the context of a request of the session: the scope that [Authority.Session] gives it.
	ctx    context.Context
	native *mcp.ServerSession
	client *mcp.ClientSession
	// ended is closed when the SDK says that the session ended.
	ended <-chan struct{}
}

func openSession(t *testing.T, authority *Authority) openedSession {
	t.Helper()
	clientTransport, serverTransport := mcp.NewInMemoryTransports()
	native, err := mcp.NewServer(&mcp.Implementation{Name: "reach", Version: "1"}, nil).Connect(t.Context(), serverTransport, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = native.Close() })
	client, err := mcp.NewClient(&mcp.Implementation{Name: "client", Version: "1"}, nil).Connect(t.Context(), clientTransport, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	scope, err := authority.Session(authority.Authenticate(t.Context()), native)
	require.NoError(t, err)
	session, found := scope.Value(authoritySessionKey{}).(*authoritySession)
	require.True(t, found)
	return openedSession{id: session.id, ctx: scope, native: native, client: client, ended: session.ctx.Done()}
}

func agentOfSession(id string) invocation.Principal { return invocation.ForAgent(id).Principal() }

func TestGraphPopulationAdmissionRequiresAPolicyProofForThisCall(t *testing.T) {
	authority := NewAuthority()
	window := invocation.ForWindow(nil, "", nil)
	caller := window.Context(t.Context())
	population := invocation.Target{Provider: "kubernetes", Connection: "e1", ResourceType: "pods"}
	boundary := invocation.NewBoundary(authority)
	ctx, err := boundary.Admit(caller, graphquery.OperationFind, population)
	require.NoError(t, err)
	require.True(t, boundary.CoversGraphPopulation(ctx, graphquery.OperationFind, population))
	require.False(t, boundary.CoversGraphPopulation(ctx, graphquery.OperationDependents, population))
	require.False(t, invocation.NewBoundary(authority).CoversGraphPopulation(ctx, graphquery.OperationFind, population))
	require.False(t, boundary.CoversGraphPopulation(invocation.NewScope(invocation.KindHost).Context(ctx), graphquery.OperationFind, population))

	// This policy permits the population target and most of its members. It certifies no aggregate.
	partial := invocation.NewBoundary(invocation.AuthorizeFunc(func(_ invocation.Principal, _ string, target invocation.Target) error {
		if target.Object == "hidden" {
			return errAuthority
		}
		return nil
	}))
	ctx, err = partial.Admit(caller, graphquery.OperationFind, population)
	require.NoError(t, err)
	require.False(t, partial.CoversGraphPopulation(ctx, graphquery.OperationFind, population))
}

func TestGraphReachFollowsTheEffectiveResourceReadGroup(t *testing.T) {
	authority, config := reachFixture(t)
	session := openSession(t, authority)
	scope := Scope{PluginID: "kubernetes", ConnectionID: "prod"}
	const read = "kubernetes_resource_read"
	check := func(want bool) {
		t.Helper()
		authority.UpdatePolicy(config)
		require.Equal(t, want, authority.Reads(session.id, scope.PluginID, scope.ConnectionID))
	}
	config.GraphReads = false
	check(false)
	config.GraphReads = true
	check(true)
	require.NoError(t, config.SetToolOverride(Scope{}, read, ToolOverride{Enabled: new(false)}))
	check(false)
	require.NoError(t, config.ApplyPreset(scope, actions.PresetReadOnly))
	check(true)
	require.NoError(t, config.SetToolOverride(scope, read, ToolOverride{Enabled: new(false)}))
	check(false)
	require.NoError(t, config.ApplyPreset(scope, actions.PresetNone))
	require.NoError(t, config.SetToolOverride(scope, read, ToolOverride{Enabled: new(true)}))
	check(false)
	config.UserPresets["limited"] = UserPreset{Tools: []string{"kubernetes_resource_discover"}}
	require.NoError(t, config.ApplyPreset(scope, "limited"))
	check(false)
	require.NoError(t, config.ApplyPreset(scope, ""))
	require.NoError(t, config.ApplyPreset(Scope{}, actions.PresetNone))
	config.GraphReads = true
	require.NoError(t, config.SetToolOverride(Scope{}, read, ToolOverride{Enabled: new(true)}))
	check(false)
}

// An agent's session may read a connection when the plugin is switched on and the connection is allowed, as the relay says it of the connections it names to an agent, and the answer is
// read from the settings as they stand at the time of the call. A session that the authority does not know reads nothing: not the empty one, not one that was made up, and not the receipt of a
// credential, which is no session.
func TestASessionReadsWhatTheRelaysSettingsAllowAndNoSessionTheRelayDoesNotKnowReadsAnything(t *testing.T) {
	authority, config := reachFixture(t)
	session, another := openSession(t, authority), openSession(t, authority)
	receipt, found := authority.Authenticate(t.Context()).Value(authorityContextKey{}).(*authorityCall)
	require.True(t, found)
	blocked := ConnectionPolicy{Access: actions.AccessBlocked}
	allowed := ConnectionPolicy{Access: actions.AccessAllowed}

	for _, tc := range []struct {
		name   string
		change func(*Config)
		reads  map[[2]string]bool
	}{
		{"by default every plugin and connection", func(*Config) {}, map[[2]string]bool{{"p1", "a"}: true, {"p1", "b"}: true, {"p2", "a"}: true}},
		{"a plugin that is switched off", func(c *Config) { c.PluginEnabled["p1"] = false }, map[[2]string]bool{{"p1", "a"}: false, {"p1", "b"}: false, {"p2", "a"}: true}},
		{"a connection that is blocked", func(c *Config) {
			c.PluginEnabled["p1"] = true
			c.Connections["p1"] = map[string]ConnectionPolicy{"a": blocked}
		}, map[[2]string]bool{{"p1", "a"}: false, {"p1", "b"}: true, {"p2", "a"}: true}},
		{"every connection blocked by default, and one allowed", func(c *Config) {
			c.BlockConnectionsByDefault = true
			c.Connections["p1"] = map[string]ConnectionPolicy{"b": allowed}
		}, map[[2]string]bool{{"p1", "a"}: false, {"p1", "b"}: true, {"p2", "a"}: false}},
		{"an allowed connection of a plugin that is switched off", func(c *Config) { c.PluginEnabled["p1"] = false }, map[[2]string]bool{{"p1", "a"}: false, {"p1", "b"}: false, {"p2", "a"}: false}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.change(&config)
			authority.UpdatePolicy(config)

			for key, want := range tc.reads {
				require.Equal(t, want, authority.Reads(session.id, key[0], key[1]), "%v", key)
				require.Equal(t, want, authority.Reads(another.id, key[0], key[1]), "another session of the relay reads what its settings allow: %v", key)
				require.False(t, authority.Reads("", key[0], key[1]), "the empty session is none: %v", key)
				require.False(t, authority.Reads("a session that was made up", key[0], key[1]), "%v", key)
				require.False(t, authority.Reads(receipt.session, key[0], key[1]), "the receipt of a credential that opened no session reads nothing: %v", key)
				require.False(t, authority.Reads(receipt.principal.Session(), key[0], key[1]), "nor does the session its principal names: %v", key)
			}
		})
	}
}

// A session reads nothing from the moment the relay is switched off, its credential is retired, its token or port changes, its epoch is no longer the current one, or it ends, whichever way it ends:
// the transport of its client closes, or the listener says that it is closing. A session that opens after the relay was retired is a new one, and reads.
func TestASessionReadsNothingOnceTheRelayIsOffRetiredChangedOrTheSessionEnds(t *testing.T) {
	for _, tc := range []struct {
		name string
		end  func(t *testing.T, authority *Authority, config Config, session openedSession)
		// opensAgain says that the relay still takes a new session after it ended this one.
		opensAgain bool
	}{
		{"the relay is switched off", func(_ *testing.T, authority *Authority, config Config, _ openedSession) {
			config.Enabled = false
			authority.UpdatePolicy(config)
		}, false},
		{"the credential is retired", func(_ *testing.T, authority *Authority, _ Config, _ openedSession) { authority.Retire() }, true},
		{"the token changes", func(_ *testing.T, authority *Authority, config Config, _ openedSession) {
			config.Token = "another-secret"
			authority.UpdatePolicy(config)
		}, true},
		{"the port changes", func(_ *testing.T, authority *Authority, config Config, _ openedSession) {
			config.Port++
			authority.UpdatePolicy(config)
		}, true},
		{"the listener closes the session", func(t *testing.T, authority *Authority, _ Config, session openedSession) {
			require.NoError(t, authority.CloseSession(authority.Authenticate(t.Context()), session.native))
		}, true},
		{"the client goes away", func(t *testing.T, _ *Authority, _ Config, session openedSession) {
			require.NoError(t, session.client.Close())
			<-session.ended
		}, true},
		{"the relay is on and the epoch moved on", func(_ *testing.T, authority *Authority, _ Config, _ openedSession) {
			authority.mu.Lock()
			authority.epoch++
			authority.mu.Unlock()
		}, false},
		{"the settings say the relay is off though nothing retired the session", func(_ *testing.T, authority *Authority, _ Config, _ openedSession) {
			authority.mu.Lock()
			authority.cfg.Enabled = false
			authority.mu.Unlock()
		}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			authority, config := reachFixture(t)
			session := openSession(t, authority)
			require.True(t, authority.Reads(session.id, "p1", "a"), "the session reads before it ends")

			tc.end(t, authority, config, session)

			require.False(t, authority.Reads(session.id, "p1", "a"))
			require.False(t, authority.Reads(session.id, "p2", "b"), "and reads no connection of any plugin")
			if tc.opensAgain {
				require.True(t, authority.Reads(openSession(t, authority).id, "p1", "a"), "a session that opens after it is a new one")
			}
		})
	}
}

// The access policy asks the relay about the session of the call, for each connection, when it computes the reach: a connection that the relay's settings do not let the session read is listed as
// not permitted when the call names it and is not listed when it does not, the settings are read afresh by the next call, and another session or a call of no session reads none of it.
func TestTheAccessPolicyAsksTheRelayForTheSessionOfTheCall(t *testing.T) {
	authority, config := reachFixture(t)
	session := openSession(t, authority)
	sources := accesstest.NewSources(
		accesstest.Observing("p1", "a", "env-1", "pods"), accesstest.Observing("p1", "b", "env-1", "pods"), accesstest.Observing("p2", "c", "env-2", "deployments"),
	)
	policy := access.New(sources, access.WithAgents(authority))
	named := []invocation.Target{
		{Provider: "p1", Connection: "a"}, {Provider: "p1", Connection: "b"}, {Provider: "p2", Connection: "c"}, {Provider: "p2", Connection: "not-open"},
	}
	reasons := func(caller invocation.Principal, targets []invocation.Target) []access.Connection {
		t.Helper()
		reach, err := policy.Reach(t.Context(), caller, targets)
		require.NoError(t, err)
		return reach.Connections()
	}
	call := agentOfSession(session.id)

	require.Equal(t, []access.Connection{
		{Key: access.Key{Plugin: "p1", Connection: "a"}, Reason: access.Reads}, {Key: access.Key{Plugin: "p1", Connection: "b"}, Reason: access.Reads},
		{Key: access.Key{Plugin: "p2", Connection: "c"}, Reason: access.Reads}, {Key: access.Key{Plugin: "p2", Connection: "not-open"}, Reason: access.NotConnected},
	}, reasons(call, named), "by default the session reads every connection that is open, and one that is not is not connected")

	config.PluginEnabled["p2"] = false
	config.Connections["p1"] = map[string]ConnectionPolicy{"b": {Access: actions.AccessBlocked}}
	authority.UpdatePolicy(config)

	require.Equal(t, []access.Connection{
		{Key: access.Key{Plugin: "p1", Connection: "a"}, Reason: access.Reads}, {Key: access.Key{Plugin: "p1", Connection: "b"}, Reason: access.NotPermitted},
		{Key: access.Key{Plugin: "p2", Connection: "c"}, Reason: access.NotPermitted}, {Key: access.Key{Plugin: "p2", Connection: "not-open"}, Reason: access.NotPermitted},
	}, reasons(call, named), "a call that names them is told which the settings do not let its session read, the one that is not open as it tells the one that is, and the next call reads the new settings")
	require.Equal(t, []access.Connection{{Key: access.Key{Plugin: "p1", Connection: "a"}, Reason: access.Reads}}, reasons(call, nil), "a call that names none is told of none it may not read")

	require.Equal(t, reasons(call, nil), reasons(agentOfSession(session.id), nil), "another call of the session reads the same: each is a principal of its own")
	require.Len(t, reasons(agentOfSession(openSession(t, authority).id), nil), 1, "so does another session of the relay: the relay's settings are all there is to tell sessions apart")
	require.Empty(t, reasons(agentOfSession("a session that was made up"), nil), "a session that the relay does not know is told of no connection")
	for _, connection := range reasons(agentOfSession("a session that was made up"), named) {
		require.Equal(t, access.NotPermitted, connection.Reason, "and a call that names them is told that none is permitted")
	}
	_, err := policy.Reach(t.Context(), agentOfSession(""), nil)
	require.ErrorIs(t, err, access.ErrDenied, "a call that names no session is refused as a kind that has no rule is")

	require.NoError(t, authority.CloseSession(authority.Authenticate(t.Context()), session.native))
	require.Empty(t, reasons(call, nil), "a session that ended is told of no connection")
	for _, connection := range reasons(call, named) {
		require.Equal(t, access.NotPermitted, connection.Reason, "and a call that names them is told that none is permitted")
	}
}

// What an agent is told must not depend on what its session may not read: a connection that the relay's settings keep from it, a plugin that is switched off and a connection that does not exist
// are answered alike, for a call that names them and for one that does not.
func TestAnAgentIsAnsweredTheSameWhetherOrNotAConnectionTheRelayKeepsFromItExists(t *testing.T) {
	authority, config := reachFixture(t)
	session := openSession(t, authority)
	config.PluginEnabled["p2"] = false
	config.Connections["p1"] = map[string]ConnectionPolicy{"b": {Access: actions.AccessBlocked}}
	authority.UpdatePolicy(config)
	visible := accesstest.Observing("p1", "a", "env-1", "pods")
	with := access.New(accesstest.NewSources(
		visible, accesstest.Observing("p1", "b", "env-1", "pods"), accesstest.Observing("p2", "c", "env-2", "deployments"),
	), access.WithAgents(authority))
	without := access.New(accesstest.NewSources(visible), access.WithAgents(authority))
	call := agentOfSession(session.id)

	for name, asked := range map[string][]invocation.Target{
		"naming none": nil,
		"naming the connection the session reads":  {{Provider: "p1", Connection: "a"}},
		"naming the one the relay blocks":          {{Provider: "p1", Connection: "b"}},
		"naming the one of the plugin that is off": {{Provider: "p2", Connection: "c"}},
		"naming them all":                          {{Provider: "p2", Connection: "c"}, {Provider: "p1", Connection: "b"}, {Provider: "p1", Connection: "a"}},
	} {
		t.Run(name, func(t *testing.T) {
			absent, err := without.Reach(t.Context(), call, asked)
			require.NoError(t, err)
			present, err := with.Reach(t.Context(), call, asked)
			require.NoError(t, err)

			require.Equal(t, absent.Connections(), present.Connections())
			require.Equal(t, absent.Allow(), present.Allow())
		})
	}
}

type relayRecording struct {
	active  bool
	enabled bool
}

func (g relayRecording) Active() bool                                            { return g.active }
func (g relayRecording) Enabled(string, string) bool                             { return g.enabled }
func (relayRecording) ClearedIn([]graphhistory.Environment) graphhistory.Instant { return "" }
func (relayRecording) ClearingIn(graphhistory.Environment) bool                  { return false }

// Exercise each switch with a real relay session, separately. Neither the history, the recording
// switch nor the existence of its only connection can change any part of a refused answer.
func TestAnAgentIsAnsweredTheSameWithEachRelaySwitchOff(t *testing.T) {
	for _, cause := range []string{"relay", "plugin", "connection", "default"} {
		t.Run(cause, func(t *testing.T) {
			authority, config := reachFixture(t)
			session := openSession(t, authority)
			require.True(t, authority.Reads(session.id, "p1", "a"))
			switch cause {
			case "relay":
				config.Enabled = false
			case "plugin":
				config.PluginEnabled["p1"] = false
			case "connection":
				config.Connections["p1"] = map[string]ConnectionPolicy{"a": {Access: actions.AccessBlocked}}
			case "default":
				config.BlockConnectionsByDefault = true
			}
			authority.UpdatePolicy(config)
			scope := invocation.ForAgent(session.id)
			for _, present := range []bool{false, true} {
				checkRefusedGraph(t, authority, scope, present)
			}
		})
	}
}

func checkRefusedGraph(t *testing.T, authority *Authority, scope *invocation.Scope, present bool) {
	t.Helper()
	history := graphhistorytest.NewReference()
	defer func() { require.NoError(t, history.Close(t.Context())) }()
	var connections []accesstest.Connection
	if present {
		env, err := history.EnsureEnvironment(t.Context(), graphhistory.EnvironmentSpec{
			Fingerprints: []graphhistory.Fingerprint{{Scheme: "test.target", Value: "private", Strong: true}}, DisplayName: "private",
		})
		require.NoError(t, err)
		pods := graphhistory.Population{Environment: env, Type: "pods"}
		require.NoError(t, history.BeginSnapshot(pods))
		require.NoError(t, history.EndSnapshot(pods, true))
		require.NoError(t, history.Flush(t.Context()))
		connections = append(connections, accesstest.Observing("p1", "a", env, "pods"))
	}
	hub, upkeep := graphquery.New(graphquery.Config{
		Reader: history, Policy: access.New(accesstest.NewSources(connections...), access.WithAgents(authority)),
		Gate: relayRecording{active: true, enabled: present}, Depth: func() int { return 1 },
		Admit: func(context.Context, string, access.Location) error { return nil },
	})
	defer upkeep.Close()
	allow := invocation.AuthorizeFunc(func(invocation.Principal, string, invocation.Target) error { return nil })
	ctx, admitErr := invocation.NewBoundary(allow).Admit(scope.Context(t.Context()), graphquery.OperationWatch, invocation.Target{})
	require.NoError(t, admitErr)
	infoCtx, admitErr := invocation.NewBoundary(allow).Admit(scope.Context(t.Context()), graphquery.OperationInfo, invocation.Target{})
	require.NoError(t, admitErr)
	runsCtx, admitErr := invocation.NewBoundary(allow).Admit(scope.Context(t.Context()), graphquery.OperationActionRuns, invocation.Target{})
	require.NoError(t, admitErr)
	refusal := resourcev2.NewError("FORBIDDEN", "The caller may not read the history of this connection.").Error()
	route := resourcev2.AccessRoute{Connection: "a"}
	for _, request := range []graphquery.InfoRequest{{}, {PluginID: "p1", Route: route}} {
		info, err := hub.Info(infoCtx, scope.Principal(), request, graphquery.WithSize())
		require.EqualError(t, err, refusal)
		require.Empty(t, info)
	}
	for _, changes := range []graphquery.WatchChanges{{}, {Connections: []graphquery.WatchConnection{{PluginID: "p1", Connection: "a"}}}} {
		watch, err := hub.Watch(ctx, scope.Principal(), graphquery.WatchRequest{Changes: &changes}, graphquery.DetailFull)
		require.EqualError(t, err, refusal)
		require.Empty(t, watch)
	}
	uid := "uid-web-0"
	reference := resourcev2.ResourceReference{
		Address: resourcev2.ResourceAddress{Provider: "p1", Authority: "authority-of-a", Type: "pods", ID: "web-0"}, Incarnation: &uid,
	}
	runs, readErr := hub.ActionRuns(runsCtx, scope.Principal(), graphquery.ActionRunsRequest{
		Target: graphquery.Target{PluginID: "p1", Route: route, Reference: &reference},
	}, graphquery.DetailFull)
	require.EqualError(t, readErr, refusal)
	require.Empty(t, runs)
}

func TestAgentReachChangesRevokeGraphWatchesBeforeAnotherRead(t *testing.T) {
	for _, cause := range []string{"close", "disconnect", "retire", "relay", "plugin", "connection", "default"} {
		check := func(t *testing.T) {
			authority, config := reachFixture(t)
			session := openSession(t, authority)
			sources := accesstest.NewSources(accesstest.Observing("p1", "a", "env-1", "pods"))
			policy := access.New(sources, access.WithAgents(authority))
			// A stopped history can still be watched. No commit is needed to retire its tokens.
			hub, upkeep := graphquery.New(graphquery.Config{Policy: policy, Gate: relayRecording{}})
			t.Cleanup(upkeep.Close)
			scope := invocation.ForAgent(session.id)
			allow := invocation.AuthorizeFunc(func(invocation.Principal, string, invocation.Target) error { return nil })
			ctx, err := invocation.NewBoundary(allow).Admit(scope.Context(t.Context()), graphquery.OperationWatch, invocation.Target{})
			require.NoError(t, err)
			infoCtx, err := invocation.NewBoundary(allow).Admit(scope.Context(t.Context()), graphquery.OperationInfo, invocation.Target{})
			require.NoError(t, err)
			var held []graphquery.Watch
			for _, request := range []graphquery.WatchRequest{
				{Changes: &graphquery.WatchChanges{Connections: []graphquery.WatchConnection{{PluginID: "p1", Connection: "a"}}}},
				{Changes: &graphquery.WatchChanges{}},
				{State: &graphquery.WatchState{PluginID: "p1", Connection: "a"}},
			} {
				w, watchErr := hub.Watch(ctx, scope.Principal(), request, graphquery.DetailFull)
				require.NoError(t, watchErr)
				held = append(held, w)
			}
			switch cause {
			case "close":
				require.NoError(t, authority.CloseSession(authority.Authenticate(t.Context()), session.native))
			case "disconnect":
				require.NoError(t, session.client.Close())
				<-session.ended
				synctest.Wait() // Native drain notifies the registry after canceling the session.
			case "retire":
				authority.Retire()
			case "relay":
				config.Enabled = false
				authority.UpdatePolicy(config)
			case "plugin":
				config.PluginEnabled["p1"] = false
				authority.UpdatePolicy(config)
			case "connection":
				config.Connections["p1"] = map[string]ConnectionPolicy{"a": {Access: actions.AccessBlocked}}
				authority.UpdatePolicy(config)
			case "default":
				config.BlockConnectionsByDefault = true
				authority.UpdatePolicy(config)
			}
			require.False(t, upkeep.StateWatched(), "revocation removes the watch without waiting for a read or commit")
			_, unknown := hub.Next(ctx, scope.Principal(), "unknown", "", 0, graphquery.DetailFull)
			require.Error(t, unknown)
			for _, w := range held {
				delta, readErr := hub.Next(ctx, scope.Principal(), w.Token, w.Cursor, 0, graphquery.DetailFull)
				require.EqualError(t, readErr, unknown.Error())
				require.Zero(t, delta)
			}
			info, err := hub.Info(infoCtx, scope.Principal(), graphquery.InfoRequest{})
			require.NoError(t, err)
			require.Equal(t, graphquery.ReasonOff, info.Reason)
			_, err = hub.Info(infoCtx, scope.Principal(), graphquery.InfoRequest{PluginID: "p1", Route: resourcev2.AccessRoute{Connection: "a"}})
			require.ErrorContains(t, err, "may not read the history")
		}
		t.Run(cause, func(t *testing.T) { synctest.Test(t, check) })
	}
}

// Reads takes the authority's lock for a lookup and calls nothing while it holds it, so that the access policy can ask it from wherever it computes a reach: here many reads ask while the settings
// change under them. The race detector is the check; the answer at the end is the last setting.
func TestReadsIsSafeToAskWhileTheSettingsChange(t *testing.T) {
	authority, config := reachFixture(t)
	session := openSession(t, authority)
	var asking sync.WaitGroup
	for range 4 {
		asking.Go(func() {
			for range 200 {
				_ = authority.Reads(session.id, "p1", "a")
			}
		})
	}
	asking.Go(func() {
		for i := range 50 {
			next := config.clone()
			next.PluginEnabled["p1"] = i%2 == 1
			authority.UpdatePolicy(next)
		}
	})
	asking.Wait()

	require.True(t, authority.Reads(session.id, "p1", "a"), "the last setting switched the plugin on")
}
