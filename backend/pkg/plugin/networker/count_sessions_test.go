package networker

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSessionsAreCountedByTheirConnection(t *testing.T) {
	c := &controller{sessionIndex: map[string]sessionIndex{
		"one":              {pluginID: "p", connectionID: "c"},
		"two":              {pluginID: "p", connectionID: "c"},
		"other connection": {pluginID: "p", connectionID: "d"},
		"other plugin":     {pluginID: "q", connectionID: "c"},
	}}
	require.Equal(t, 2, c.CountSessions("p", "c"))
	require.Equal(t, 4, c.CountSessions("", ""), "all that run")
}
