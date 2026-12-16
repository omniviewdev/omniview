package resource

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// reachScopedProvider is a plugin of two types that are scoped by namespace: pods, which use the config map that their field cm names, in the namespace they are in, and config maps.
func reachScopedProvider() *demandOwnershipRelationshipProvider {
	provider := demandOwnershipTestProvider()
	namespaces := []resourcev2.Dimension{{Name: "namespace"}}
	every := resourcev2.QueryScope{{Dimension: "namespace", Match: resourcev2.ScopeAny}}
	provider.CatalogFunc = func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		catalog := canonicalTestCatalog("p1", "native::Pod")
		catalog.Types = append(catalog.Types, canonicalTestCatalog("p1", "native::ConfigMap").Types[0])
		for i := range catalog.Types {
			descriptor := &catalog.Types[i]
			descriptor.DefaultRepresentation = "native"
			descriptor.IdentityDimensions, descriptor.QueryDimensions = namespaces, namespaces
			for c := range descriptor.Capabilities {
				descriptor.Capabilities[c].Scope = every
			}
			descriptor.Capabilities = append(descriptor.Capabilities, resourcev2.Capability{Operation: resourcev2.OperationSourceUpdates, Scope: every, Guarantee: resourcev2.ContinuityBestEffort})
		}
		return catalog, nil
	}
	provider.GetRelationshipsFunc = func(_ context.Context, _ resourcev2.AccessRoute, typ string) ([]resourcev2.RelationshipDescriptor, error) {
		if typ != "native::Pod" {
			return nil, nil
		}
		uses := reachField(resourcev2.RelUses, "native::ConfigMap", "cm")
		uses.ScopeExtractors = []resourcev2.ScopeExtractor{{Dimension: "namespace", FieldPath: "metadata.namespace"}}
		return []resourcev2.RelationshipDescriptor{uses}, nil
	}
	return provider
}

// reachScopedTarget is what the host resolves a type of the plugin to, in every scope.
func reachScopedTarget(t *testing.T, ctrl *controller, typ string) ResolvedTarget {
	t.Helper()
	return reachResolve(t, ctrl, typ, resourcev2.QueryScope{{Dimension: "namespace", Match: resourcev2.ScopeAny}})
}

// reachResolve is what the host resolves a type of the plugin to, in a scope.
func reachResolve(t *testing.T, ctrl *controller, typ string, scope resourcev2.QueryScope) ResolvedTarget {
	t.Helper()
	route := resourcev2.AccessRoute{Connection: "conn-1"}
	catalog, err := ctrl.Catalog(testInvocationContext(), "p1", resourcev2.CatalogRequest{Route: route})
	require.NoError(t, err)
	for _, descriptor := range catalog.Types {
		if descriptor.Type != typ {
			continue
		}
		target, resolveErr := ctrl.ResolveTarget(testInvocationContext(), "p1", ResolveTargetRequest{Route: route, Type: typ, Representation: descriptor.Representations[0].ID, Scope: scope})
		require.NoError(t, resolveErr)
		return target
	}
	require.Fail(t, "the type is not in the catalog", typ)
	return ResolvedTarget{}
}

func reachRequest(route resourcev2.AccessRoute, root *resourcev2.ResourceReference) graphquery.LiveRequest {
	return graphquery.LiveRequest{
		Operation: graphquery.OperationNeighbourhood, Target: graphquery.Target{PluginID: "p1", Route: route, Reference: root}, Up: 1, MaxNodes: graphquery.MaxNeighbourhoodNodes,
	}
}

func TestGraphLiveReportsAHolderTypeItTriedInAScopeAndThePluginRefused(t *testing.T) {
	provider := &refusingMemberProvider{demandOwnershipRelationshipProvider: reachScopedProvider(), refused: "native::Pod"}
	ctrl, _ := newTestControllerWithEmitter(t)
	registerMockPlugin(ctrl, "p1", provider)
	configMaps := reachScopedTarget(t, ctrl, "native::ConfigMap")
	root := sourceTestRecord(configMaps.Target, "x", "").Reference
	root.Address.Scope = []resourcev2.ScopeEntry{{Dimension: "namespace", Value: "team-a"}}
	ctx, cancel := context.WithTimeout(testInvocationContext(), 10*time.Second)
	defer cancel()

	answer, err := NewGraphLive(ctrl, ctrl.boundary).Neighbourhood(ctx, reachRequest(configMaps.Target.Route, &root))

	require.NoError(t, err)
	assert.Equal(t, []string{"x"}, reachNodes(answer))
	assert.Equal(t, []graphquery.Unread{{Connection: "conn-1", Type: "native::Pod", Reason: graphquery.UnreadRefused}}, answer.Unread)
}

func TestGraphLiveSaysWhatOnlyThePluginResolvesForScopedTypes(t *testing.T) {
	provider := reachScopedProvider()
	provider.GetRelationshipsFunc = func(_ context.Context, _ resourcev2.AccessRoute, typ string) ([]resourcev2.RelationshipDescriptor, error) {
		if typ != "native::Pod" {
			return nil, nil
		}
		return []resourcev2.RelationshipDescriptor{{Type: resourcev2.RelUses, TargetType: "native::ConfigMap", TargetScope: []resourcev2.ScopeEntry{}, Label: "uses", Extractor: nil}}, nil
	}
	ctrl, _ := newTestControllerWithEmitter(t)
	registerMockPlugin(ctrl, "p1", provider)
	pods := reachScopedTarget(t, ctrl, "native::Pod")
	root := sourceTestRecord(pods.Target, "p1", "").Reference
	root.Address.Scope = []resourcev2.ScopeEntry{{Dimension: "namespace", Value: "team-a"}}
	request := reachRequest(pods.Target.Route, &root)
	request.Up, request.Down = 0, 1

	answer, err := NewGraphLive(ctrl, ctrl.boundary).Neighbourhood(testInvocationContext(), request)

	require.NoError(t, err)
	assert.True(t, answer.ProviderOnly, "only the plugin resolves a pod to a config map")
	assert.False(t, answer.Computed)
}
