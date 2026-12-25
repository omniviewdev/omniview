package invocation

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"
)

// A window's run of an action has nothing to register: the window's calls are admitted whatever they ask. Every other
// caller, and every other operation of a window, still needs an authorizer that registers.
func TestOnlyAWindowsRunOfAnActionNeedsNoRegistrar(t *testing.T) {
	window := ForWindow(func(string) application.Window { return nil }, "", &realmWindow{id: 1})
	boundary := NewBoundary(nil)
	target := Target{Provider: "guest", Connection: "cluster"}
	register := func(scope *Scope, operation string, grant Delegation) error {
		admitted, err := boundary.Admit(scope.Context(context.Background()), operation, target)
		require.NoError(t, err)
		stop, err := boundary.RegisterDelegation(admitted, grant)
		if err == nil {
			stop()
		}
		return err
	}
	own := Delegation{Consumer: "guest", Owner: "owner", Connection: "cluster"}
	require.NoError(t, register(window, "resource.Action", own))
	require.Error(t, register(window, "resource.Get", own))
	require.Error(t, register(NewScope(KindHost), "resource.Action", own))
	require.Error(t, register(window, "resource.Action", Delegation{Consumer: "guest", Owner: "owner", Connection: "another"}))
	require.Error(t, register(window, "resource.Action", Delegation{Consumer: "stranger", Owner: "owner", Connection: "cluster"}))
}
