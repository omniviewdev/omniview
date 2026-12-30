package consent

import (
	"cmp"
	"slices"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/access"
)

// Connections is what the host's own records say of the connections that a question names: how each is drawn, and what a person said it is.
type Connections struct {
	// Tile answers the tile of a connection, and nil for one that the host does not list.
	Tile func(connection access.ConnectionRef) *access.ConnectionTile
	// Environment answers the word of its environment, and nil where nobody said one.
	Environment func(connection access.ConnectionRef) *access.ConnectionEnvironment
}

func (c Connections) of(connection access.ConnectionRef) (*access.ConnectionTile, *access.ConnectionEnvironment) {
	var tile *access.ConnectionTile
	var environment *access.ConnectionEnvironment
	if connection.Plugin == "" || connection.Connection == "" {
		return tile, environment
	}
	if c.Tile != nil {
		tile = c.Tile(connection)
	}
	if c.Environment != nil {
		environment = c.Environment(connection)
	}
	return tile, environment
}

// commandStage is a question about a command, which says whose connection it is or that nobody knows.
const commandStage = "command"

// connectionOf is the connection that a question is about. A question that says whose connection it is, or one of an agent, is taken at
// that: the plugin that acts may have a connection of its own with the same id.
func connectionOf(question *access.Confirmation) access.ConnectionRef {
	if question.Connection.Plugin != "" || question.Connection.Connection != "" || question.Stage == commandStage || question.MCPName != "" {
		return question.Connection
	}
	owner := cmp.Or(question.PluginID, question.Target.Provider)
	if question.Borrowed != nil {
		owner = question.Borrowed.OwnerID
	}
	return access.ConnectionRef{Plugin: owner, Connection: cmp.Or(question.ConnectionID, question.Target.Connection)}
}

// said is a question with what the host says now of every connection that it names, and with nothing that anybody else says of one.
func (c Connections) said(question access.Confirmation) access.Confirmation {
	question.ConnectionTile, question.ConnectionEnvironment = c.of(connectionOf(&question))
	question.Facts = slices.Clone(question.Facts)
	for i, fact := range question.Facts {
		values := slices.Clone(fact.Values)
		for j := range values {
			values[j].Tile, values[j].Environment = c.of(values[j].Connection)
		}
		question.Facts[i].Values = values
	}
	question.Operations = c.operations(question.Operations)
	return question
}

func (c Connections) operations(operations []access.EndedOperation) []access.EndedOperation {
	operations = slices.Clone(operations)
	for i := range operations {
		operations[i].Tile, operations[i].Environment = c.of(operations[i].Connection)
	}
	return operations
}

// systemWords is what the system's dialog says under the title of a question about an end: what ends, whose environment it reaches, and what else goes.
func systemWords(request *access.Confirmation) string {
	var lines []string
	say := func(name string, environment *access.ConnectionEnvironment) {
		if said := environment.Said(); said != "" {
			if name != "" {
				said = name + ": " + said
			}
			if !slices.Contains(lines, said) {
				lines = append(lines, said)
			}
		}
	}
	say(request.ConnectionName, request.ConnectionEnvironment)
	if len(lines) == 0 && request.ConnectionName != "" {
		lines = append(lines, request.ConnectionName) // The title does not name what ends.
	}
	for i := range request.Operations {
		say(request.Operations[i].Where, request.Operations[i].Environment)
	}
	if discards := request.Discards; len(discards) != 0 {
		lines = append(lines, "Unsaved changes in: "+strings.Join(discards, ", "))
	}
	if ends := request.AlsoEnds; ends != "" {
		also := "Ends: "
		if len(request.Operations)+len(request.Discards) != 0 {
			also = "Also ends: "
		}
		lines = append(lines, also+ends)
	}
	return strings.Join(lines, "\n")
}
