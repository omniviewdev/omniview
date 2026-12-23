//go:build ui_next

package categories

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/plugin-sdk/settings"
)

// The next shell's Agent access page is drawn by a view of the host alone: the category declares the page and no setting.
func TestAgentAccessIsAPageOfTheNextShell(t *testing.T) {
	definitions := Definitions(false)
	at := slices.IndexFunc(definitions, func(category settings.Category) bool { return category.ID == "agentAccess" })
	require.GreaterOrEqual(t, at, 0)
	require.Equal(t, "host:agent-access", definitions[at].Page)
	require.True(t, definitions[at].PageOnly)
	require.Empty(t, definitions[at].Settings)
}
