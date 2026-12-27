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
			graph := newLiveGraph()
			root := graphhistory.Ref{Type: "widgets", Name: "w-0"}
			total, want := 1, map[string]int{"widgets": 1}
			for _, kind := range c.Kinds {
				sense := graphhistory.SenseForward
				if kind.Down {
					sense = graphhistory.SenseInverse
				}
				for i := range kind.Have {
					edges := make([]graphhistory.Edge, max(1, kind.Edges))
					for extra := range edges {
						edges[extra] = graphhistory.Edge{Target: root, Relationship: fmt.Sprintf("uses-%d", extra), Sense: sense}
					}
					graph.replace(graphhistory.Ref{Type: kind.Type, Name: fmt.Sprintf("m-%03d", i)}, edges)
				}
				total += kind.Have
				if kind.Kept > 0 {
					want[kind.Type] = kind.Kept
				}
			}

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
