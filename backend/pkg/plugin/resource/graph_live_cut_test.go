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
					graph.replace(graphhistory.Ref{Type: kind.Type, Name: fmt.Sprintf("m-%02d", i)}, []graphhistory.Edge{{Target: root, Relationship: "uses", Sense: sense}})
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
			assert.Len(t, walked.edges, len(walked.refs)-1)
			assert.Equal(t, total > c.MaxNodes, walked.causes&liveCutNodes != 0)
		})
	}
}
