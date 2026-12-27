package plugin

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/connshare"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/lifecycle"
	hostresource "github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/internal/themepack"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	v2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The guest may change nodes and claims, and only read pools.
func nodesAndClaimsOnly(optional bool) config.ConnectionRequirement {
	return config.ConnectionRequirement{Plugin: "owner", Optional: optional, Grants: []config.RequirementGrant{
		{Operations: []string{"catalog", "get", "update"}, ResourceTypes: []string{"acme/nodes", "acme/claims"}},
		{Operations: []string{"catalog", "get"}, ResourceTypes: []string{"acme/pools"}},
	}}
}

func exportingAll(types ...string) config.PluginMeta {
	return config.PluginMeta{ID: "owner", Name: "Acme", Capabilities: []string{"resource"}, Exports: &config.ExportsSpec{
		Connections: &config.ConnectionExport{Operations: []string{"catalog", "get", "enumerate", "update"}, ResourceTypes: types},
	}}
}

func guestAsking(requirement config.ConnectionRequirement) config.PluginMeta {
	return config.PluginMeta{ID: "guest", Name: "Guest", Requires: &config.RequiresSpec{Connections: []config.ConnectionRequirement{requirement}}}
}

type pairController struct{ lendingController }

func (pairController) ObserveCatalog(ctx context.Context, plugin string, route v2.AccessRoute) (v2.Catalog, hostresource.Observation, error) {
	catalog, observation, err := lendingController{}.ObserveCatalog(ctx, plugin, route)
	for _, typ := range []string{"acme/claims", "acme/nodes", "acme/pools"} {
		catalog.Types = append(catalog.Types, v2.ResourceType{Type: typ})
	}
	return catalog, observation, err
}

func (pairController) HeldIncarnation(string, string, string) (string, bool) { return "uid", true }

// runningPair is a manager that runs the guest beside the owner.
func runningPair(t *testing.T, guest, owner config.PluginMeta) *pluginManager {
	t.Helper()
	pm := newTestManager(t)
	pm.sharing = &sharingState{resources: pairController{}, processes: map[string]*sharingProcess{
		"guest": {service: connshare.New("guest", pairController{}, nil), stop: func() {}},
	}}
	for _, meta := range []config.PluginMeta{guest, owner} {
		record := newLoadRecord(meta.ID, meta, nil)
		record.Phase, record.StateMachine = lifecycle.PhaseRunning, nil
		pm.records[meta.ID] = record
	}
	return pm
}

func chosenOf(typ string) *v2.ResourceReference {
	return &v2.ResourceReference{Address: v2.ResourceAddress{Provider: "owner", Authority: "a", Type: typ, ID: "x"}}
}

func TestABorrowedActionChangesNoTypeThatWasAskedForReadingAlone(t *testing.T) {
	pm := runningPair(t, guestAsking(nodesAndClaimsOnly(false)), exportingAll("acme/nodes", "acme/claims", "acme/pools"))
	writes := sdkaction.Descriptor{ID: "mark", Effect: sdkaction.EffectWrite, ConnectionOwner: "owner"}
	reads := sdkaction.Descriptor{ID: "peek", Effect: sdkaction.EffectRead, ConnectionOwner: "owner"}

	loan, err := pm.Borrow(t.Context(), "guest", writes, "cluster", nil)
	require.NoError(t, err)
	assert.Equal(t, []string{"acme/claims", "acme/nodes"}, loan.Reach, "the question names what can be changed")

	loan, err = pm.Borrow(t.Context(), "guest", reads, "cluster", nil)
	require.NoError(t, err)
	assert.Equal(t, []string{"acme/claims", "acme/nodes", "acme/pools"}, loan.Reach)

	_, err = pm.Borrow(t.Context(), "guest", writes, "cluster", chosenOf("acme/pools"))
	require.Equal(t, "GRANT_DENIED", v2.ErrorCode(err), "a chosen object of a type that is read alone")
	_, err = pm.Borrow(t.Context(), "guest", reads, "cluster", chosenOf("acme/pools"))
	require.NoError(t, err)
	loan, err = pm.Borrow(t.Context(), "guest", writes, "cluster", chosenOf("acme/nodes"))
	require.NoError(t, err)
	require.NoError(t, loan.Check())

	// The owner stops exporting a required type while the question is up: the loan is over.
	pm.records["owner"].Metadata = exportingAll("acme/nodes", "acme/claims")
	require.Equal(t, "GRANT_DENIED", v2.ErrorCode(loan.Check()))
}

func TestAWriteWithNothingToChangeIsNotAsked(t *testing.T) {
	requirement := nodesAndClaimsOnly(true)
	owner := exportingAll("acme/nodes", "acme/claims", "acme/pools")
	owner.Exports.Connections.Operations = []string{"catalog", "get"}
	pm := runningPair(t, guestAsking(requirement), owner)

	_, err := pm.Borrow(t.Context(), "guest",
		sdkaction.Descriptor{ID: "mark", Effect: sdkaction.EffectWrite, ConnectionOwner: "owner"}, "cluster", nil)

	require.Equal(t, "GRANT_DENIED", v2.ErrorCode(err))
}

func TestAWindowsLendingHoldsEachPairAlone(t *testing.T) {
	pm := runningPair(t, guestAsking(nodesAndClaimsOnly(true)), exportingAll("acme/nodes", "acme/claims"))
	lenders := hostresource.NewLenders(func(contributor, owner string) hostresource.PluginLending {
		return LendingOf(pm, contributor, owner)
	}, nil)
	terms := func(operation string) map[string][3]bool {
		types := []string{"acme/nodes", "acme/pools", "acme/other"}
		got, err := lenders.Terms(t.Context(), "guest", access.Key{Plugin: "owner", Connection: "c"}, operation, types)
		require.NoError(t, err)
		out := map[string][3]bool{}
		for i, typ := range types {
			out[typ] = [3]bool{got[i].Asked, got[i].Exported, got[i].Granted}
		}
		return out
	}
	// Asked, exported by the owner, granted.
	assert.Equal(t, map[string][3]bool{"acme/nodes": {true, true, true}, "acme/pools": {true, false, false}, "acme/other": {}}, terms("get"))
	assert.Equal(t, map[string][3]bool{"acme/nodes": {true, true, true}, "acme/pools": {}, "acme/other": {}}, terms("update"),
		"pools were not asked for update")
	assert.Equal(t, map[string][3]bool{"acme/nodes": {}, "acme/pools": {}, "acme/other": {}}, terms("enumerate"))
}

func TestARequiredTypeThatIsNotExportedStopsThePluginAndIsNamed(t *testing.T) {
	pm := newTestManager(t)
	pm.ctx = t.Context()
	installManifest(t, pm, "owner", "id: owner\nname: Acme\ncapabilities: [resource]\nexports:\n  connections:\n"+
		"    operations: [catalog, get, update]\n    resource_types: [acme/nodes, acme/claims]\n")

	err := pm.validateDependencies(guestAsking(nodesAndClaimsOnly(false)))

	require.Equal(t, "GRANT_DENIED", v2.ErrorCode(err))
	assert.Contains(t, err.Error(), "Acme does not offer acme/pools")
	require.NoError(t, pm.validateDependencies(guestAsking(nodesAndClaimsOnly(true))), "an optional one loses the pools alone")

	missing := []plugintypes.AccessPair{{Operation: "catalog", Type: "acme/pools"}, {Operation: "get", Type: "acme/pools"}}
	// The hint of what could not be read is of catalog pairs, as far as they are exported.
	assert.Equal(t, []string{"acme/nodes", "acme/claims"},
		narrowed(nodesAndClaimsOnly(true), []config.ConnectionPair{{Operation: "catalog", ResourceType: "acme/pools"}}, exportingAll("acme/nodes", "acme/claims"), "catalog"))
	refused := func(requirement config.ConnectionRequirement) []plugintypes.RefusedRequirement {
		return pm.refusedRequirements(guestAsking(requirement))
	}
	assert.Equal(t, []plugintypes.RefusedRequirement{{Plugin: "owner", Code: "GRANT_DENIED", Missing: missing}}, refused(nodesAndClaimsOnly(false)))
	owner := newLoadRecord("owner", exportingAll("acme/nodes", "acme/claims"), nil)
	owner.Phase, owner.StateMachine = lifecycle.PhaseRunning, nil
	pm.records["owner"] = owner
	assert.Equal(t, []plugintypes.RefusedRequirement{{Plugin: "owner", Code: codeNotOffered, Missing: missing}}, refused(nodesAndClaimsOnly(true)))
}

// What a person was shown for a released plugin is what it has: every operation on each of its types, and nothing more.
func TestAReleasedRequirementIsGrantedAsItIsWritten(t *testing.T) {
	released := func(name string) config.PluginMeta {
		data, err := os.ReadFile(filepath.Join("testdata", "released", name+".yaml"))
		require.NoError(t, err)
		manifest, err := themepack.DecodeInstalled(data)
		require.NoError(t, err)
		return manifest.Meta
	}
	flux, kubernetes := released("flux-0.4.2"), released("kubernetes-0.21.2")

	grant, err := grantConnections(flux, kubernetes)

	require.NoError(t, err)
	for _, operation := range []string{"catalog", "get", "enumerate", "update"} {
		assert.True(t, grant.Allows(operation, "k8s:source.toolkit.fluxcd.io/gitrepositories"), operation)
		assert.False(t, grant.Allows(operation, "k8s:/pods"), operation)
	}
}

// A group that is exported in part is narrowed to the part, and an action that could reach nothing is not asked about.
func TestOnlyTheExportedPartOfAGroupIsNamedAndNothingIsNotAsked(t *testing.T) {
	group := config.ConnectionRequirement{Plugin: "owner", Optional: true, Operations: []string{"catalog", "get"}, ResourceTypes: []string{"acme/*"}}
	owner := exportingAll("acme/nodes")
	_, missing := offeredOf(guestAsking(group), owner)

	assert.Equal(t, []string{"acme/nodes"}, narrowed(group, missing, owner, "catalog"))

	pm := runningPair(t, guestAsking(config.ConnectionRequirement{Plugin: "owner", Operations: []string{"catalog"}, ResourceTypes: []string{"acme/nodes"}}),
		exportingAll("acme/nodes"))
	err := pm.MayBorrow("guest", sdkaction.Descriptor{ID: "peek", Effect: sdkaction.EffectRead, ConnectionOwner: "owner"})
	require.Equal(t, "GRANT_DENIED", v2.ErrorCode(err), "catalog alone reads nothing")
}

// What the page is told a plugin gets is what the grant allows, in both forms of a requirement.
func TestWhatIsShownIsWhatIsGranted(t *testing.T) {
	types := []string{"acme/nodes", "acme/claims", "acme/pools", "acme/secrets"}
	owner := exportingAll(types...)
	for name, requirement := range map[string]config.ConnectionRequirement{
		"two lists": {Plugin: "owner", Operations: []string{"get", "update"}, ResourceTypes: []string{"acme/secrets"}},
		"grants": {Plugin: "owner", Grants: []config.RequirementGrant{
			{Operations: []string{"get", "update"}, ResourceTypes: []string{"acme/secrets"}},
			{Operations: []string{"get"}, ResourceTypes: []string{"acme/pools"}},
		}},
		"a part":  {Plugin: "owner", Optional: true, Operations: []string{"get"}, ResourceTypes: []string{"acme/nodes", "acme/other"}},
		"refused": {Plugin: "owner", Operations: []string{"get"}, ResourceTypes: []string{"acme/nodes", "acme/other"}},
	} {
		pm := runningPair(t, guestAsking(requirement), owner)
		installManifest(t, pm, "owner", "id: owner\ncapabilities: [resource]\nexports:\n  connections:\n    operations: [catalog, get, enumerate, update]\n"+
			"    resource_types: [acme/nodes, acme/claims, acme/pools, acme/secrets]\n")

		shown := pm.connectionAccess(guestAsking(requirement))

		require.Len(t, shown, 1, name)
		said := map[string]bool{}
		for _, pair := range shown[0].Pairs {
			said[pair.Operation+" "+pair.Type] = true
		}
		grant, _ := grantConnections(guestAsking(requirement), owner)
		// The question of a borrowed write names what is shown as changed, and no other type. The same refusal hides the action from agents.
		writes := sdkaction.Descriptor{ID: "mark", Effect: sdkaction.EffectWrite, ConnectionOwner: "owner"}
		var changed []string
		for _, pair := range shown[0].Pairs {
			if pair.Operation == "update" {
				changed = append(changed, pair.Type)
			}
		}
		loan, err := pm.Borrow(t.Context(), "guest", writes, "cluster", nil)
		if len(changed) == 0 {
			require.Equal(t, "GRANT_DENIED", v2.ErrorCode(err), name)
			require.Error(t, pm.MayBorrow("guest", writes), name)
		} else {
			require.NoError(t, err, name)
			assert.ElementsMatch(t, changed, loan.Reach, name)
			require.NoError(t, pm.MayBorrow("guest", writes), name)
		}
		for _, operation := range []string{"catalog", "get", "enumerate", "update"} {
			for _, typ := range append(types, "acme/other") {
				assert.Equal(t, grant.Allows(operation, typ), said[operation+" "+typ], "%s: %s %s", name, operation, typ)
			}
		}
	}
}

// The page shows what the running owner gives, and no pair of an owner that is not there.
func TestThePageShowsNoPairOfAnAbsentOwnerAndReadsTheRunningOne(t *testing.T) {
	guest := guestAsking(config.ConnectionRequirement{Plugin: "owner", Operations: []string{"get"}, ResourceTypes: []string{"acme/nodes"}})
	pm := newTestManager(t)
	require.Empty(t, pm.connectionAccess(guest)[0].Pairs, "not installed")

	installManifest(t, pm, "owner", "id: owner\ncapabilities: [resource]\nexports:\n  connections:\n    operations: [get]\n    resource_types: [acme/pools]\n")
	require.Empty(t, pm.connectionAccess(guest)[0].Pairs, "installed, and it does not export the type")
	owner := newLoadRecord("owner", exportingAll("acme/nodes"), nil)
	owner.Phase, owner.StateMachine = lifecycle.PhaseRunning, nil
	pm.records["owner"] = owner
	require.Len(t, pm.connectionAccess(guest)[0].Pairs, 1, "the running manifest, not the one on disk")
}
