package plugin

import (
	"testing"

	"github.com/stretchr/testify/require"

	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The question of a borrowed action names what the grant lends to it, by the host's own reading of the grant and of the owner's
// catalog: not what the action says of itself.
func TestTheReachOfABorrowedActionIsWhatTheGrantLendsOnTheConnection(t *testing.T) {
	manifests := func(operations ...string) (config.PluginMeta, config.PluginMeta) {
		asked := []string{"acme/widgets", "acme/gadgets", "acme/unserved", "acme/secrets", "flux/*", "gone/*", "other/widgets"}
		requires := []config.ConnectionRequirement{{Plugin: "owner", Operations: operations, ResourceTypes: asked}}
		exports := &config.ConnectionExport{Operations: []string{"catalog", "get", "enumerate", "update"}, ResourceTypes: asked}
		borrower := config.PluginMeta{ID: "borrower", Requires: &config.RequiresSpec{Connections: requires}}
		return borrower, config.PluginMeta{ID: "owner", Exports: &config.ExportsSpec{Connections: exports}}
	}
	named := func(typ, name string) resourcev2.ResourceType {
		return resourcev2.ResourceType{Type: typ, DisplayName: name}
	}
	secret := named("acme/secrets", "Secrets")
	secret.History = &resourcev2.HistoryPolicy{Sensitive: true}
	catalog := resourcev2.Catalog{Types: []resourcev2.ResourceType{
		named("flux/releases", "Releases"), named("acme/gadgets", ""), named("acme/widgets", "Widgets"), secret,
		named("other/widgets", "Widgets"), named("unasked/things", "Things"),
	}}
	reach := func(effect sdkaction.Effect, operations ...string) []string {
		borrower, owner := manifests(operations...)
		grant, err := grantConnections(borrower, owner)
		require.NoError(t, err)
		return lentReach(loanParties{grant: grant, requirement: borrower.Requires.Connections[0]}, catalog, effect)
	}

	// By name, so that the borrower's manifest does not choose which are read first. A type the catalog does not list stands by its key, and so does a group of
	// which it lists none; one that is never lent is not named; two that share a name say which they are.
	all := []string{"acme/gadgets", "acme/unserved", "gone/*", "Releases", "Widgets (acme/widgets)", "Widgets (other/widgets)"}
	require.Equal(t, all, reach(sdkaction.EffectWrite, "catalog", "get", "update"))
	require.Equal(t, all, reach(sdkaction.EffectDestructive, "catalog", "update"))
	require.Equal(t, all, reach(sdkaction.EffectRead, "catalog", "get"))
	require.Equal(t, all, reach(sdkaction.EffectRead, "catalog", "enumerate"))
	// Nothing is lent to change without `update`, and nothing to read with the catalog alone.
	require.Empty(t, reach(sdkaction.EffectWrite, "catalog", "get"))
	require.Empty(t, reach(sdkaction.EffectRead, "catalog"))
}
