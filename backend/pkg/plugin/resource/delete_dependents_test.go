package resource

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

type dependentCounterFunc func(context.Context, string, resourcev2.AccessRoute, resourcev2.ResourceReference) access.DependentCounts

func (f dependentCounterFunc) CountDependents(ctx context.Context, plugin string, route resourcev2.AccessRoute, reference resourcev2.ResourceReference) access.DependentCounts {
	return f(ctx, plugin, route, reference)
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
