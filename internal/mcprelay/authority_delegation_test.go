package mcprelay

import (
	"context"
	"testing"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	"github.com/stretchr/testify/require"
)

func TestDelegatedAuthorityKeepsConcurrentReadAndWriteSeparate(t *testing.T) {
	a, cfg, _, parent := authorityFixture(t)
	allowBorrowedInAuthority(t, a, cfg, Scope{PluginID: "flux", OwnerID: "kubernetes", ConnectionID: "cluster"})
	read := ToolInfo{MCPName: "flux_status", PluginID: "flux", Name: "status", Scope: ScopeConnection, ConnectionOwner: "kubernetes", ReadOnly: true, Status: StatusOK}
	write := ToolInfo{MCPName: "flux_suspend", PluginID: "flux", Name: "suspend", Scope: ScopeConnection, ConnectionOwner: "kubernetes", Status: StatusOK}
	a.UpdateCatalog([]ToolInfo{read, write})
	consumer := config.PluginMeta{ID: "flux", Requires: &config.RequiresSpec{Connections: []config.ConnectionRequirement{{Plugin: "kubernetes", Operations: []string{"catalog", "get", "update"}, ResourceTypes: []string{"flux/*"}}}}}
	owner := config.PluginMeta{ID: "kubernetes", Exports: &config.ExportsSpec{Connections: &config.ConnectionExport{Operations: []string{"catalog", "get", "update"}, ResourceTypes: []string{"flux/*"}}}}
	grant, err := config.GrantConnections(consumer, owner)
	require.NoError(t, err)
	boundary := invocation.NewBoundary(a)
	readCtx, err := a.Bind(parent, read, "cluster", []byte(`{}`))
	require.NoError(t, err)
	require.NoError(t, a.Approve(readCtx))
	writeCtx, err := a.Bind(parent, write, "cluster", []byte(`{}`))
	require.NoError(t, err)
	require.NoError(t, a.Approve(writeCtx))
	ready := make(chan struct{}, 2)
	release := make(chan struct{})
	results := make(chan error, 2)
	for _, tc := range []struct {
		ctx  context.Context
		tool ToolInfo
	}{{readCtx, read}, {writeCtx, write}} {
		tc := tc
		go func() {
			results <- a.Dispatch(tc.ctx, func(ctx context.Context) error {
				admitted, err := boundary.Admit(ctx, "tools.call", invocation.Target{Provider: "flux", Connection: "cluster", Action: tc.tool.Name})
				if err != nil {
					return err
				}
				stop, err := boundary.RegisterDelegation(admitted, invocation.Delegation{Consumer: "flux", Owner: "kubernetes", Connection: "cluster", ReadOnly: tc.tool.ReadOnly, Grant: grant})
				if err != nil {
					return err
				}
				defer stop()
				ready <- struct{}{}
				<-release
				_, err = boundary.Admit(admitted, "resource.Mutate", invocation.Target{Provider: "kubernetes", Connection: "cluster", ResourceType: "flux/items", Action: "update"})
				if tc.tool.ReadOnly && err == nil {
					return errAuthority
				}
				if !tc.tool.ReadOnly && err != nil {
					return err
				}
				_, err = boundary.Admit(admitted, "resource.Get", invocation.Target{Provider: "other", Connection: "cluster", ResourceType: "flux/items"})
				if err == nil {
					return errAuthority
				}
				_, err = boundary.Admit(admitted, "resource.Get", invocation.Target{Provider: "kubernetes", Connection: "wrong", ResourceType: "flux/items"})
				if err == nil {
					return errAuthority
				}
				_, err = boundary.Admit(admitted, "resource.Get", invocation.Target{Provider: "kubernetes", Connection: "cluster", ResourceType: "secret/items"})
				if err == nil {
					return errAuthority
				}
				return nil
			})
		}()
	}
	<-ready
	<-ready
	close(release)
	require.NoError(t, <-results)
	require.NoError(t, <-results)
	_, err = boundary.Admit(readCtx, "resource.Get", invocation.Target{Provider: "kubernetes", Connection: "cluster", ResourceType: "flux/items"})
	require.Error(t, err)
}

func TestDelegatedSchemaAuthorityRequiresGrantedResourceType(t *testing.T) {
	consumer := config.PluginMeta{ID: "flux", Requires: &config.RequiresSpec{Connections: []config.ConnectionRequirement{{Plugin: "kubernetes", Operations: []string{"catalog"}, ResourceTypes: []string{"flux/*"}}}}}
	owner := config.PluginMeta{ID: "kubernetes", Exports: &config.ExportsSpec{Connections: &config.ConnectionExport{Operations: []string{"catalog"}, ResourceTypes: []string{"flux/*"}}}}
	grant, err := config.GrantConnections(consumer, owner)
	require.NoError(t, err)
	delegation := &invocation.Delegation{Consumer: "flux", Owner: "kubernetes", Connection: "cluster", ReadOnly: true, Grant: grant}
	for _, operation := range []string{"resource.ResolveSchema", "resource.GetSchemaDocument"} {
		target := invocation.Target{Provider: "kubernetes", Connection: "cluster", ResourceType: "flux/items"}
		require.True(t, actions.DelegatedResourceAllowed(delegation, operation, target))
		target.ResourceType = ""
		require.False(t, actions.DelegatedResourceAllowed(delegation, operation, target), "schema document identity cannot act as connection-wide catalog access")
		target.ResourceType = "secret/items"
		require.False(t, actions.DelegatedResourceAllowed(delegation, operation, target), "shared group/version content does not grant another target")
	}
}

// Flux acts on a cluster of Kubernetes, and has a connection of its own with the same id: the question is about the cluster.
func TestAQuestionOfAnAgentNamesTheOwnerOfTheConnection(t *testing.T) {
	a, cfg, _, parent := authorityFixture(t)
	require.NoError(t, cfg.SetConnectionAccess(Scope{PluginID: "flux", ConnectionID: "cluster"}, actions.AccessAllowed))
	allowBorrowedInAuthority(t, a, cfg, Scope{PluginID: "flux", OwnerID: "kubernetes", ConnectionID: "cluster"})
	borrowed := ToolInfo{MCPName: "flux_suspend", PluginID: "flux", Name: "suspend", Scope: ScopeConnection, ConnectionOwner: "kubernetes", Status: StatusOK}
	own := ToolInfo{MCPName: "flux_login", PluginID: "flux", Name: "login", Scope: ScopeConnection, Status: StatusOK}
	a.UpdateCatalog([]ToolInfo{borrowed, own})
	for _, tc := range []struct {
		tool  ToolInfo
		owner string
	}{{borrowed, "kubernetes"}, {own, "flux"}} {
		bound, err := a.Bind(parent, tc.tool, "cluster", []byte(`{}`))
		require.NoError(t, err)
		require.Equal(t, access.ConnectionRef{Plugin: tc.owner, Connection: "cluster"}, a.confirmation(bound, true).Connection, tc.tool.Name)
	}
}
