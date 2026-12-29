package consent

import (
	"cmp"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/access"
)

// Tiles answers the tile of a connection from the host's own record of it, and nil for one that the host does not list.
type Tiles func(connection access.ConnectionRef) *access.ConnectionTile

func (t Tiles) of(connection access.ConnectionRef) *access.ConnectionTile {
	if t == nil || connection.Plugin == "" || connection.Connection == "" {
		return nil
	}
	return t(connection)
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

// tiled is a question with the tile of every connection that it names, as the host draws it now, and with no other.
func (t Tiles) tiled(question access.Confirmation) access.Confirmation {
	question.ConnectionTile = t.of(connectionOf(&question))
	question.Facts = slices.Clone(question.Facts)
	for i, fact := range question.Facts {
		values := slices.Clone(fact.Values)
		for j := range values {
			values[j].Tile = t.of(values[j].Connection)
		}
		question.Facts[i].Values = values
	}
	question.Operations = t.operations(question.Operations)
	return question
}

func (t Tiles) operations(operations []access.EndedOperation) []access.EndedOperation {
	operations = slices.Clone(operations)
	for i := range operations {
		operations[i].Tile = t.of(operations[i].Connection)
	}
	return operations
}
