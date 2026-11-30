package resource

import (
	"context"
	"errors"
)

const connectionNamesStoreName = "connection-names-v1"

// RenameConnection is not built yet: the tests of the display names are red until it is.
func (c *controller) RenameConnection(context.Context, string, string, string) error {
	return errors.New("not implemented")
}
