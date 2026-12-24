//go:build devcontrol

package host

import (
	"context"
	"errors"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/internal/devcontract"
	"github.com/omniviewdev/omniview/internal/devcontrol"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

type connectionAdapter struct{ controller ConnectionController }

func (a connectionAdapter) List(plugin string) []devcontrol.ConnectionInfo {
	connections := a.controller.BorrowableConnections(plugin)
	result := make([]devcontrol.ConnectionInfo, len(connections))
	for i, connection := range connections {
		result[i] = devcontrol.ConnectionInfo{ID: connection.ID, Started: connection.Started}
	}
	return result
}

func (a connectionAdapter) Start(ctx context.Context, p devcontrol.ConnectionParams) (devcontrol.ConnectionResult, error) {
	return a.run(ctx, p, a.controller.StartConnection)
}

func (a connectionAdapter) Check(ctx context.Context, p devcontrol.ConnectionParams) (devcontrol.ConnectionResult, error) {
	return a.run(ctx, p, a.controller.CheckConnection)
}

func (a connectionAdapter) run(ctx context.Context, p devcontrol.ConnectionParams, action func(context.Context, string, string) (types.ConnectionStatus, error)) (devcontrol.ConnectionResult, error) {
	ctx = invocation.HostContext(ctx)
	// Reject unknown targets against the local cache before invoking a provider
	// or resolving credential bindings. The controller owns lifecycle admission.
	if _, err := a.controller.GetConnection(ctx, p.PluginID, p.ConnectionID); err != nil {
		return devcontrol.ConnectionResult{}, connectionFailure(err, "")
	}
	status, err := action(ctx, p.PluginID, p.ConnectionID)
	if err == nil {
		switch status.Status {
		case types.ConnectionStatusConnected, types.ConnectionStatusPending, types.ConnectionStatusDisconnected, types.ConnectionStatusUnknown:
			return devcontrol.ConnectionResult{ID: p.ConnectionID, Status: string(status.Status)}, nil
		}
	}
	return devcontrol.ConnectionResult{}, connectionFailure(err, status.Status)
}

// Discard provider text before operation retention, including unsafe diagnostics.
func connectionFailure(err error, status types.ConnectionStatusCode) error {
	if err != nil {
		var app *apperror.AppError
		switch {
		case errors.Is(err, context.DeadlineExceeded):
			status = types.ConnectionStatusTimeout
		case errors.Is(err, context.Canceled):
			return context.Canceled
		case errors.As(err, &app):
			switch app.Type {
			case apperror.TypeCancelled:
				return context.Canceled
			case apperror.TypeResourceUnauthorized, apperror.TypeResourceForbidden:
				status = types.ConnectionStatusUnauthorized
			case apperror.TypeResourceTimeout:
				status = types.ConnectionStatusTimeout
			case apperror.TypeConnectionNotFound, apperror.TypeResourceNotFound, apperror.TypePluginNotFound, apperror.TypePluginNotLoaded:
				status = types.ConnectionStatusNotFound
			}
		}
	}
	switch status {
	case types.ConnectionStatusUnauthorized, types.ConnectionStatusForbidden:
		return devcontract.Fail(6, "unauthorized", "connection access denied")
	case types.ConnectionStatusTimeout:
		return devcontract.Fail(7, "timeout", "connection operation timed out")
	case types.ConnectionStatusNotFound:
		return devcontract.Fail(3, "not_found", "connection not found")
	default:
		return devcontract.Fail(5, "dependency_failed", "connection operation failed")
	}
}
