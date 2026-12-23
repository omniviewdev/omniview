package checks_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
)

// A position is a place in the order, not a finding that must still be there.
func TestFindingsAfterAPositionAreTheOnesThatComeLater(t *testing.T) {
	inBubble(t, checks.Options{}, func(t *testing.T, r *rig) {
		r.load(t, widgetCheck())
		r.observe(t, connA())
		r.observe(t, connB())
		r.inputs.Put(connA(), widgetType, objects("w", 4, failAll)...)
		r.inputs.Put(connB(), widgetType, objects("w", 4, failAll)...)
		r.settle()

		all := r.engine.Findings(checks.Query{})
		require.Equal(t, 8, all.Len())
		for i := range all.Len() {
			position := checks.PositionOf(all.At(i))
			rest := r.engine.Findings(checks.Query{After: &position})
			require.Equal(t, all.Len()-i-1, rest.Len(), "after %d", i)
			for j := range rest.Len() {
				assert.Same(t, all.At(i+1+j), rest.At(j))
			}
		}

		position := checks.PositionOf(all.At(3))
		r.inputs.Remove(connA(), widgetType, all.At(3).Key)
		r.inputs.Remove(connB(), widgetType, all.At(3).Key)
		r.settle()
		assert.Equal(t, 4, r.engine.Findings(checks.Query{After: &position}).Len())
	})
}

func TestTheLoadedChecksAreListed(t *testing.T) {
	inBubble(t, checks.Options{}, func(t *testing.T, r *rig) {
		r.load(t, widgetCheck(), gadgetCheck())

		loaded := r.engine.Checks()

		require.Len(t, loaded, 2)
		assert.Equal(t, []string{gadgetCheck().ID, widgetCheck().ID}, []string{loaded[0].Data.ID, loaded[1].Data.ID})
		assert.Equal(t, demo, loaded[0].Owner)
		assert.Equal(t, 1, loaded[0].Major)
	})
}
