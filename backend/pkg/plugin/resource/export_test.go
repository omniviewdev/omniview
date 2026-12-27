package resource

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

// HeldFixture is a real controller with one plugin, "p1", of one connection, "p1-native", that says whether it is
// connected, for the tests of what stands on the controller from outside the package.
func HeldFixture(t *testing.T) *ServiceWrapper {
	t.Helper()
	ctrl, _ := newTestControllerWithEmitter(t)
	connected := &atomic.Bool{}
	base := lockScopeProvider("p1-native")
	start, stop := base.StartConnectionFunc, base.StopConnectionFunc
	base.StartConnectionFunc = func(ctx context.Context, id string) (types.ConnectionStatus, error) {
		connected.Store(true)
		return start(ctx, id)
	}
	base.StopConnectionFunc = func(ctx context.Context, id string) (types.Connection, error) {
		connected.Store(false)
		return stop(ctx, id)
	}
	registerMockPlugin(ctrl, "p1", &readinessTestProvider{mockProvider: base, statusFunc: func(context.Context, string) (types.ConnectionStatus, error) {
		status := types.ConnectionStatusDisconnected
		if connected.Load() {
			status = types.ConnectionStatusConnected
		}
		return types.ConnectionStatus{Status: status}, nil
	}})
	_, err := ctrl.LoadConnections(testInvocationContext(), "p1")
	require.NoError(t, err)
	return &ServiceWrapper{Ctrl: ctrl, Realm: invocation.NewScope(invocation.KindWindow)}
}
