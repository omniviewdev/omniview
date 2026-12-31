package plugin

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	hostresource "github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	v2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/types/capability"
	"github.com/stretchr/testify/require"
)

func TestConnectionDependenciesRejectMissingExportAndCycles(t *testing.T) {
	pm := newTestManager(t)
	writeManifest := func(id, manifest string) {
		t.Helper()
		root := pm.pluginsRoot.ResolvePath(id)
		require.NoError(t, os.MkdirAll(root, 0755))
		require.NoError(t, os.WriteFile(filepath.Join(root, "plugin.yaml"), []byte(manifest), 0600))
	}
	consumer := config.PluginMeta{ID: "consumer", Capabilities: []string{"resource"}, Exports: &config.ExportsSpec{Connections: &config.ConnectionExport{Operations: []string{"catalog"}, ResourceTypes: []string{"flux/*"}}}, Requires: &config.RequiresSpec{Connections: []config.ConnectionRequirement{{Plugin: "owner", Operations: []string{"catalog"}, ResourceTypes: []string{"flux/*"}}}}}
	writeManifest("owner", "id: owner\ncapabilities: [resource]\n")
	require.Equal(t, "GRANT_DENIED", v2.ErrorCode(pm.validateDependencies(consumer)))
	writeManifest("consumer", "id: consumer\ncapabilities: [resource]\nexports:\n  connections:\n    operations: [catalog]\n    resource_types: [flux/*]\nrequires:\n  connections:\n    - plugin: owner\n      operations: [catalog]\n      resource_types: [flux/*]\n")
	writeManifest("owner", "id: owner\ncapabilities: [resource]\nexports:\n  connections:\n    operations: [catalog]\n    resource_types: [flux/*]\nrequires:\n  connections:\n    - plugin: consumer\n      operations: [catalog]\n      resource_types: [flux/*]\n")
	require.Equal(t, "GRANT_DENIED", v2.ErrorCode(pm.validateDependencies(consumer)))
	writeManifest("owner", "id: owner\ncapabilities: [resource]\nexports:\n  connections:\n    operations: [catalog]\n    resource_types: [flux/*]\n")
	require.NoError(t, pm.validateDependencies(consumer))
}

type dependencyTrackingController struct {
	trackingController
	dependencyStarts int
	promotions       int
}

func (c *dependencyTrackingController) OnPluginStartWithoutAutoConnect(string, config.PluginMeta, plugintypes.PluginBackend) error {
	c.dependencyStarts++
	return nil
}
func (c *dependencyTrackingController) PromoteDependencyStart(string) { c.promotions++ }

func TestDependencyOwnerPreservesStateAndNormalLoadPromotes(t *testing.T) {
	pm := newTestManager(t)
	pm.ctx = context.Background()
	pm.sharing = &sharingState{}
	owner := "owner"
	installPluginFixture(t, pm, owner, []string{"resource"}, true)
	manifest := "id: owner\ncapabilities: [resource]\nexports:\n  connections:\n    operations: [catalog]\n    resource_types: [flux/*]\n"
	require.NoError(t, os.WriteFile(filepath.Join(pm.pluginsRoot.ResolvePath(owner), "plugin.yaml"), []byte(manifest), 0600))
	source := t.TempDir()
	require.NoError(t, pm.writePluginStateRecords([]plugintypes.PluginStateRecord{{ID: owner, Enabled: true, DevMode: true, DevPath: source}}))
	ctrl := &dependencyTrackingController{}
	pm.connfullControllers[capability.Resource] = ctrl
	pm.backendFactory = func(config.PluginMeta, string) (plugintypes.PluginBackend, error) {
		return &capDetectingBackend{version: plugintypes.CurrentProtocolVersion, caps: []string{"resource"}}, nil
	}
	consumer := config.PluginMeta{ID: "flux", Requires: &config.RequiresSpec{Connections: []config.ConnectionRequirement{{
		Plugin: owner, Operations: []string{"catalog"}, ResourceTypes: []string{"flux/*"},
	}}}}
	require.NoError(t, pm.startRequiredOwners(consumer))
	require.True(t, pm.records[owner].DevMode)
	require.Equal(t, source, pm.records[owner].DevPath)
	require.Equal(t, 1, ctrl.dependencyStarts)
	require.Zero(t, ctrl.promotions)
	_, err := pm.LoadPlugin(owner, nil)
	require.NoError(t, err)
	require.Equal(t, 1, ctrl.promotions)
}

type sharingBrokerController struct{ hostresource.Controller }

func (sharingBrokerController) ObserveCatalog(ctx context.Context, pluginID string, route v2.AccessRoute) (v2.Catalog, hostresource.Observation, error) {
	return (activityBrokerResources{}).ObserveCatalog(ctx, pluginID, route)
}

func (sharingBrokerController) Withheld(_ context.Context, _ string, _ v2.AccessRoute, _, _ string, records []v2.Record) ([]v2.Record, bool, error) {
	return records, false, nil
}

func (sharingBrokerController) Catalog(ctx context.Context, pluginID string, request v2.CatalogRequest) (v2.Catalog, error) {
	return (activityBrokerResources{}).Catalog(ctx, pluginID, request)
}

func TestConnectionSharingNegotiatesCurrentBrokerAndRejectsWireOne(t *testing.T) {
	for _, mode := range []string{"supported", "host-wire1", "host-wire-newer"} {
		t.Run(mode, func(t *testing.T) {
			manager := newTestManager(t)
			boundary := invocation.NewBoundary(activityBrokerRegistrar{})
			manager.sharing = &sharingState{resources: sharingBrokerController{}, boundary: boundary, processes: make(map[string]*sharingProcess)}
			child := startActivityBrokerChild(t, mode)
			consumer := config.PluginMeta{ID: "untrusted-child-metadata", Requires: &config.RequiresSpec{Connections: []config.ConnectionRequirement{{
				Plugin: "owner", Operations: []string{"catalog"}, ResourceTypes: []string{"objects/*"},
			}}}}
			err := manager.bindConnectionSharing(consumer, child.backend)
			if mode == "host-wire1" {
				facts, refused := plugintypes.IncompatibilityOf(err)
				require.True(t, refused, "%v", err)
				require.True(t, facts.Wire)
				require.Empty(t, manager.sharing.processes)
				return
			}
			// A newer wire is a plugin built for a later host: no update of the plugin would help it here.
			if mode == "host-wire-newer" {
				require.Equal(t, "OWNER_UNAVAILABLE", v2.ErrorCode(err))
				_, refused := plugintypes.IncompatibilityOf(err)
				require.False(t, refused)
				require.Empty(t, manager.sharing.processes)
				return
			}
			require.NoError(t, err)
			t.Cleanup(func() { manager.retireConnectionSharing(consumer.ID) })
			owner := config.PluginMeta{ID: "owner", Exports: &config.ExportsSpec{Connections: &config.ConnectionExport{
				Operations: []string{"catalog"}, ResourceTypes: []string{"objects/*"},
			}}}
			grant, err := config.GrantConnections(consumer, owner)
			require.NoError(t, err)
			ctx, err := boundary.Admit(invocation.HostContext(context.Background()), "tools.call", invocation.Target{Provider: consumer.ID, Connection: "cluster"})
			require.NoError(t, err)
			process := manager.sharing.processes[consumer.ID]
			require.NotNil(t, process)
			token, stop, err := process.service.Begin(ctx, "owner", v2.AccessRoute{Connection: "cluster"}, grant, true, nil, func() error { return nil })
			require.NoError(t, err)
			t.Cleanup(stop)
			request := activityBrokerHostRequest{Token: token, Owner: "owner", Connection: "cluster"}
			child.call(t, "host-catalog", request, false)
			stop()
			child.call(t, "host-catalog", request, true)
		})
	}
}

// The hub's delegation is made on the owner connection that the person approved, or not at all: a call that carries no pin of it
// gets no grant, whatever else holds.
func TestTheHubsDelegationNeedsThePinnedOwnerConnection(t *testing.T) {
	pm := joined(&pluginManager{})
	token, release, err := pm.beginPinnedDelegation(t.Context(), "flux", sdkaction.Descriptor{ID: "peek", ConnectionOwner: "kubernetes"}, "cluster")
	require.Equal(t, "DELEGATION_NOT_ACTIVE", v2.ErrorCode(err))
	require.Nil(t, token)
	require.Nil(t, release)
}
