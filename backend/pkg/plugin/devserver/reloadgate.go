package devserver

import "context"

type reloadGateKey struct{}

// WithReloadGate gives a rebuild that is asked for with the context a gate between its build and its reload: the gate is called once the build has
// succeeded, its error means that the plugin is not reloaded, and the function it returns follows the reload.
func WithReloadGate(ctx context.Context, gate func() (func(), error)) context.Context {
	return context.WithValue(ctx, reloadGateKey{}, gate)
}

// ReloadGate is the gate of a rebuild asked for with the context; nil means that nothing stands between its build and its reload.
func ReloadGate(ctx context.Context) func() (func(), error) {
	gate, _ := ctx.Value(reloadGateKey{}).(func() (func(), error))
	return gate
}
