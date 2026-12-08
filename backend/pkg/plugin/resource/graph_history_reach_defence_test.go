package resource

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

// The allow list is the permission of a read, and the host hands it on to a history that it does not build. It does not rest on the
// history to have kept to it: every part of an answer that names a resource or a population is held to the list, and an answer
// that goes outside it is the fault of the history, never shown to the person.

func TestGraphHistoryRefusesWhatTheHistoryReturnsOutsideWhatTheCallerMayRead(t *testing.T) {
	outside := graphhistory.Ref{Environment: historyEnvironment, Type: "secrets", Scope: "namespace=default", Name: "key"}
	elsewhere := graphhistory.Ref{Environment: "environment-2", Type: "pods", Scope: "namespace=default", Name: "web-0"}
	outsidePopulation := graphhistory.Population{Environment: historyEnvironment, Type: "secrets", Scope: ""}
	unobserved := func(population graphhistory.Population) graphhistory.Coverage {
		return graphhistory.Coverage{Partial: true, Unobserved: []graphhistory.Population{population}, UnobservedTotal: 1}
	}
	root := graphhistory.Node{Ref: historyRef("web-0"), State: graphhistory.NodeLive}
	hood := func(nodes []graphhistory.Node, links ...graphhistory.Link) func(*historyBackend) {
		return func(b *historyBackend) {
			b.neighbourhood = func(graphhistory.NeighbourhoodQuery) (graphhistory.NeighbourhoodResult, error) {
				return graphhistory.NeighbourhoodResult{Nodes: nodes, Links: links}, nil
			}
		}
	}
	changes := func(nodes []graphhistory.NodeChange, links ...graphhistory.LinkChange) func(*historyBackend) {
		return func(b *historyBackend) {
			b.changes = func(graphhistory.ChangesQuery) (graphhistory.ChangesResult, error) {
				return graphhistory.ChangesResult{Nodes: nodes, Links: links}, nil
			}
		}
	}
	statement := func(change func(*testing.T, map[string]any)) func(*historyBackend) {
		return func(b *historyBackend) {
			b.statement = func(graphhistory.StatementQuery) (graphhistory.StatementResult, error) {
				return statementAnswer(t, change), nil
			}
		}
	}
	link := func(source, target graphhistory.Ref) graphhistory.Link {
		return graphhistory.Link{Source: source, Target: target, Relationship: "owns", Label: "owns", From: "1700000000000002"}
	}
	ctx := context.Background()
	reads := map[string]func(*GraphHistoryService) error{
		"find": func(s *GraphHistoryService) error {
			_, err := s.Find(ctx, GraphHistoryFindRequest{Target: historyConnection(), Type: "pods"})
			return err
		},
		"history": func(s *GraphHistoryService) error {
			_, err := s.History(ctx, GraphHistoryRequest{Target: historyTarget("web-0")})
			return err
		},
		"neighbourhood": func(s *GraphHistoryService) error {
			_, err := s.Neighbourhood(ctx, GraphHistoryNeighbourhoodRequest{Target: historyTarget("web-0"), Up: 1})
			return err
		},
		"changes": func(s *GraphHistoryService) error {
			_, err := s.Changes(ctx, GraphHistoryChangesRequest{Target: historyTarget("web-0"), Up: 1})
			return err
		},
		"coverage": func(s *GraphHistoryService) error {
			_, err := s.Coverage(ctx, GraphHistoryCoverageRequest{Target: historyConnection()})
			return err
		},
		"statement": func(s *GraphHistoryService) error {
			_, err := s.Statement(ctx, GraphHistoryStatementRequest{Target: historyConnection(), Text: "MATCH (n) RETURN n"})
			return err
		},
		"catalog": func(s *GraphHistoryService) error {
			_, err := s.Catalog(ctx, GraphHistoryCatalogRequest{Target: historyConnection()})
			return err
		},
	}
	cases := []struct {
		name   string
		read   string
		answer func(*historyBackend)
		within bool
	}{
		{"a find whose coverage says a population outside the list was not observed", "find", func(b *historyBackend) {
			b.find = func(graphhistory.FindQuery) (graphhistory.FindResult, error) {
				return graphhistory.FindResult{Coverage: unobserved(outsidePopulation)}, nil
			}
		}, false},
		{"a history whose coverage says a population outside the list was not observed", "history", func(b *historyBackend) {
			b.history = func(graphhistory.HistoryQuery) (graphhistory.HistoryResult, error) {
				return graphhistory.HistoryResult{Coverage: unobserved(outsidePopulation)}, nil
			}
		}, false},
		{"a history whose coverage says the population it may read was not observed", "history", func(b *historyBackend) {
			b.history = func(graphhistory.HistoryQuery) (graphhistory.HistoryResult, error) {
				return graphhistory.HistoryResult{Coverage: unobserved(graphhistory.Population{Environment: historyEnvironment, Type: "replicasets", Scope: ""})}, nil
			}
		}, true},
		{"a neighbourhood with a node outside the list", "neighbourhood", hood([]graphhistory.Node{root, {Ref: outside, Depth: 1, State: graphhistory.NodeLive}}), false},
		{"a neighbourhood with a node of another environment", "neighbourhood", hood([]graphhistory.Node{root, {Ref: elsewhere, Depth: 1, State: graphhistory.NodeLive}}), false},
		{"a neighbourhood with a link whose far end is outside the list", "neighbourhood", hood([]graphhistory.Node{root}, link(root.Ref, outside)), false},
		{"a neighbourhood with a link whose source is outside the list", "neighbourhood", hood([]graphhistory.Node{root}, link(outside, root.Ref)), false},
		{"a neighbourhood of the resource alone", "neighbourhood", hood([]graphhistory.Node{root}), true},
		{"changes with a node outside the list", "changes", changes([]graphhistory.NodeChange{{Kind: graphhistory.ChangeAdded, At: "1700000000000002", Ref: outside}}), false},
		{"changes with a link whose end is outside the list", "changes", changes(nil, graphhistory.LinkChange{Kind: graphhistory.ChangeAdded, At: "1700000000000002", Link: link(root.Ref, outside)}), false},
		{"changes of the resource alone", "changes", changes([]graphhistory.NodeChange{{Kind: graphhistory.ChangeAdded, At: "1700000000000002", Ref: root.Ref}}), true},
		{"a coverage that discovers a population outside the list", "coverage", func(b *historyBackend) {
			b.coverage = func(graphhistory.CoverageQuery) (graphhistory.CoverageResult, error) {
				return graphhistory.CoverageResult{Populations: []graphhistory.PopulationCoverage{{Population: outsidePopulation, FirstObserved: "1700000000000001"}}}, nil
			}
		}, false},
		{"a coverage that discovers a population of another environment", "coverage", func(b *historyBackend) {
			b.coverage = func(graphhistory.CoverageQuery) (graphhistory.CoverageResult, error) {
				population := graphhistory.Population{Environment: "environment-2", Type: "pods", Scope: ""}
				return graphhistory.CoverageResult{Populations: []graphhistory.PopulationCoverage{{Population: population, FirstObserved: "1700000000000001"}}}, nil
			}
		}, false},
		{"a coverage that discovers a population of the list", "coverage", func(b *historyBackend) {
			b.coverage = func(graphhistory.CoverageQuery) (graphhistory.CoverageResult, error) {
				population := graphhistory.Population{Environment: historyEnvironment, Type: "pods", Scope: "namespace=default"}
				return graphhistory.CoverageResult{Populations: []graphhistory.PopulationCoverage{{Population: population, FirstObserved: "1700000000000001"}}}, nil
			}
		}, true},
		{"a statement whose graph holds a node outside the list", "statement", statement(func(t *testing.T, d map[string]any) {
			statementNodeAt(t, d, 0)["ref"] = map[string]any{"env": string(historyEnvironment), "kind": "secrets", "scope": "namespace=default", "name": "key"}
		}), false},
		{"a statement whose graph holds a node that names no resource", "statement", statement(func(t *testing.T, d map[string]any) {
			delete(statementNodeAt(t, d, 0), "ref")
		}), false},
		{"a statement whose relationship ends outside the list", "statement", statement(func(t *testing.T, d map[string]any) {
			statementEdgeAt(t, d, 0)["dst_ref"] = map[string]any{"env": string(historyEnvironment), "kind": "nodes", "scope": "", "name": "node-1"}
		}), false},
		{"a statement that says a population outside the list was not observed", "statement", statement(func(t *testing.T, d map[string]any) {
			statementObject(t, d["meta"])["unobserved"] = []any{map[string]any{"env": string(historyEnvironment), "kind": "secrets", "scope": "", "name": ""}}
		}), false},
		{"a statement that says a population of the list was not observed", "statement", statement(func(t *testing.T, d map[string]any) {
			statementObject(t, d["meta"])["unobserved"] = []any{map[string]any{"env": string(historyEnvironment), "kind": "replicasets", "scope": "", "name": ""}}
		}), true},
		{"a catalog that counts a type outside the list", "catalog", func(b *historyBackend) {
			b.catalog = func(graphhistory.CatalogQuery) (graphhistory.CatalogResult, error) {
				return graphhistory.CatalogResult{Types: []graphhistory.CatalogEntry{{Name: "pods", Count: 2}, {Name: "secrets", Count: 3}}}, nil
			}
		}, false},
		{"a catalog whose coverage names a population outside the list", "catalog", func(b *historyBackend) {
			b.catalog = func(graphhistory.CatalogQuery) (graphhistory.CatalogResult, error) {
				return graphhistory.CatalogResult{Types: []graphhistory.CatalogEntry{{Name: "pods", Count: 2}}, Coverage: unobserved(outsidePopulation)}, nil
			}
		}, false},
		{"a catalog of the types of the list", "catalog", func(b *historyBackend) {
			b.catalog = func(graphhistory.CatalogQuery) (graphhistory.CatalogResult, error) {
				return graphhistory.CatalogResult{Types: []graphhistory.CatalogEntry{{Name: "pods", Count: 2}, {Name: "replicasets", Count: 1}}}, nil
			}
		}, true},
	}

	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			fixture := newHistoryFixture(t, fixtureOptions{located: []string{"web-0"}})
			test.answer(fixture.backend)

			err := reads[test.read](fixture.service)

			if test.within {
				require.NoError(t, err, "an answer inside the list is shown, so that the refusals below are of the list and of nothing else")
				return
			}
			assert.Equal(t, "INTERNAL", codeOf(t, err), "an answer outside the list is a fault of the history, and nothing of it is shown")
		})
	}
}
