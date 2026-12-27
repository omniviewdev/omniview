package exec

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
		"ended":            {pluginID: "p", connectionID: "c", ended: true},
		"local":            {connectionID: "c", local: true},
	}}
	require.Equal(t, 2, c.CountSessions("p", "c"))
	require.Equal(t, 5, c.CountSessions("", ""), "all that run, the local shells included")
}
