package mcprelay

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
)

func TestBorrowedPolicyAndToolViewsUseConsumerScope(t *testing.T) {
	cfg := DefaultConfig("test-token")
	cfg.Global.Preset = actions.PresetAll
	tool := ToolInfo{MCPName: "flux_status", PluginID: "flux", PluginName: "Flux", Name: "status", Scope: ScopeConnection, ConnectionOwner: "kubernetes", Status: StatusOK}
	connections := &fakeConnections{plugins: []string{"flux", "kubernetes"}, connections: map[string][]sdktypes.Connection{}, stateErr: errors.New("unrelated readiness must not be probed")}
	relay := &Relay{cfg: cfg, catalog: []ToolInfo{tool}, connections: connections, registered: map[string]bool{"flux_status": true}}
	relay.borrowedConnections = func(_ context.Context, consumer, owner string, startedOnly bool) ([]sdktypes.Connection, error) {
		if consumer != "flux" || owner != "kubernetes" {
			return nil, errors.New("not lent")
		}
		if startedOnly {
			return nil, nil
		}
		return []sdktypes.Connection{{ID: "prod", Name: "Production"}}, nil
	}
	service := &ServiceWrapper{Relay: relay, Windows: invocation.AuthenticatedWindows{}}
	views, err := service.toolViews(Scope{PluginID: "flux", OwnerID: "kubernetes", ConnectionID: "prod"})
	require.NoError(t, err)
	require.Len(t, views, 1)
	own, err := service.toolViews(Scope{PluginID: "flux", ConnectionID: "prod"})
	require.NoError(t, err)
	require.Empty(t, own, "a tool that borrows is not a tool of the plugin's own connection")
	require.Equal(t, "prod", views[0].ConnectionID)
	require.False(t, views[0].Ready)
	policies, err := service.ListConnectionPolicies(t.Context())
	require.NoError(t, err)
	require.Len(t, policies, 1)
	require.Equal(t, "flux", policies[0].PluginID)
	require.Equal(t, "kubernetes", policies[0].OwnerID)
	require.Equal(t, "Production", policies[0].ConnectionName)
}

func TestUnavailableBorrowedOwnerDoesNotBreakOtherSettings(t *testing.T) {
	cfg := DefaultConfig("test-token")
	cfg.Global.Preset = actions.PresetAll
	catalog := []ToolInfo{
		{MCPName: "flux_status", PluginID: "flux", Scope: ScopeConnection, ConnectionOwner: "kubernetes", Status: StatusOK},
		{MCPName: "other_status", PluginID: "other", Scope: ScopeConnection, Status: StatusOK},
	}
	connections := &fakeConnections{connections: map[string][]sdktypes.Connection{"other": {{ID: "ok", Name: "Available"}}}}
	relay := &Relay{cfg: cfg, catalog: catalog, connections: connections, registered: map[string]bool{}, borrowedConnections: func(context.Context, string, string, bool) ([]sdktypes.Connection, error) {
		return nil, errors.New("owner unavailable")
	}}
	service := &ServiceWrapper{Relay: relay, Windows: invocation.AuthenticatedWindows{}}
	views, err := service.toolViews(Scope{})
	require.NoError(t, err)
	require.NotEmpty(t, views)
	policies, err := service.ListConnectionPolicies(t.Context())
	require.NoError(t, err)
	require.Len(t, policies, 1)
	require.Equal(t, "other", policies[0].PluginID)
}

type stalledNativeDiscovery struct {
	*hubFake
}

func (s *stalledNativeDiscovery) GetAllConnectionStates(ctx context.Context) (map[string][]resource.ConnectionState, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

// A connection action that borrows is offered on a loan that is started, and the read of the host's connection states that times out does not take it away: the loan is read of
// the plugin manager, not of those states, and the hub's lists are read under a bound of their own, which the expired read of the states did not use up.
func TestBorrowedActionRemainsListedAfterNativeDiscoveryTimeout(t *testing.T) {
	require.Contains(t, toolNames(t, borrowedActionSession(t, true)), "flux_reconcile")
}

// A loan that is configured and not started has no route to run on, so its action is not listed at all, with or without a stalled read of the states.
func TestBorrowedActionIsNotListedOnAStoppedLoan(t *testing.T) {
	require.NotContains(t, toolNames(t, borrowedActionSession(t, false)), "flux_reconcile")
}

// borrowedActionSession is a session of a relay whose read of the connection states stalls until its context ends, in which flux may borrow the connection "lent" of kubernetes
// for its action reconcile, and the person allowed the loan. started says whether the plugin manager reports the loan as started.
func borrowedActionSession(t *testing.T, started bool) *mcp.ClientSession {
	t.Helper()
	h := newHarness(t)
	reconcile := pluginAction("reconcile", sdkaction.ScopeConnection, "kubernetes")
	reconcile.Effect = sdkaction.EffectWrite
	h.hub.mu.Lock()
	h.hub.declared["flux"] = []sdkaction.Descriptor{reconcile}
	h.hub.mu.Unlock()
	h.relay.discoveryTimeout = 10 * time.Millisecond
	h.relay.Catalog().Wait() // The fill reads the connections of a relay that listens.
	h.relay.connections = &stalledNativeDiscovery{hubFake: h.hub}
	h.relay.borrowedConnections = func(ctx context.Context, _, _ string, startedOnly bool) ([]sdktypes.Connection, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if startedOnly && !started {
			return nil, nil
		}
		return []sdktypes.Connection{{ID: "lent", Name: "Lent"}}, nil
	}
	h.relay.mu.Lock()
	h.relay.cfg.Global.Preset = actions.PresetAll
	h.relay.mu.Unlock()
	allowBorrowedDirectly(t, h.relay, Scope{PluginID: "flux", OwnerID: "kubernetes", ConnectionID: "lent"})
	rediscover(h.relay)
	return h.connect(t, nil)
}

// allowBorrowedDirectly writes the person's allowance of a borrowed connection into the relay's policy, for a fixture whose loan the
// settings' check of the inventory cannot see yet.
func allowBorrowedDirectly(t *testing.T, relay *Relay, scope Scope) {
	t.Helper()
	relay.mu.Lock()
	defer relay.mu.Unlock()
	require.NoError(t, relay.cfg.SetConnectionAccess(scope, actions.AccessAllowed))
	relay.configRevision++
	relay.authority.UpdatePolicy(relay.cfg)
}

// allowBorrowedInAuthority is allowBorrowedDirectly for an authority fixture.
func allowBorrowedInAuthority(t *testing.T, a *Authority, cfg Config, scope Scope) {
	t.Helper()
	require.NoError(t, cfg.SetConnectionAccess(scope, actions.AccessAllowed))
	a.UpdatePolicy(cfg)
}
