package signals

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
)

type noDocuments struct{}

func (noDocuments) Load(string, int) ([]byte, error) { return nil, nil }

func (noDocuments) Save(string, []byte) error { return nil }

// A removal keeps its place in the order only for an addition that is under way: a page that removes what is not there
// leaves nothing behind.
func TestARemovalWithNoAdditionUnderWayKeepsNothing(t *testing.T) {
	saved, err := NewSaved(noDocuments{})
	require.NoError(t, err)

	for i := range 100 {
		removed, removeErr := saved.remove(Binding{
			Subject:  access.Key{Plugin: "alpha", Connection: fmt.Sprintf("c%d", i)},
			Provider: access.Key{Plugin: "beta", Connection: "b1"},
		})
		require.NoError(t, removeErr)
		require.False(t, removed)
	}

	require.Empty(t, saved.removedAt)
}
