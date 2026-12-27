package resource

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory/graphhistorytest"
)

// A live walk cuts as every history does: the cases are those of the contract of the history.
func TestGraphLiveCutSharesItsRoomBetweenTheKinds(t *testing.T) {
	for _, c := range graphhistorytest.CutCases() {
		t.Run(c.Name, func(t *testing.T) {
			root := graphhistory.Ref{Type: "widgets", Name: "w-0"}
			graph, total, want := cutCaseGraph(root, c.Kinds)

			walked := graph.walk(root, 1, 1, nil, c.MaxNodes, func(graphhistory.Ref) bool { return true })

			got := make(map[string]int)
			for _, ref := range walked.refs {
				got[ref.Type]++
			}
			assert.Equal(t, want, got)
			tied := map[graphhistory.Ref]bool{}
			for _, edge := range walked.edges {
				tied[edge.holder], tied[edge.target] = true, true
			}
			assert.Len(t, tied, len(walked.refs), "no resource without a line")
			assert.Equal(t, total > c.MaxNodes, walked.causes&liveCutNodes != 0)
		})
	}
}

// cutCaseGraph is the graph of a case, with how many resources it holds and how many of each type an answer keeps.
func cutCaseGraph(root graphhistory.Ref, kinds []graphhistorytest.CutKind) (liveGraph, int, map[string]int) {
	graph, total, want := newLiveGraph(), 1, map[string]int{root.Type: 1}
	for _, kind := range kinds {
		sense := graphhistory.SenseForward
		if kind.Down {
			sense = graphhistory.SenseInverse
		}
		edges := make([]graphhistory.Edge, max(1, kind.Edges))
		for i := range edges {
			edges[i] = graphhistory.Edge{Target: root, Relationship: fmt.Sprintf("uses-%d", i), Sense: sense}
		}
		for i := range kind.Have {
			graph.replace(graphhistory.Ref{Type: kind.Type, Name: fmt.Sprintf("m-%03d", i)}, edges)
		}
		total += kind.Have
		if kind.Kept > 0 {
			want[kind.Type] = kind.Kept
		}
	}
	return graph, total, want
}
