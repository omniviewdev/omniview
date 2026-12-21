package mcprelay

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"

	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
	"github.com/stretchr/testify/require"
)

func TestBorrowedPolicyAndToolViewsUseConsumerScope(t *testing.T) {
	cfg := DefaultConfig("test-token")
	cfg.Global.Preset = PresetAll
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
	views, err := service.ListTools(Scope{PluginID: "flux", OwnerID: "kubernetes", ConnectionID: "prod"})
	require.NoError(t, err)
	require.Len(t, views, 1)
	own, err := service.ListTools(Scope{PluginID: "flux", ConnectionID: "prod"})
	require.NoError(t, err)
	require.Empty(t, own, "a tool that borrows is not a tool of the plugin's own connection")
	require.Equal(t, "prod", views[0].ConnectionID)
	require.False(t, views[0].Ready)
	policies, err := service.ListConnectionPolicies()
	require.NoError(t, err)
	require.Len(t, policies, 1)
	require.Equal(t, "flux", policies[0].PluginID)
	require.Equal(t, "kubernetes", policies[0].OwnerID)
	require.Equal(t, "Production", policies[0].ConnectionName)
}

func TestUnavailableBorrowedOwnerDoesNotBreakOtherSettings(t *testing.T) {
	cfg := DefaultConfig("test-token")
	cfg.Global.Preset = PresetAll
	catalog := []ToolInfo{
		{MCPName: "flux_status", PluginID: "flux", Scope: ScopeConnection, ConnectionOwner: "kubernetes", Status: StatusOK},
		{MCPName: "other_status", PluginID: "other", Scope: ScopeConnection, Status: StatusOK},
	}
	connections := &fakeConnections{connections: map[string][]sdktypes.Connection{"other": {{ID: "ok", Name: "Available"}}}}
	relay := &Relay{cfg: cfg, catalog: catalog, connections: connections, registered: map[string]bool{}, borrowedConnections: func(context.Context, string, string, bool) ([]sdktypes.Connection, error) {
		return nil, errors.New("owner unavailable")
	}}
	service := &ServiceWrapper{Relay: relay, Windows: invocation.AuthenticatedWindows{}}
	views, err := service.ListTools(Scope{})
	require.NoError(t, err)
	require.NotEmpty(t, views)
	policies, err := service.ListConnectionPolicies()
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
// the plugin manager, not of those states.
func TestBorrowedActionRemainsListedAfterNativeDiscoveryTimeout(t *testing.T) {
	h := newHarness(t)
	reconcile := pluginAction("reconcile", sdkaction.ScopeConnection, "kubernetes")
	reconcile.Effect = sdkaction.EffectWrite
	h.hub.mu.Lock()
	h.hub.declared["flux"] = []sdkaction.Descriptor{reconcile}
	h.hub.mu.Unlock()
	h.relay.discoveryTimeout = 10 * time.Millisecond
	h.relay.connections = &stalledNativeDiscovery{hubFake: h.hub}
	h.relay.borrowedConnections = func(ctx context.Context, _, _ string, _ bool) ([]sdktypes.Connection, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		return []sdktypes.Connection{{ID: "lent", Name: "Lent"}}, nil
	}
	h.relay.mu.Lock()
	h.relay.cfg.Global.Preset = PresetAll
	h.relay.mu.Unlock()
	allowBorrowedDirectly(t, h.relay, Scope{PluginID: "flux", OwnerID: "kubernetes", ConnectionID: "lent"})
	rediscover(h.relay)

	session := h.connect(t, nil)
	require.Contains(t, toolNames(t, session), "flux_reconcile")
}

// allowBorrowedDirectly writes the person's allowance of a borrowed connection into the relay's policy, for a fixture whose loan the
// settings' check of the inventory cannot see yet.
func allowBorrowedDirectly(t *testing.T, relay *Relay, scope Scope) {
	t.Helper()
	relay.mu.Lock()
	defer relay.mu.Unlock()
	require.NoError(t, relay.cfg.SetConnectionAccess(scope, AccessAllowed))
	relay.configRevision++
	relay.authority.UpdatePolicy(relay.cfg)
}

// allowBorrowedInAuthority is allowBorrowedDirectly for an authority fixture.
func allowBorrowedInAuthority(t *testing.T, a *Authority, cfg Config, scope Scope) {
	t.Helper()
	require.NoError(t, cfg.SetConnectionAccess(scope, AccessAllowed))
	a.UpdatePolicy(cfg)
}
