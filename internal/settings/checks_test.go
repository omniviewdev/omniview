package categories

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/plugin-sdk/settings"
)

// Both shells draw it, so that no build reads in the background without a switch.
func TestBackgroundChecksAreOnByDefault(t *testing.T) {
	categories := Definitions(false)
	at := slices.IndexFunc(categories, func(c settings.Category) bool { return c.ID == "checks" })
	require.GreaterOrEqual(t, at, 0, "there is a Checks page")
	background := categories[at].Settings["background"]
	assert.Equal(t, settings.Toggle, background.Type)
	assert.Equal(t, true, background.Default)
	assert.Equal(t, "Run checks in the background", background.Label)
	assert.False(t, background.DevOnly)
}
