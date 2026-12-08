package resource

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// A call about one resource is about a resource the caller may read. The host does not rest on the history to refuse one that it
// may not: an implementation that walked through a root outside the list would have its allowed neighbours, or its versions,
// passed on. And a neighbourhood answers with its root first.

func subjectOf(typ, name, namespace string) GraphHistoryTarget {
	reference := resourcev2.ResourceReference{
		Address:     resourcev2.ResourceAddress{Provider: "kubernetes", Authority: "authority:c1", Type: typ, Scope: []resourcev2.ScopeEntry{{Dimension: "namespace", Value: namespace}}, ID: name},
		Incarnation: nil,
	}
	return GraphHistoryTarget{PluginID: "kubernetes", Route: resourcev2.AccessRoute{Connection: "c1"}, Reference: &reference}
}

func TestGraphHistoryRefusesASubjectOutsideTheListBeforeAskingTheHistoryAnything(t *testing.T) {
	ctx := context.Background()
	for name, test := range map[string]struct {
		target  GraphHistoryTarget
		scope   string
		allowed bool
	}{
		"a resource of a type outside the list":  {subjectOf("secrets", "key", "default"), "", false},
		"a resource of a scope outside the list": {subjectOf("pods", "web-0", "other"), "namespace=default", false},
		"a resource inside the list":             {subjectOf("pods", "web-0", "default"), "namespace=default", true},
	} {
		reads := map[string]func(*GraphHistoryService) error{
			"history": func(s *GraphHistoryService) error {
				_, err := s.History(ctx, GraphHistoryRequest{Target: test.target})
				return err
			},
			"neighbourhood": func(s *GraphHistoryService) error {
				_, err := s.Neighbourhood(ctx, GraphHistoryNeighbourhoodRequest{Target: test.target, Up: 1})
				return err
			},
			"changes": func(s *GraphHistoryService) error {
				_, err := s.Changes(ctx, GraphHistoryChangesRequest{Target: test.target, Up: 1})
				return err
			},
		}
		for read, call := range reads {
			t.Run(name+": "+read, func(t *testing.T) {
				fixture := newHistoryFixture(t, fixtureOptions{located: []string{"web-0"}})
				if test.scope != "" {
					base := fixture.service.reach
					fixture.service.reach = func(ctx context.Context, target GraphHistoryTarget) (graphHistoryReach, error) {
						reach, err := base(ctx, target)
						reach.Allow = []graphhistory.Population{{Environment: historyEnvironment, Type: "pods", Scope: test.scope}}
						return reach, err
					}
				}
				// The history answers anyway, as one that walked through a resource it was not allowed to read would.
				fixture.backend.history = func(graphhistory.HistoryQuery) (graphhistory.HistoryResult, error) {
					return graphhistory.HistoryResult{Versions: []graphhistory.Version{{From: "1700000000000001", Labels: map[string]string{"app": "web"}}}}, nil
				}
				fixture.backend.neighbourhood = func(query graphhistory.NeighbourhoodQuery) (graphhistory.NeighbourhoodResult, error) {
					return graphhistory.NeighbourhoodResult{Nodes: []graphhistory.Node{{Ref: query.Root, State: graphhistory.NodeLive}}}, nil
				}
				fixture.backend.changes = func(graphhistory.ChangesQuery) (graphhistory.ChangesResult, error) {
					return graphhistory.ChangesResult{}, nil
				}

				err := call(fixture.service)

				if test.allowed {
					require.NoError(t, err, "a resource the caller may read is asked of the history")
					assert.Positive(t, fixture.backend.readCount())
					return
				}
				assert.Equal(t, "NOT_FOUND", codeOf(t, err), "a resource the caller may not read does not exist for the call")
				assert.Zero(t, fixture.backend.readCount(), "and the history is not asked")
			})
		}
	}
}

func TestGraphHistoryRefusesANeighbourhoodThatDoesNotAnswerWithItsRootFirst(t *testing.T) {
	ctx := context.Background()
	for name, test := range map[string]struct {
		nodes []graphhistory.Node
		fails bool
	}{
		"another resource first": {[]graphhistory.Node{{Ref: historyRef("web-1"), State: graphhistory.NodeLive}, {Ref: historyRef("web-0"), Depth: 1, State: graphhistory.NodeLive}}, true},
		"the root first":         {[]graphhistory.Node{{Ref: historyRef("web-0"), State: graphhistory.NodeLive}, {Ref: historyRef("web-1"), Depth: 1, State: graphhistory.NodeLive}}, false},
		"no node at all":         {nil, false},
	} {
		t.Run(name, func(t *testing.T) {
			fixture := newHistoryFixture(t, fixtureOptions{located: []string{"web-0", "web-1"}})
			fixture.backend.neighbourhood = func(graphhistory.NeighbourhoodQuery) (graphhistory.NeighbourhoodResult, error) {
				return graphhistory.NeighbourhoodResult{Nodes: test.nodes}, nil
			}

			_, err := fixture.service.Neighbourhood(ctx, GraphHistoryNeighbourhoodRequest{Target: historyTarget("web-0"), Up: 1})

			if test.fails {
				assert.Equal(t, "INTERNAL", codeOf(t, err))
				return
			}
			require.NoError(t, err)
		})
	}
}
