package resource

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// reachProvider is a plugin of three types, a pod that holds the declarations a test gives, a peer and a hidden type, each read in full by the sources.
func reachProvider(declare func(typ string) []resourcev2.RelationshipDescriptor) *demandOwnershipRelationshipProvider {
	provider := demandOwnershipTestProvider()
	provider.CatalogFunc = func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		catalog := canonicalTestCatalog("p1", "native::Pod")
		for _, typ := range []string{"native::Peer", "native::Hidden"} {
			catalog.Types = append(catalog.Types, canonicalTestCatalog("p1", typ).Types[0])
		}
		for i := range catalog.Types {
			catalog.Types[i].DefaultRepresentation = "native"
			catalog.Types[i].Capabilities = append(catalog.Types[i].Capabilities, resourcev2.Capability{Operation: resourcev2.OperationSourceUpdates, Scope: resourcev2.QueryScope{}, Guarantee: resourcev2.ContinuityBestEffort})
		}
		return catalog, nil
	}
	provider.GetRelationshipsFunc = func(_ context.Context, _ resourcev2.AccessRoute, typ string) ([]resourcev2.RelationshipDescriptor, error) {
		return declare(typ), nil
	}
	return provider
}

func reachField(relationship resourcev2.RelationshipType, target, path string) resourcev2.RelationshipDescriptor {
	return resourcev2.RelationshipDescriptor{
		Type: relationship, TargetType: target, TargetScope: []resourcev2.ScopeEntry{}, Label: string(relationship),
		Extractor: &resourcev2.RelationshipExtractor{Method: "fieldPath", FieldPath: path},
	}
}

func reachNames(count int) string {
	names := make([]string, count)
	for i := range names {
		names[i] = fmt.Sprintf("%q", fmt.Sprintf("n%03d", i))
	}
	return "[" + strings.Join(names, ",") + "]"
}

func reachNodes(answer graphquery.LiveNeighbourhood) []string {
	ids := make([]string, 0, len(answer.Nodes))
	for _, node := range answer.Nodes {
		ids = append(ids, node.Resource.Reference.Address.ID)
	}
	return ids
}

// reachWalk walks down one step from a pod that the sources list with the body given, and serves the listing of every population the walk opens until it settles.
func reachWalk(t *testing.T, provider *demandOwnershipRelationshipProvider, body string, relationships []string) graphquery.LiveNeighbourhood {
	t.Helper()
	ctrl, _ := newTestControllerWithEmitter(t)
	registerMockPlugin(ctrl, "p1", provider)
	pod := admittedReadTarget(t, ctrl, "p1", "conn-1", "native::Pod")
	record := sourceTestRecord(pod.Target, "pod", "incarnation/pod")
	var err error
	record.Body, err = resourcev2.JSONToValue([]byte(body))
	require.NoError(t, err)
	root := record.Reference
	request := graphquery.LiveRequest{
		Operation: graphquery.OperationNeighbourhood, Target: graphquery.Target{PluginID: "p1", Route: pod.Target.Route, Reference: &root}, Down: 1,
		Relationships: relationships, MaxNodes: graphquery.MaxNeighbourhoodNodes,
	}
	type outcome struct {
		answer graphquery.LiveNeighbourhood
		err    error
	}
	done := make(chan outcome, 1)
	go func() {
		answer, walkErr := NewGraphLive(ctrl, ctrl.boundary).Neighbourhood(testInvocationContext(), request)
		done <- outcome{answer, walkErr}
	}()
	timeout := time.After(30 * time.Second)
	for {
		select {
		case open := <-provider.opens:
			require.Equal(t, "native::Pod", open.request.Target.Type)
			demandSnapshot(open, record)
		case result := <-done:
			require.NoError(t, result.err)
			return result.answer
		case <-timeout:
			t.Fatal("the live walk did not settle")
			return graphquery.LiveNeighbourhood{}
		}
	}
}

func TestGraphLiveAdmitsHolderPopulationUnderTheWalkOperation(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	provider := demandOwnershipTestProvider()
	provider.GetRelationshipsFunc = demandFieldRelationships
	registerMockPlugin(ctrl, "p1", provider)
	peer := admittedReadTarget(t, ctrl, "p1", "conn-1", "native::Peer")
	root := sourceTestRecord(peer.Target, "worker", "").Reference
	request := graphquery.LiveRequest{
		Operation: graphquery.OperationNeighbourhood, Target: graphquery.Target{PluginID: "p1", Route: peer.Target.Route, Reference: &root}, Up: 1, MaxNodes: graphquery.MaxNeighbourhoodNodes,
	}
	var asked string
	denyPods := invocation.NewBoundary(invocation.AuthorizeFunc(func(_ invocation.Principal, op string, target invocation.Target) error {
		if target.ResourceType == "native::Pod" && len(target.Scope) != 0 {
			asked = op
			return resourcev2.NewError("FORBIDDEN", "No pod listing.")
		}
		return nil
	}))

	// A walk that listed the pods would wait for a listing that nothing serves: the deadline only ends that failure.
	ctx, cancel := context.WithTimeout(testInvocationContext(), 10*time.Second)
	defer cancel()

	_, err := NewGraphLive(ctrl, denyPods).Neighbourhood(ctx, request)
	require.Error(t, err)
	assert.Equal(t, request.Operation, asked)
	assert.Empty(t, provider.opens, "a refused population is never listed")
}

func TestGraphLiveOnlyCountsRelationshipsItFollowsTowardTheCutOfAMember(t *testing.T) {
	declare := func(typ string) []resourcev2.RelationshipDescriptor {
		if typ != "native::Pod" {
			return nil
		}
		return []resourcev2.RelationshipDescriptor{reachField(resourcev2.RelUses, "native::Peer", "name"), reachField(resourcev2.RelExposes, "native::Hidden", "many")}
	}
	body := `{"name":"worker","many":` + reachNames(maxGraphIngestEdges+44) + `}`

	t.Run("an extractor of a relationship the walk does not follow", func(t *testing.T) {
		answer := reachWalk(t, reachProvider(declare), body, []string{"uses"})
		assert.Equal(t, []string{"pod", "worker"}, reachNodes(answer))
		assert.False(t, answer.Truncation.Truncated, "300 names of another relationship are not the cut of a walk that follows uses")
	})
	t.Run("a relationship the walk follows", func(t *testing.T) {
		answer := reachWalk(t, reachProvider(declare), body, nil)
		assert.True(t, answer.Truncation.Truncated, "the names of a type the caller may read, past the limit of a member, are the cut of the walk")
	})
}

// A declaration that only the plugin can resolve says so, so that an empty answer is not read as no relationships: the walk tells that a declaration of a relationship it was asked for, between types
// the caller may read, has no extractor and no inverse that has one, and whether a declaration of the host's own said one as well.
func TestGraphLiveSaysWhatOnlyThePluginResolves(t *testing.T) {
	walk := func(declare func(typ string) []resourcev2.RelationshipDescriptor, relationships []string) graphquery.LiveNeighbourhood {
		return reachWalk(t, reachProvider(declare), `{"name":"worker"}`, relationships)
	}
	resolvedByPlugin := resourcev2.RelationshipDescriptor{Type: resourcev2.RelUses, TargetType: "native::Peer", TargetScope: []resourcev2.ScopeEntry{}, Label: "uses", Extractor: nil}
	onlyPod := func(descriptors ...resourcev2.RelationshipDescriptor) func(string) []resourcev2.RelationshipDescriptor {
		return func(typ string) []resourcev2.RelationshipDescriptor {
			if typ != "native::Pod" {
				return nil
			}
			return descriptors
		}
	}

	answer := walk(onlyPod(resolvedByPlugin), nil)
	assert.True(t, answer.ProviderOnly, "no extractor and no inverse: only the plugin resolves it")
	assert.False(t, answer.Computed)

	answer = walk(onlyPod(resolvedByPlugin, reachField(resourcev2.RelExposes, "native::Peer", "name")), nil)
	assert.True(t, answer.ProviderOnly)
	assert.True(t, answer.Computed, "a declaration that the host reads said a relationship as well")

	answer = walk(onlyPod(resolvedByPlugin, reachField(resourcev2.RelExposes, "native::Peer", "name")), []string{"uses"})
	assert.True(t, answer.ProviderOnly)
	assert.False(t, answer.Computed, "the declaration the host reads is of a relationship the walk was not asked for")

	answer = walk(onlyPod(resolvedByPlugin), []string{"exposes"})
	assert.False(t, answer.ProviderOnly, "a relationship that was not asked for is not what is missing")

	inverse := func(typ string) []resourcev2.RelationshipDescriptor {
		switch typ {
		case "native::Pod":
			return []resourcev2.RelationshipDescriptor{resolvedByPlugin}
		case "native::Peer":
			return []resourcev2.RelationshipDescriptor{reachField(resourcev2.RelUses, "native::Pod", "name")}
		}
		return nil
	}
	answer = walk(inverse, nil)
	assert.False(t, answer.ProviderOnly, "a declaration whose inverse the host reads is computed from the other end")
}
