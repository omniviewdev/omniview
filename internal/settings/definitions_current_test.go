//go:build !ui_next

package categories

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCurrentFlavourDeclaresNoExtensionsCategory(t *testing.T) {
	for _, isDev := range []bool{false, true} {
		for _, category := range Definitions(isDev) {
			require.NotEqual(t, Extensions.ID, category.ID)
			require.NotEqual(t, ResourceVisuals.ID, category.ID, "the current shell does not draw resource visuals")
			require.NotEqual(t, GraphHistory.ID, category.ID, "the current shell does not draw graph history")
		}
	}
}
