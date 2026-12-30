package resource

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// A provider that states no source sessions can stream no list. The SDK's own controller states them for every type it lists, so this is a provider written by hand.
func TestAListOfAPluginThatCannotStreamIsRefusedAndNamesTheType(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	pages := 0
	provider := &mockProvider{
		CatalogFunc: func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
			catalog := canonicalTestCatalog("p1", "native::Pod")
			catalog.Types[0].Capabilities = append(catalog.Types[0].Capabilities, resourcev2.Capability{Operation: resourcev2.OperationEnumerate})
			return catalog, nil
		},
		EnumerateFunc: func(context.Context, resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
			pages++
			return resourcev2.SourcePage{}, nil
		},
		GetFunc: func(_ context.Context, request resourcev2.GetRequest) (resourcev2.Record, error) {
			address := request.Reference.Address
			return canonicalTestRecord(address.Provider, address.Authority, address.Type, address.ID), nil
		},
	}
	registerMockPlugin(ctrl, "p1", provider)
	target := admittedReadTarget(t, ctrl, "p1", "conn-1", "native::Pod")

	for _, updates := range []string{"none", "ifSupported"} {
		_, err := ctrl.openView(testInvocationContext(), "p1", HostSourceViewRequest{TargetID: target.TargetID, Target: target.Target, Updates: updates})
		require.Equal(t, "UNSUPPORTED", resourcev2.ErrorCode(err), updates)
		require.ErrorContains(t, err, "cannot stream a list of native::Pod", updates)
	}
	require.Zero(t, pages, "the plugin is not asked for pages in the place of a stream")
	require.Empty(t, ctrl.sources.sessions, "nothing is kept of a refused list")
}
