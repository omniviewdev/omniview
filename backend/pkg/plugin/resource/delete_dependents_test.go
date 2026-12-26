package resource

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

type dependentCounterFunc func(context.Context, string, resourcev2.AccessRoute, resourcev2.ResourceReference) access.DependentCounts

func (f dependentCounterFunc) CountDependents(ctx context.Context, plugin string, route resourcev2.AccessRoute, reference resourcev2.ResourceReference) access.DependentCounts {
	return f(ctx, plugin, route, reference)
}

// linkedCounter is a counter that reads links too, as the graph of the host does.
type linkedCounter struct {
	dependentCounterFunc
	linked access.LinkedEvidence
}

func (c linkedCounter) LinkedResources(context.Context, string, resourcev2.AccessRoute, resourcev2.ResourceReference) (*access.LinkedEvidence, actions.Users) {
	return &c.linked, actions.Users{}
}

// The question of a deletion holds what the graph says keys link to its target, beside the count.
func TestDeleteReviewHoldsTheLinksOfItsTarget(t *testing.T) {
	linked := access.LinkedEvidence{Items: []access.LinkedResource{{
		Direction: "from", Relationship: "backed_by", Plugin: "other", Type: "widgets", Connection: "conn-2", Name: "widget-1", Hidden: false,
	}}, Omitted: 0, Partial: false, Reason: ""}
	counter := linkedCounter{
		dependentCounterFunc: func(context.Context, string, resourcev2.AccessRoute, resourcev2.ResourceReference) access.DependentCounts {
			return countedOf(0, false)
		},
		linked: linked,
	}
	provider := &refusingMemberProvider{demandOwnershipRelationshipProvider: demandOwnershipTestProvider(), refused: ""}
	provider.GetRelationshipsFunc = ownedByName

	evidence, err := reviewWith(t, provider, reviewShape{descriptor: nil, plain: true, counter: counter}, nil, nil)

	require.NoError(t, err)
	require.NotNil(t, evidence.LinkedEvidence)
	assert.Equal(t, linked, *evidence.LinkedEvidence)
}

func countedOf(n int, partial bool, types ...access.DependentCount) access.DependentCounts {
	return access.DependentCounts{Total: &access.DependentNumber{N: n, AtLeast: false}, ByType: types, OmittedTypes: 0, Partial: partial, Reason: ""}
}

// The review lists what the host's ownership walk could verify, and says how many of each type the graph counted. The list names three members, the count says there are more of them and of
// other types: the person who confirms reads both, and the count is read as the window that deletes.
func TestDeleteReviewShowsTheGraphsCountBesideTheExactList(t *testing.T) {
	provider := &refusingMemberProvider{demandOwnershipRelationshipProvider: demandOwnershipTestProvider(), refused: ""}
	provider.GetRelationshipsFunc = ownedByName
	var bounded bool
	counter := dependentCounterFunc(func(ctx context.Context, plugin string, _ resourcev2.AccessRoute, reference resourcev2.ResourceReference) access.DependentCounts {
		_, bounded = ctx.Deadline()
		require.Equal(t, "p1", plugin)
		require.Equal(t, "holder", reference.Address.ID)
		return countedOf(40, false,
			access.DependentCount{Type: "native::Pod", DependentNumber: access.DependentNumber{N: 38, AtLeast: false}},
			access.DependentCount{Type: "native::Peer", DependentNumber: access.DependentNumber{N: 2, AtLeast: false}},
		)
	})

	evidence, err := reviewWith(t, provider, reviewShape{descriptor: nil, plain: false, counter: counter}, nil, threeOwned(t))

	require.NoError(t, err)
	assert.True(t, bounded, "the count is read under the deadline of the review")
	require.Len(t, evidence.Dependents, 3, "the exact list is the walk's, and is not replaced by the count")
	require.NotNil(t, evidence.DependentCounts)
	assert.Equal(t, 40, evidence.DependentCounts.Total.N)
	assert.Len(t, evidence.DependentCounts.ByType, 2)
}

// The graph's answer is one of two things, a count or the word that it gave none. A review that has no graph, one whose graph did not answer and one whose reader may not read the connection
// all say the same words, and none of them says none.
func TestDeleteReviewSaysTheGraphGaveNoCountAndNeverNone(t *testing.T) {
	for _, test := range []struct {
		name    string
		counter actions.DependentCounter
	}{
		{"no graph in the host", nil},
		{"a graph that gave no count", dependentCounterFunc(func(context.Context, string, resourcev2.AccessRoute, resourcev2.ResourceReference) access.DependentCounts {
			return access.NotCounted()
		})},
		{"a graph that answered with no total", dependentCounterFunc(func(context.Context, string, resourcev2.AccessRoute, resourcev2.ResourceReference) access.DependentCounts {
			return access.DependentCounts{Total: nil, ByType: nil, OmittedTypes: 0, Partial: true, Reason: ""}
		})},
	} {
		t.Run(test.name, func(t *testing.T) {
			provider := &refusingMemberProvider{demandOwnershipRelationshipProvider: demandOwnershipTestProvider(), refused: ""}
			provider.GetRelationshipsFunc = ownedByName

			evidence, err := reviewWith(t, provider, reviewShape{descriptor: nil, plain: true, counter: test.counter}, nil, nil)

			require.NoError(t, err)
			require.NotNil(t, evidence.DependentCounts)
			assert.Equal(t, access.NotCounted(), *evidence.DependentCounts)
			encoded, err := json.Marshal(evidence.DependentCounts)
			require.NoError(t, err)
			assert.JSONEq(t, `{"reason":"notCounted"}`, string(encoded), "no total, so no number that a window could draw as zero")
		})
	}
}

// A count that reached the bound or did not read everything keeps saying so: an exact zero that is partial is not the word "none".
func TestDeleteReviewKeepsWhatBoundedTheCount(t *testing.T) {
	counter := dependentCounterFunc(func(context.Context, string, resourcev2.AccessRoute, resourcev2.ResourceReference) access.DependentCounts {
		return access.DependentCounts{
			Total:        &access.DependentNumber{N: 50000, AtLeast: true},
			ByType:       []access.DependentCount{{Type: "native::Pod", DependentNumber: access.DependentNumber{N: 50000, AtLeast: true}}},
			OmittedTypes: 0, Partial: true, Reason: "",
		}
	})
	provider := &refusingMemberProvider{demandOwnershipRelationshipProvider: demandOwnershipTestProvider(), refused: ""}
	provider.GetRelationshipsFunc = ownedByName

	evidence, err := reviewWith(t, provider, reviewShape{descriptor: nil, plain: true, counter: counter}, nil, nil)

	require.NoError(t, err)
	require.NotNil(t, evidence.DependentCounts)
	assert.True(t, evidence.DependentCounts.Total.AtLeast)
	assert.True(t, evidence.DependentCounts.ByType[0].AtLeast)
	assert.True(t, evidence.DependentCounts.Partial)
}

// What the hub answers is cut to numbers by type. Nothing of the answer's page, its coverage populations or the history reaches the question, and an answer with no total is not a count.
func TestDependentCountsOfTheHubAnswer(t *testing.T) {
	counted := func(total graphquery.Count, byType ...graphquery.TypeCount) graphquery.Dependents {
		return graphquery.Dependents{Total: &total, ByType: byType}
	}
	partial := counted(graphquery.Count{N: 3})
	partial.Coverage.Partial = true
	skipped := counted(graphquery.Count{N: 3})
	skipped.Coverage.Skipped = []graphquery.Skipped{{Plugin: "acme", Connection: "conn-1", Reason: graphquery.SkipNotObserved}}
	truncated := counted(graphquery.Count{N: 9, AtLeast: true})
	truncated.Truncation.Truncated = true

	for _, test := range []struct {
		name   string
		answer graphquery.Dependents
		want   access.DependentCounts
	}{
		{"exact", counted(graphquery.Count{N: 3}, graphquery.TypeCount{Type: "widgets", Count: graphquery.Count{N: 3}}),
			countedOf(3, false, access.DependentCount{Type: "widgets", DependentNumber: access.DependentNumber{N: 3, AtLeast: false}})},
		{"none, and the graph read all of it", counted(graphquery.Count{N: 0}), countedOf(0, false)},
		{"none, and a population was not observed", func() graphquery.Dependents {
			answer := counted(graphquery.Count{N: 0})
			answer.Coverage.Partial = true
			return answer
		}(), countedOf(0, true)},
		{"a population that was not observed", partial, countedOf(3, true)},
		{"a connection that was skipped", skipped, countedOf(3, true)},
		{"cut by a bound", truncated, access.DependentCounts{Total: &access.DependentNumber{N: 9, AtLeast: true}, ByType: nil, OmittedTypes: 0, Partial: true, Reason: ""}},
		{"no total", graphquery.Dependents{}, access.NotCounted()},
		{"not counted", graphquery.Dependents{Reason: graphquery.CountNotCounted}, access.NotCounted()},
	} {
		t.Run(test.name, func(t *testing.T) {
			assert.Equal(t, test.want, dependentCountsOf(&test.answer))
		})
	}
}

// A read that no boundary admits and a host with no hub answer alike: the word that the graph gave no count. What the person may not read is not told apart from what has no history.
func TestGraphDependentsAnswersAlikeWhenTheReadIsRefusedAndWhenThereIsNoGraph(t *testing.T) {
	deny := invocation.NewBoundary(invocation.AuthorizeFunc(func(invocation.Principal, string, invocation.Target) error {
		return resourcev2.NewError("FORBIDDEN", "No.")
	}))
	allow := invocation.NewBoundary(invocation.AuthorizeFunc(func(invocation.Principal, string, invocation.Target) error { return nil }))
	reference := resourcev2.ResourceReference{
		Address:     resourcev2.ResourceAddress{Provider: "p", Authority: "a", Type: "native::Pod", ID: "pod-1", Scope: nil},
		Incarnation: new("uid-1"),
	}
	route := resourcev2.AccessRoute{Connection: "conn-1"}
	ctx := invocation.NewScope(invocation.KindWindow).Context(t.Context())

	refused := NewGraphDependents(deny, &graphquery.Hub{}, &GraphReadPool{}).CountDependents(ctx, "p1", route, reference)
	noGraph := NewGraphDependents(allow, nil, nil).CountDependents(ctx, "p1", route, reference)
	invalid := NewGraphDependents(allow, nil, nil).CountDependents(ctx, "", route, reference)

	assert.Equal(t, access.NotCounted(), refused)
	assert.Equal(t, refused, noGraph)
	assert.Equal(t, refused, invalid)
}

// The verified evidence of a review is read first, for every target, exactly as it is without the counts; the advisory counts come after all of it. A count can therefore never take the time
// that a record read or the ownership walk of a later target needs.
func TestDeleteReviewReadsAllItsEvidenceBeforeItCountsAnything(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	newTestActionRecorder(t, ctrl)
	provider := finiteTestProvider("native")
	catalog := canonicalTestCatalog("native", "pods")
	catalog.Types[0].Facts = []resourcev2.FactField{{Name: "delete.finalizers", Kind: resourcev2.FactKindStrings}}
	provider.setCatalog(func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) { return catalog, nil })
	var mu sync.Mutex
	var log []string
	note := func(what string) {
		mu.Lock()
		defer mu.Unlock()
		log = append(log, what)
	}
	provider.GetFunc = func(_ context.Context, req resourcev2.GetRequest) (resourcev2.Record, error) {
		note("read")
		record := batchDeleteRecord(req)
		record.Derived = &resourcev2.DerivedFacts{Facts: map[string]resourcev2.FactValue{"delete.finalizers": resourcev2.StringsFact([]string{"example.org/cleanup"})}}
		return record, nil
	}
	provider.MutateFunc = func(_ context.Context, req resourcev2.MutationRequest) (resourcev2.Record, error) {
		return batchDeleteRecord(resourcev2.GetRequest{Route: req.Route, Reference: req.Reference, Representation: "native"}), nil
	}
	registerMockPlugin(ctrl, "p1", provider)
	ctrl.SetDependents(dependentCounterFunc(func(context.Context, string, resourcev2.AccessRoute, resourcev2.ResourceReference) access.DependentCounts {
		note("count")
		return access.NotCounted()
	}))
	input := nativeDeleteBatchRequest(t, ctrl, "a", "b", "c", "d", "e", "f", "g")
	presented := make(chan access.Confirmation, 1)
	ctrl.SetBroker(actions.NewBroker(deleteConsentApprover(func(_ context.Context, confirmation access.Confirmation) (bool, error) {
		presented <- confirmation
		return true, nil
	})))

	_, err := ctrl.RunDeleteBatch(invocation.NewScope(invocation.KindWindow).Context(t.Context()), "p1", input)

	require.NoError(t, err)
	mu.Lock()
	defer mu.Unlock()
	firstCount := slices.Index(log, "count")
	require.Positive(t, firstCount)
	require.Equal(t, 7, strings.Count(strings.Join(log, ","), "count"), "each target once, before the question: after the yes nothing is counted")
	require.NotContains(t, log[:firstCount], "count")
	for _, what := range log[firstCount:] {
		if what == "read" {
			// The reads that follow the counts are the ones the approval makes (the recheck of each target), not the review's.
			break
		}
		require.Equal(t, "count", what, "the counts are one run, after the review's reads")
	}
	var display struct {
		Targets []struct {
			Evidence *actions.DeleteEvidence `json:"evidence"`
		} `json:"targets"`
	}
	require.NoError(t, json.Unmarshal([]byte((<-presented).ArgumentsJSON), &display))
	require.Len(t, display.Targets, 7)
	for i, target := range display.Targets {
		require.NotNil(t, target.Evidence, "target %d", i)
		require.Equal(t, []string{"example.org/cleanup"}, target.Evidence.Finalizers, "target %d keeps the evidence that was read for it", i)
		require.Equal(t, new(access.NotCounted()), target.Evidence.DependentCounts)
	}
}

// The authenticated Mutate of a delete asks with the count of what depends on its target, read as the window that asks.
func TestMutateDeleteConfirmationCarriesTheCountOfItsTarget(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	newTestActionRecorder(t, ctrl)
	provider := finiteTestProvider("native")
	registerMockPlugin(ctrl, "p1", provider)
	var kind invocation.Kind
	var reference resourcev2.ResourceReference
	ctrl.SetDependents(dependentCounterFunc(func(ctx context.Context, _ string, _ resourcev2.AccessRoute, ref resourcev2.ResourceReference) access.DependentCounts {
		request, _ := invocation.FromContext(ctx)
		kind, reference = request.Principal().Kind(), ref
		return countedOf(2, false, access.DependentCount{Type: "native::Pod", DependentNumber: access.DependentNumber{N: 2, AtLeast: false}})
	}))
	presented := make(chan access.Confirmation, 1)
	ctrl.SetBroker(actions.NewBroker(deleteConsentApprover(func(_ context.Context, confirmation access.Confirmation) (bool, error) {
		presented <- confirmation
		return false, nil
	})))
	request := deleteConsentRequest(t, ctrl)

	_, err := ctrl.Mutate(invocation.NewScope(invocation.KindWindow).Context(t.Context()), "p1", request)

	require.Error(t, err)
	confirmation := <-presented
	require.Equal(t, "exact", confirmation.Stage)
	require.Equal(t, new(countedOf(2, false, access.DependentCount{Type: "native::Pod", DependentNumber: access.DependentNumber{N: 2, AtLeast: false}})), confirmation.DependentCounts)
	require.Equal(t, invocation.KindWindow, kind)
	require.Equal(t, request.Reference, reference)
}

// A resource that is reached both as one that depends on the target and as one that the target owns is one resource. The two counts of the graph do not say which resources they
// counted, so the question never adds them up: where both walks reached a type, the number is a least one.
func TestAResourceReachedByBothWalksIsNotCountedTwice(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		host := newHostWindowRealm()
		rig := newGraphArmRigOver(t, &host)
		// A count is given only to a reader that no rule narrows.
		rig.certifies = true
		rig.linkPods()
		synctest.Wait()
		reader := rig.hostReader(host)
		target := rig.podTarget("busy")

		environment := rig.sink.named("busy")
		on := graphhistory.Ref{Environment: environment, Type: "pods", Scope: "", Name: target.Reference.Address.ID}
		var child graphhistory.Upsert
		child.Name, child.Incarnation = "child", "uid-child"
		child.Edges = []graphhistory.Edge{
			{Relationship: "owns", Sense: graphhistory.SenseInverse, Label: "owns", Target: on, Origin: "test", Attributes: nil},
			{Relationship: "uses", Sense: graphhistory.SenseForward, Label: "uses", Target: on, Origin: "test", Attributes: nil},
		}
		child.EdgeOrigins = []string{"test"}
		rig.history.Advance(time.Minute)
		require.NoError(t, rig.history.Update(graphhistory.Population{Environment: environment, Type: "pods", Scope: ""}, []graphhistory.Upsert{child}, nil))
		require.True(t, rig.history.Drain(time.Minute))
		synctest.Wait()

		// The count is read through the hub's own boundary, as the host wires it: it alone proves that no rule narrows the reader.
		counter := NewGraphDependents(rig.queries.boundary, rig.hub, NewGraphReadPool(rig.queries.GraphHistoryAdmission))
		counts := counter.CountDependents(reader.ctx, target.PluginID, target.Route, *target.Reference)

		require.NotNil(t, counts.Total, "%+v", counts)
		assert.Equal(t, access.DependentNumber{N: 1, AtLeast: true}, *counts.Total)
		assert.Equal(t, []access.DependentCount{{Type: "pods", DependentNumber: access.DependentNumber{N: 1, AtLeast: true}}}, counts.ByType)
		assert.True(t, counts.Consistent())
	})
}
