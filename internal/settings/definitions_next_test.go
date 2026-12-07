//go:build ui_next

package categories

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestNextFlavourDeclaresTheExtensionsCategory(t *testing.T) {
	for _, isDev := range []bool{false, true} {
		var ids []string
		for _, category := range Definitions(isDev) {
			ids = append(ids, category.ID)
		}
		require.Contains(t, ids, Extensions.ID)
		require.Contains(t, ids, ResourceVisuals.ID)
	}
}
