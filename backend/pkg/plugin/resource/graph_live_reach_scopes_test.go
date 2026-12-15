package resource

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// These are the guarantees of a live walk for a caller that may read a type in some of its scopes only: the walk lists the members it reads to find the edges that point at a resource in
// exactly those scopes, so that what it finds is the edges of the members the caller may read, and nothing of the others, not even that they are there, is counted, cut or told.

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

// reachScopedPod is a pod of a namespace, which uses the config map that it names, in the namespace it says.
func reachScopedPod(t *testing.T, target resourcev2.ReadTarget, namespace, id, configMap, configMapNamespace string) resourcev2.Record {
	t.Helper()
	record := sourceTestRecord(target, id, "incarnation/"+id)
	record.Reference.Address.Scope = []resourcev2.ScopeEntry{{Dimension: "namespace", Value: namespace}}
	var err error
	record.Body, err = resourcev2.JSONToValue([]byte(fmt.Sprintf(`{"cm":%q,"metadata":{"namespace":%q}}`, configMap, configMapNamespace)))
	require.NoError(t, err)
	return record
}

// reachInScope lists to a population of the walk the records that are in the namespaces it asked for, as a plugin that honours the scope of a read does.
func reachInScope(open scriptedSourceOpen, records []resourcev2.Record) {
	var observations []resourcev2.SourceObservation
	for _, record := range records {
		if reachHolds(open.request.Target.Scope, record.Reference.Address.Scope) {
			observations = append(observations, resourcev2.SourceObservation{Record: resourcev2.CompactSourceRecord(record)})
		}
	}
	sourceSend(open.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: observations}})
	sourceSend(open.stream, sourceBoundary(resourcev2.EnumerationExhausted))
}

// reachHolds says whether a resource of the scope given by its entries is in a scope that a read asks for: each constraint allows every value, or the value that the resource has.
func reachHolds(asked resourcev2.QueryScope, entries []resourcev2.ScopeEntry) bool {
	for _, constraint := range asked {
		if constraint.Match == resourcev2.ScopeAny {
			continue
		}
		at := slices.IndexFunc(entries, func(entry resourcev2.ScopeEntry) bool { return entry.Dimension == constraint.Dimension })
		if at < 0 || constraint.Values == nil || !slices.Contains(*constraint.Values, entries[at].Value) {
			return false
		}
	}
	return true
}

// reachReadable is what a call may read: the scopes that it may list each type in, as the capabilities of the type say.
func reachReadable() map[string][]resourcev2.QueryScope {
	teamA := []string{"team-a"}
	return map[string][]resourcev2.QueryScope{
		"native::ConfigMap": {{{Dimension: "namespace", Match: resourcev2.ScopeAny}}},
		"native::Pod":       {{{Dimension: "namespace", Match: resourcev2.ScopeOneOf, Values: &teamA}}},
	}
}

// reachCovers says whether a scope holds another, as the SDK says it for the capabilities of a type.
func reachCovers(allowed, asked resourcev2.QueryScope) bool {
	descriptor := resourcev2.ResourceType{Capabilities: []resourcev2.Capability{{Operation: resourcev2.OperationSourceUpdates, Scope: allowed, Guarantee: resourcev2.ContinuityBestEffort}}}
	return resourcev2.SourceGuaranteeForTarget(descriptor, resourcev2.ReadTarget{Scope: asked}) != ""
}

// reachRequest is the walk of the incoming edges of the config map x of the namespace team-a, for a call that may read what it is given: the scopes of each type.
func reachRequest(route resourcev2.AccessRoute, root *resourcev2.ResourceReference, readable map[string][]resourcev2.QueryScope) graphquery.LiveRequest {
	return graphquery.LiveRequest{
		Operation: graphquery.OperationNeighbourhood, Target: graphquery.Target{PluginID: "p1", Route: route, Reference: root}, Up: 1, MaxNodes: graphquery.MaxNeighbourhoodNodes,
		Reads: func(typ string, scope resourcev2.QueryScope) bool {
			for _, allowed := range readable[typ] {
				if reachCovers(allowed, scope) {
					return true
				}
			}
			return false
		},
		ReadScopes: func(typ string) []resourcev2.QueryScope { return readable[typ] },
	}
}

// A type that the caller may read in one namespace is read in that namespace: the pods of it that use the config map are its edges, and the pods of another namespace are not listed, so that
// they are not counted, cut or told, however many there are.
func TestGraphLiveReadsAHolderTypeInTheScopesTheCallerMayReadAndInNoOther(t *testing.T) {
	provider := reachScopedProvider()
	ctrl, _ := newTestControllerWithEmitter(t)
	registerMockPlugin(ctrl, "p1", provider)
	pods, configMaps := reachScopedTarget(t, ctrl, "native::Pod"), reachScopedTarget(t, ctrl, "native::ConfigMap")
	root := sourceTestRecord(configMaps.Target, "x", "").Reference
	root.Address.Scope = []resourcev2.ScopeEntry{{Dimension: "namespace", Value: "team-a"}}
	records := []resourcev2.Record{reachScopedPod(t, pods.Target, "team-a", "p1", "x", "team-a"), reachScopedPod(t, pods.Target, "team-a", "p2", "other", "team-a")}
	for i := range 300 {
		records = append(records, reachScopedPod(t, pods.Target, "team-b", fmt.Sprintf("b%03d", i), "x", "team-a"))
	}

	type outcome struct {
		answer graphquery.LiveNeighbourhood
		err    error
	}
	done := make(chan outcome, 1)
	go func() {
		answer, err := NewGraphLive(ctrl, ctrl.boundary).Neighbourhood(testInvocationContext(), reachRequest(pods.Target.Route, &root, reachReadable()))
		done <- outcome{answer, err}
	}()
	var opened []string
	timeout := time.After(30 * time.Second)
	for settled := false; !settled; {
		select {
		case open := <-provider.opens:
			opened = append(opened, fmt.Sprintf("%s %s", open.request.Target.Type, describeQueryScope(open.request.Target.Scope)))
			reachInScope(open, records)
		case result := <-done:
			require.NoError(t, result.err)
			assert.Equal(t, []string{"x", "p1"}, reachNodes(result.answer), "the config map, and the pod of its namespace that uses it")
			assert.Len(t, result.answer.Edges, 1)
			assert.False(t, result.answer.Truncation.Truncated, "300 pods of another namespace are not a cut of this walk")
			assert.Empty(t, result.answer.Unread)
			settled = true
		case <-timeout:
			t.Fatal("the live walk did not settle")
		}
	}
	assert.Equal(t, []string{"native::Pod namespace=team-a"}, opened, "the pods were listed in the namespace the caller may read, and in no other")
}

// What the plugin refuses to list of a type that the caller may read in some scopes is told: the walk tried it, and a population that it tried reveals nothing that the caller may not see.
func TestGraphLiveReportsAHolderTypeItTriedInAScopeAndThePluginRefused(t *testing.T) {
	provider := &refusingMemberProvider{demandOwnershipRelationshipProvider: reachScopedProvider(), refused: "native::Pod"}
	ctrl, _ := newTestControllerWithEmitter(t)
	registerMockPlugin(ctrl, "p1", provider)
	configMaps := reachScopedTarget(t, ctrl, "native::ConfigMap")
	root := sourceTestRecord(configMaps.Target, "x", "").Reference
	root.Address.Scope = []resourcev2.ScopeEntry{{Dimension: "namespace", Value: "team-a"}}
	ctx, cancel := context.WithTimeout(testInvocationContext(), 10*time.Second)
	defer cancel()

	answer, err := NewGraphLive(ctrl, ctrl.boundary).Neighbourhood(ctx, reachRequest(configMaps.Target.Route, &root, reachReadable()))

	require.NoError(t, err)
	assert.Equal(t, []string{"x"}, reachNodes(answer))
	assert.Equal(t, []graphquery.Unread{{Connection: "conn-1", Type: "native::Pod", Reason: graphquery.UnreadRefused}}, answer.Unread)
}

// A declaration that only the plugin resolves is told when it is between types that the caller may read in some of their scopes, as it is for types that it may read in all of them.
func TestGraphLiveSaysWhatOnlyThePluginResolvesForTypesReadableInSomeScopes(t *testing.T) {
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
	request := reachRequest(pods.Target.Route, &root, reachReadable())
	request.Up, request.Down = 0, 1

	answer, err := NewGraphLive(ctrl, ctrl.boundary).Neighbourhood(testInvocationContext(), request)

	require.NoError(t, err)
	assert.True(t, answer.ProviderOnly, "pods are readable in a namespace, and config maps in every one: what resolves a pod to a config map is the plugin's")
	assert.False(t, answer.Computed)
}

// A walk that attaches a population to a session the plugin has already refused, which the person's other windows share, is refused at once: it drops the populations of the type that it has still to
// attach, in the other scopes, and goes on, and tells the type once.
func TestGraphLiveDropsTheOtherScopesOfATypeWhoseSessionThePluginAlreadyRefused(t *testing.T) {
	provider := &refusingMemberProvider{demandOwnershipRelationshipProvider: reachScopedProvider(), refused: "native::Pod"}
	ctrl, _ := newTestControllerWithEmitter(t)
	registerMockPlugin(ctrl, "p1", provider)
	route := resourcev2.AccessRoute{Connection: "conn-1"}
	configMaps := reachScopedTarget(t, ctrl, "native::ConfigMap")
	root := sourceTestRecord(configMaps.Target, "x", "").Reference
	root.Address.Scope = []resourcev2.ScopeEntry{{Dimension: "namespace", Value: "team-a"}}
	teamA := reachResolve(t, ctrl, "native::Pod", resourcev2.QueryScope{{Dimension: "namespace", Match: resourcev2.ScopeOneOf, Values: &[]string{"team-a"}}})
	reader, walker := invocation.NewScope(invocation.KindWindow), invocation.NewScope(invocation.KindWindow)
	t.Cleanup(func() {
		ctrl.RetireSourceOwner(reader.Principal().Owner())
		ctrl.RetireSourceOwner(walker.Principal().Owner())
	})
	_, err := ctrl.OpenSourceView(reader.Context(t.Context()), "p1", HostSourceViewRequest{TargetID: teamA.TargetID, Target: teamA.Target, Updates: "ifSupported"})
	require.NoError(t, err)
	require.Eventually(t, func() bool {
		states, statesErr := ctrl.GetSourceStates(testInvocationContext(), "p1", route)
		status := states.Types["native::Pod"]
		return statesErr == nil && sourceStatusDenied(&status)
	}, 10*time.Second, 5*time.Millisecond, "the session that the person's window reads was refused by the plugin")
	teams := []string{"team-a", "team-b"}
	readable := reachReadable()
	readable["native::Pod"] = []resourcev2.QueryScope{{{Dimension: "namespace", Match: resourcev2.ScopeOneOf, Values: &teams}}}
	ctx, cancel := context.WithTimeout(walker.Context(t.Context()), 10*time.Second)
	defer cancel()

	answer, err := NewGraphLive(ctrl, ctrl.boundary).Neighbourhood(ctx, reachRequest(route, &root, readable))

	require.NoError(t, err)
	assert.Equal(t, []string{"x"}, reachNodes(answer))
	assert.Equal(t, []graphquery.Unread{{Connection: "conn-1", Type: "native::Pod", Reason: graphquery.UnreadRefused}}, answer.Unread)
}

// A plugin that refuses to list a type refuses it in every scope: the walk drops the populations it had for the type in the other scopes and goes on, and tells the type once.
func TestGraphLiveStopsListingATypeInItsOtherScopesOnceThePluginRefusedIt(t *testing.T) {
	provider := &refusingMemberProvider{demandOwnershipRelationshipProvider: reachScopedProvider(), refused: "native::Pod"}
	ctrl, _ := newTestControllerWithEmitter(t)
	registerMockPlugin(ctrl, "p1", provider)
	configMaps := reachScopedTarget(t, ctrl, "native::ConfigMap")
	root := sourceTestRecord(configMaps.Target, "x", "").Reference
	root.Address.Scope = []resourcev2.ScopeEntry{{Dimension: "namespace", Value: "team-a"}}
	teams := []string{"team-a", "team-b", "team-c"}
	readable := reachReadable()
	readable["native::Pod"] = []resourcev2.QueryScope{{{Dimension: "namespace", Match: resourcev2.ScopeOneOf, Values: &teams}}}
	ctx, cancel := context.WithTimeout(testInvocationContext(), 10*time.Second)
	defer cancel()

	answer, err := NewGraphLive(ctrl, ctrl.boundary).Neighbourhood(ctx, reachRequest(configMaps.Target.Route, &root, readable))

	require.NoError(t, err)
	assert.Equal(t, []string{"x"}, reachNodes(answer))
	assert.Equal(t, []graphquery.Unread{{Connection: "conn-1", Type: "native::Pod", Reason: graphquery.UnreadRefused}}, answer.Unread, "told once, for the three scopes it was tried in")
}

// The scopes that a caller may read a type in are the scopes that the walk reads it in, and no more of them than the walk reads populations: a scope that allows several values of a dimension is read in
// each, the product of the dimensions is bounded, and a scope that allows nothing, or is not one, is read in none.
func TestScopeEntriesListsTheScopesAPopulationIsReadIn(t *testing.T) {
	values := func(of ...string) *[]string { return &of }
	one := func(dimension string, of ...string) resourcev2.ScopeConstraint {
		return resourcev2.ScopeConstraint{Dimension: dimension, Match: resourcev2.ScopeOneOf, Values: values(of...)}
	}
	every := func(dimension string) resourcev2.ScopeConstraint {
		return resourcev2.ScopeConstraint{Dimension: dimension, Match: resourcev2.ScopeAny}
	}
	entry := func(dimension, value string) resourcev2.ScopeEntry {
		return resourcev2.ScopeEntry{Dimension: dimension, Value: value}
	}

	assert.Equal(t, [][]resourcev2.ScopeEntry{nil}, scopeEntries(nil), "no dimension is the one scope that reads the type whole")
	assert.Equal(t, [][]resourcev2.ScopeEntry{nil}, scopeEntries(resourcev2.QueryScope{every("namespace"), every("cluster")}), "and so is every value of every dimension")
	assert.Equal(t, [][]resourcev2.ScopeEntry{{entry("namespace", "a")}, {entry("namespace", "b")}}, scopeEntries(resourcev2.QueryScope{one("namespace", "a", "b"), every("cluster")}),
		"a dimension that allows two values is two scopes, and one that allows all of them names nothing")
	assert.Equal(t, [][]resourcev2.ScopeEntry{
		{entry("namespace", "a"), entry("cluster", "x")}, {entry("namespace", "a"), entry("cluster", "y")}, {entry("namespace", "b"), entry("cluster", "x")}, {entry("namespace", "b"), entry("cluster", "y")},
	}, scopeEntries(resourcev2.QueryScope{one("namespace", "a", "b"), one("cluster", "x", "y")}), "two dimensions are the product of their values")
	assert.Empty(t, scopeEntries(resourcev2.QueryScope{one("namespace")}), "a dimension that allows no value allows no scope")
	assert.Empty(t, scopeEntries(resourcev2.QueryScope{{Dimension: "namespace", Match: resourcev2.ScopeOneOf}}), "and so does one that is not valid")

	many := make([]string, 200)
	for i := range many {
		many[i] = fmt.Sprintf("n%03d", i)
	}
	assert.Len(t, scopeEntries(resourcev2.QueryScope{one("namespace", many...), one("cluster", many...)}), maxGraphPopulations+1, "a product is not built past one more than the walk reads populations")
}

// A type that the caller may read in more scopes than a walk reads populations is refused as a walk is that reads more populations than it may: the bound is on the walk, and it depends only on
// what the caller may read.
func TestGraphLiveRefusesATypeReadableInMoreScopesThanItReadsPopulations(t *testing.T) {
	provider := reachScopedProvider()
	ctrl, _ := newTestControllerWithEmitter(t)
	registerMockPlugin(ctrl, "p1", provider)
	configMaps := reachScopedTarget(t, ctrl, "native::ConfigMap")
	root := sourceTestRecord(configMaps.Target, "x", "").Reference
	root.Address.Scope = []resourcev2.ScopeEntry{{Dimension: "namespace", Value: "team-a"}}
	namespaces := make([]string, maxGraphPopulations+1)
	for i := range namespaces {
		namespaces[i] = fmt.Sprintf("team-%03d", i)
	}
	readable := reachReadable()
	readable["native::Pod"] = []resourcev2.QueryScope{{{Dimension: "namespace", Match: resourcev2.ScopeOneOf, Values: &namespaces}}}
	ctx, cancel := context.WithTimeout(testInvocationContext(), 10*time.Second)
	defer cancel()

	_, err := NewGraphLive(ctrl, ctrl.boundary).Neighbourhood(ctx, reachRequest(configMaps.Target.Route, &root, readable))

	require.Equal(t, "RESOURCE_LIMIT", resourcev2.ErrorCode(err))
	assert.Empty(t, provider.opens, "and no population was read for it")
}

func describeQueryScope(scope resourcev2.QueryScope) string {
	var out []string
	for _, constraint := range scope {
		if constraint.Match == resourcev2.ScopeAny || constraint.Values == nil {
			out = append(out, constraint.Dimension+"=*")
			continue
		}
		for _, value := range *constraint.Values {
			out = append(out, constraint.Dimension+"="+value)
		}
	}
	return strings.Join(out, ",")
}
