package consent

import (
	"reflect"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

func TestAQuestionHasTheTilesOfTheHostAndNoOthers(t *testing.T) {
	forged := &access.ConnectionTile{Letters: "FAKE"}
	asked := []access.ConnectionRef{}
	production := true
	tiles := Connections{Environment: func(connection access.ConnectionRef) *access.ConnectionEnvironment {
		return &access.ConnectionEnvironment{Word: connection.Plugin + "/" + connection.Connection, Production: &production}
	}, Tile: func(connection access.ConnectionRef) *access.ConnectionTile {
		asked = append(asked, connection)
		if connection.Connection == "gone" {
			return nil
		}
		return &access.ConnectionTile{Letters: connection.Plugin + "/" + connection.Connection}
	}}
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
		require.Equal(t, tc.want, letters(tiles.said(tc.question).ConnectionTile), name)
	}

	question := access.Confirmation{
		Facts:      []access.Fact{{Label: "For", Values: []access.FactValue{{Text: "c", Connection: ref("c")}, {Text: "a host", Tile: forged}}}},
		Operations: []access.EndedOperation{{Title: "Drain", Where: "c", Connection: ref("c")}, {Title: "Copy", Tile: forged}},
	}
	drawn := tiles.said(question)
	require.Equal(t, "p/c", letters(drawn.Facts[0].Values[0].Tile))
	require.Nil(t, drawn.Facts[0].Values[1].Tile)
	require.Equal(t, "p/c", letters(drawn.Operations[0].Tile))
	require.Nil(t, drawn.Operations[1].Tile)
	require.Nil(t, question.Facts[0].Values[0].Tile, "the question of the caller is not changed")
	require.Nil(t, Connections{}.said(access.Confirmation{PluginID: "p", ConnectionID: "c", ConnectionTile: forged}).ConnectionTile)
	require.NotEmpty(t, asked)
}

// Whatever a question names as a connection says its environment: a new place for one that nobody filled in is found here.
func TestEveryConnectionOfAQuestionSaysItsEnvironment(t *testing.T) {
	question := access.Confirmation{}
	refs := 0
	var fill func(value reflect.Value)
	fill = func(value reflect.Value) {
		switch value.Kind() { //nolint:exhaustive // Nothing else holds a connection.
		case reflect.Struct:
			if value.Type() == reflect.TypeFor[access.ConnectionRef]() {
				value.Set(reflect.ValueOf(access.ConnectionRef{Plugin: "p", Connection: "c"}))
				refs++
				return
			}
			for i := range value.NumField() {
				if value.Type().Field(i).IsExported() {
					fill(value.Field(i))
				}
			}
		case reflect.Slice:
			if value.Type().Elem().Kind() == reflect.Struct {
				value.Set(reflect.MakeSlice(value.Type(), 1, 1))
				fill(value.Index(0))
			}
		case reflect.Pointer:
			if value.Type().Elem().Kind() == reflect.Struct {
				value.Set(reflect.New(value.Type().Elem()))
				fill(value.Elem())
			}
		default:
		}
	}
	fill(reflect.ValueOf(&question).Elem())
	require.Equal(t, 3, refs, "its own, that of a fact and that of an operation")
	said := Connections{Environment: func(access.ConnectionRef) *access.ConnectionEnvironment {
		return &access.ConnectionEnvironment{Word: "Production"}
	}}.said(question)
	require.Equal(t, "Production", said.ConnectionEnvironment.Word)
	require.Equal(t, "Production", said.Facts[0].Values[0].Environment.Word)
	require.Equal(t, "Production", said.Operations[0].Environment.Word)
	require.Nil(t, Connections{}.said(access.Confirmation{PluginID: "p", ConnectionID: "c", ConnectionEnvironment: &access.ConnectionEnvironment{Word: "FAKE"}}).ConnectionEnvironment)
}

func TestTheSystemsDialogSaysEveryEnvironmentThatMayBeProduction(t *testing.T) {
	yes, no := true, false
	environment := func(word string, production *bool, doubt string) *access.ConnectionEnvironment {
		return &access.ConnectionEnvironment{Word: word, Production: production, Doubt: doubt}
	}
	for want, said := range map[string]*access.ConnectionEnvironment{
		"Production":                            environment("Production", &yes, ""),
		"Production? May be another system now": environment("Production", &yes, "replaced"),
		"Staging? May be another system now":    environment("Staging", &no, "unconfirmed"),
		"Production? Cannot be read now":        environment("Production", &yes, "unread"),
		"Not known here":                        environment("Not known here", nil, "unread"),
		"Live":                                  environment("Live", nil, ""),
	} {
		require.Equal(t, want, systemWords(&access.Confirmation{ConnectionEnvironment: said}))
	}
	require.Empty(t, systemWords(&access.Confirmation{ConnectionEnvironment: environment("Staging", &no, "")}))
	cut := environment("cluster…", nil, "unread")
	cut.Whole = "cluster-production"
	require.Equal(t, "cluster-production? Cannot be read now", systemWords(&access.Confirmation{ConnectionEnvironment: cut}))
	require.Equal(t, "Production\norders: Production\nUnsaved changes in: web\nAlso ends: 1 terminal", systemWords(&access.Confirmation{
		ConnectionEnvironment: environment("Production", &yes, ""),
		Operations: []access.EndedOperation{
			{Where: "orders", Environment: environment("Production", &yes, "")}, {Where: "orders", Environment: environment("Production", &yes, "")},
			{Where: "lab", Environment: environment("Staging", &no, "")}, {Where: "none"},
		},
		Discards: []string{"web"}, AlsoEnds: "1 terminal",
	}))
	require.Equal(t, "orders", systemWords(&access.Confirmation{
		ConnectionName: "orders", ConnectionEnvironment: environment("Staging", &no, ""), Operations: []access.EndedOperation{{Where: "orders"}},
	}), "what ends is named without a word too: the title does not say it")
	require.Equal(t, "orders: Production", systemWords(&access.Confirmation{
		ConnectionName: "orders", ConnectionEnvironment: environment("Production", &yes, ""),
		Operations: []access.EndedOperation{{Where: "orders", Environment: environment("Production", &yes, "")}},
	}))
}
