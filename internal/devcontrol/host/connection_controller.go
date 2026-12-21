package host

import (
	"context"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

// ConnectionController is the native resource surface needed by development control.
type ConnectionController interface {
	BorrowableConnections(string) []resource.BorrowableConnection
	GetConnection(context.Context, string, string) (types.Connection, error)
	StartConnection(context.Context, string, string) (types.ConnectionStatus, error)
	CheckConnection(context.Context, string, string) (types.ConnectionStatus, error)
}
