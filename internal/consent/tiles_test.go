package consent

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

func TestAQuestionHasTheTilesOfTheHostAndNoOthers(t *testing.T) {
	forged := &access.ConnectionTile{Letters: "FAKE"}
	asked := []access.ConnectionRef{}
	tiles := Tiles(func(connection access.ConnectionRef) *access.ConnectionTile {
		asked = append(asked, connection)
		if connection.Connection == "gone" {
			return nil
		}
		return &access.ConnectionTile{Letters: connection.Plugin + "/" + connection.Connection}
	})
	letters := func(tile *access.ConnectionTile) string {
		if tile == nil {
			return ""
		}
		return tile.Letters
	}
	ref := func(connection string) access.ConnectionRef {
		return access.ConnectionRef{Plugin: "p", Connection: connection}
	}
	for name, tc := range map[string]struct {
		question access.Confirmation
		want     string
	}{
		"its own":                     {access.Confirmation{PluginID: "p", ConnectionID: "c"}, "p/c"},
		"an agent's":                  {access.Confirmation{Target: invocation.Target{Provider: "p", Connection: "c"}}, "p/c"},
		"a borrowed one":              {access.Confirmation{PluginID: "p", ConnectionID: "c", Borrowed: &access.Borrowed{OwnerID: "o"}}, "o/c"},
		"a command's, which is known": {access.Confirmation{Stage: "command", PluginID: "p", ConnectionID: "c", Connection: access.ConnectionRef{Plugin: "o", Connection: "c"}}, "o/c"},
		"a command's, which is not":   {access.Confirmation{Stage: "command", PluginID: "p", ConnectionID: "c"}, ""},
		"one that is not listed":      {access.Confirmation{PluginID: "p", ConnectionID: "gone"}, ""},
		"an agent's, on a connection of another plugin": {access.Confirmation{MCPName: "flux_suspend", PluginID: "flux", ConnectionID: "c", Connection: access.ConnectionRef{Plugin: "o", Connection: "c"}}, "o/c"},
		"an agent's, of nobody knows which":             {access.Confirmation{MCPName: "flux_suspend", PluginID: "flux", ConnectionID: "c"}, ""},
		"none":                                          {access.Confirmation{PluginID: "p"}, ""},
	} {
		tc.question.ConnectionTile = forged
		require.Equal(t, tc.want, letters(tiles.tiled(tc.question).ConnectionTile), name)
	}

	question := access.Confirmation{
		Facts:      []access.Fact{{Label: "For", Values: []access.FactValue{{Text: "c", Connection: ref("c")}, {Text: "a host", Tile: forged}}}},
		Operations: []access.EndedOperation{{Title: "Drain", Where: "c", Connection: ref("c")}, {Title: "Copy", Tile: forged}},
	}
	drawn := tiles.tiled(question)
	require.Equal(t, "p/c", letters(drawn.Facts[0].Values[0].Tile))
	require.Nil(t, drawn.Facts[0].Values[1].Tile)
	require.Equal(t, "p/c", letters(drawn.Operations[0].Tile))
	require.Nil(t, drawn.Operations[1].Tile)
	require.Nil(t, question.Facts[0].Values[0].Tile, "the question of the caller is not changed")
	require.Nil(t, Tiles(nil).tiled(access.Confirmation{PluginID: "p", ConnectionID: "c", ConnectionTile: forged}).ConnectionTile)
	require.NotEmpty(t, asked)
}
