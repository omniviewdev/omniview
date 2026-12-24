package mcprelay

import (
	"context"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/access/accesstest"
	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// auditedBy collects the events an authority records.
func auditedBy(a *Authority) func() []AuditEvent {
	var events []AuditEvent
	a.SetAudit(func(event AuditEvent) { events = append(events, event) })
	return func() []AuditEvent {
		taken := events
		events = nil
		return taken
	}
}

func TestBoundReadAnswersAsTheDocumentItWasAdmittedUnder(t *testing.T) {
	a, cfg, _, ctx := authorityFixture(t)
	bound, call, err := a.BindRead(ctx, ResourcesRead, string(AreaPlugins), "plugin", nil)
	require.NoError(t, err)
	require.Equal(t, ResourcesRead, call.Operation())
	require.Equal(t, invocation.KindAgent, call.Principal().Kind())
	require.True(t, call.Sees("plugin", "c1"))
	require.True(t, call.PluginContent("plugin"))
	require.True(t, call.PluginContent(""), "the host's own content has no plugin to switch off")
	require.Equal(t, agentout.Budget{ResponseBytes: agentout.DefaultResponseBytes, ItemLimit: 0}, call.Budget())

	cfg.ids = listedAs(map[string][]string{"plugin": {"c1", "c2"}})
	require.NoError(t, cfg.SetConnectionAccess(Scope{PluginID: "plugin", ConnectionID: "c1"}, actions.AccessBlocked))
	cfg.PluginEnabled["plugin"] = false
	a.UpdatePolicy(cfg)
	require.True(t, call.Sees("plugin", "c1"), "a read answers as it was admitted; the update cancels it instead")
	require.True(t, call.PluginContent("plugin"))
	require.Error(t, bound.Err())
	require.ErrorIs(t, a.EndRead(bound, nil), errResultRetired)

	_, later, err := a.BindRead(ctx, ResourcesRead, string(AreaPlugins), "", nil)
	require.NoError(t, err)
	require.False(t, later.Sees("plugin", "c1"), "the plugin is off")
	require.False(t, later.Sees("plugin", "c2"), "the plugin is off for every connection")
	require.False(t, later.PluginContent("plugin"))
	_, _, err = a.BindRead(ctx, ResourcesRead, string(AreaPlugins), "plugin", nil)
	require.ErrorIs(t, err, ErrNotFound, "content of a plugin that is off is not found")

	cfg.PluginEnabled["plugin"] = true
	a.UpdatePolicy(cfg)
	_, blocked, err := a.BindRead(ctx, ResourcesRead, string(AreaPlugins), "plugin", nil)
	require.NoError(t, err)
	require.False(t, blocked.Sees("plugin", "c1"), "the connection is blocked")
	require.True(t, blocked.Sees("plugin", "c2"))
}

func TestBoundReadIsAdmittedOnlyWhileTheContentOfEveryPluginItTouchesIsOn(t *testing.T) {
	a, cfg, _, ctx := authorityFixture(t)
	cfg.PluginEnabled["other"] = false
	a.UpdatePolicy(cfg)
	events := auditedBy(a)

	_, _, err := a.BindRead(ctx, ResourcesRead, string(AreaPlugins), "plugin", nil, "other")
	require.ErrorIs(t, err, ErrNotFound, "one of the plugins the read touches is off")
	require.Equal(t, []string{auditRefused}, outcomesOf(events()))
	_, _, err = a.BindRead(ctx, ResourcesRead, string(AreaPlugins), "", nil, "plugin", "other")
	require.ErrorIs(t, err, ErrNotFound)
	events()
	_, _, err = a.BindRead(ctx, ResourcesRead, string(AreaPlugins), "plugin", nil, "", "plugin")
	require.NoError(t, err, "the host's own content has no switch")
	require.Equal(t, []string{auditAdmitted}, outcomesOf(events()))
}

func TestBoundReadIsNotTheAgentsAuthority(t *testing.T) {
	a, _, _, ctx := authorityFixture(t)
	boundary := invocation.NewBoundary(a)
	target := invocation.Target{Provider: "plugin", Connection: "c1"}
	_, err := boundary.Admit(ctx, "resource.ListConnections", invocation.Target{Provider: "plugin"})
	require.NoError(t, err, "a session may list the connections of a plugin that is on")

	bound, _, err := a.BindRead(ctx, PromptsGet, "x", "plugin", nil)
	require.NoError(t, err)
	for _, operation := range []string{"resource.ListConnections", "resource.GetConnection", "resource.StartConnection",
		"resource.Get", "resource.Mutate", "tools.call", "graphquery.Neighbourhood", string(PromptsGet), string(ResourcesRead)} {
		_, err = boundary.Admit(bound, operation, target)
		require.Error(t, err, "the boundary admits nothing for a read: %s", operation)
	}
	_, err = boundary.Admit(invocation.HostContext(bound), "resource.Get", target)
	require.NoError(t, err, "a provider reads host stores as the host")
}

func TestBoundReadEndsWithItsPolicySessionAndEpoch(t *testing.T) {
	a, cfg, _, ctx := authorityFixture(t)
	events := auditedBy(a)

	bound, _, err := a.BindRead(ctx, CompletionComplete, "p", "", nil)
	require.NoError(t, err)
	a.UpdatePolicy(cfg)
	a.UpdateCatalog(nil)
	require.NoError(t, bound.Err(), "an update that changes nothing, and a catalog the read does not use, leave it alone")
	require.NoError(t, a.EndRead(bound, nil))
	require.Equal(t, []string{auditAdmitted, auditSucceeded}, outcomesOf(events()))
	require.Error(t, bound.Err(), "a finished read is released")

	bound, _, err = a.BindRead(ctx, CompletionComplete, "p", "", nil)
	require.NoError(t, err)
	changed := cfg.clone()
	changed.Global.Preset = actions.PresetNone
	a.UpdatePolicy(changed)
	require.Error(t, bound.Err(), "an update of the document cancels it")
	require.ErrorIs(t, a.EndRead(bound, nil), errResultRetired)
	require.Equal(t, []string{auditAdmitted, auditCancelled}, outcomesOf(events()))

	bound, _, err = a.BindRead(ctx, CompletionComplete, "p", "", nil)
	require.NoError(t, err)
	failure := context.DeadlineExceeded
	require.ErrorIs(t, a.EndRead(bound, failure), failure)
	require.Equal(t, []string{auditAdmitted, auditFailed}, outcomesOf(events()))

	bound, _, err = a.BindRead(ctx, CompletionComplete, "p", "", nil)
	require.NoError(t, err)
	a.Retire()
	require.Error(t, bound.Err(), "retiring the relay cancels it")
	events()
	_, _, err = a.BindRead(ctx, CompletionComplete, "p", "", nil)
	require.ErrorIs(t, err, errAuthority, "a read after the epoch moved is refused")
	require.Equal(t, []string{auditRefused}, outcomesOf(events()))

	_, _, err = a.BindRead(context.Background(), CompletionComplete, "p", "", nil)
	require.ErrorIs(t, err, errAuthority, "a request with no authenticated session is not a read")
	require.Empty(t, events())
	require.ErrorIs(t, a.EndRead(context.Background(), nil), errAuthority)
}

func TestBoundReadEndsWithTheNativeSession(t *testing.T) {
	a, _, _, _ := authorityFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	clientTransport, serverTransport := mcp.NewInMemoryTransports()
	native, err := mcp.NewServer(&mcp.Implementation{Name: "native-session-test", Version: "1"}, nil).Connect(ctx, serverTransport, nil)
	require.NoError(t, err)
	defer native.Close()
	connected, err := mcp.NewClient(&mcp.Implementation{Name: "client", Version: "1"}, nil).Connect(ctx, clientTransport, nil)
	require.NoError(t, err)
	defer connected.Close()

	scope, err := a.Session(a.Authenticate(ctx), native)
	require.NoError(t, err)
	bound, _, err := a.BindRead(scope, PromptsGet, "p", "", nil)
	require.NoError(t, err)
	require.NoError(t, bound.Err())
	require.NoError(t, connected.Close())
	select {
	case <-bound.Done():
	case <-ctx.Done():
		t.Fatal("closing the session did not cancel the read")
	}
}

func TestBoundReadReachAsksTheAccessPolicyWithThePrincipal(t *testing.T) {
	a, config := reachFixture(t)
	ctx := openSession(t, a).ctx
	key := access.Key{Plugin: "plugin", Connection: "c1"}
	sources := accesstest.NewSources(accesstest.Observing("plugin", "c1", "env-1", "widgets"), accesstest.Observing("plugin", "c2", "env-1", "widgets"))
	target := invocation.Target{Provider: "plugin", Connection: "c1"}

	_, none, err := a.BindRead(ctx, ResourcesRead, "x", "", nil)
	require.NoError(t, err)
	_, err = none.Reach(ctx, target)
	require.ErrorIs(t, err, access.ErrDenied, "no policy reads nothing")

	_, denied, err := a.BindRead(ctx, ResourcesRead, "x", "", access.New(sources))
	require.NoError(t, err)
	_, err = denied.Reach(ctx, target)
	require.ErrorIs(t, err, access.ErrDenied, "an agent reads no graph while the policy has no agent port")

	_, allowed, err := a.BindRead(ctx, ResourcesRead, "x", "", access.New(sources, access.WithAgents(a)))
	require.NoError(t, err)
	reach, err := allowed.Reach(ctx, target)
	require.NoError(t, err)
	require.Equal(t, []access.Connection{{Key: key, Reason: access.Reads}}, reach.Connections(), "the relay lets the session of the read read the connection")

	config.Connections["plugin"] = map[string]ConnectionPolicy{"c2": {Access: actions.AccessBlocked}}
	a.UpdatePolicy(config)
	refused, err := allowed.Reach(ctx, invocation.Target{Provider: "plugin", Connection: "c2"})
	require.NoError(t, err, "a connection the relay's settings keep from the session is listed as not permitted, not failed")
	require.Equal(t, access.NotPermitted, refused.Connections()[0].Reason)

	var zero BoundRead
	require.False(t, zero.Sees("plugin", "c1"))
	require.False(t, zero.PluginContent("plugin"))
	_, err = zero.Reach(ctx, target)
	require.ErrorIs(t, err, access.ErrDenied)
}
