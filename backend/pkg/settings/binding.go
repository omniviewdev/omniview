package settings

import (
	"context"
	"sync/atomic"

	pkgsettings "github.com/omniviewdev/plugin-sdk/settings"
)

// Binding exposes only authorized settings operations to the desktop transport.
type Binding struct {
	Service *Service
	// Before, when set, is run ahead of a commit of the host's own settings, with the caller's context. An error commits
	// nothing: what a page may not change without the person is asked here.
	Before func(ctx context.Context, values map[string]any) error
	// ChoosePath opens the native dialog of the calling window and answers the path that was chosen, or "" for none. Nil: there is no dialog.
	ChoosePath func(ctx context.Context, request PathRequest) (string, error)
	// picking: a dialog is open. There is one at a time, whichever window asked for it.
	picking atomic.Bool
}

func (b *Binding) GetSnapshot(scope Scope) (Snapshot, error) { return b.Service.GetSnapshot(scope) }

// GetAppearance reads only this caller's presentation and the public appearance preferences.
// Browser pages have no native window; never let a caller supply another window's name.
func (b *Binding) GetAppearance(ctx context.Context) (AppearanceSnapshot, error) {
	return b.Service.getAppearance(ctx)
}

func (b *Binding) Validate(scope Scope, id string, value any) (pkgsettings.ValidationResult, error) {
	return b.Service.Validate(scope, id, value)
}
func (b *Binding) Commit(ctx context.Context, scope Scope, values map[string]any) (CommitResult, error) {
	if b.Before != nil && scope.Kind == hostScopeKind {
		// What is asked ahead may write by itself, so a commit that would be refused is refused first.
		err := validScope(scope)
		if err == nil {
			err = b.Service.refusal(values)
		}
		if err == nil {
			err = b.Before(ctx, values)
		}
		if err != nil {
			var none CommitResult
			return none, err
		}
	}
	return b.Service.Commit(scope, values)
}
func (b *Binding) GetConnectionSettings(pluginID, connection string) ConnectionResult {
	return b.Service.connection(pluginID, false, func(p Plugins) ConnectionResult { return p.ReadConnection(pluginID, connection) })
}
func (b *Binding) CommitConnectionSettings(ctx context.Context, pluginID, connection string, set map[string]any, unset []string, clearAll bool) ConnectionResult {
	return b.Service.connection(pluginID, true, func(p Plugins) ConnectionResult {
		return p.WriteConnection(ctx, pluginID, connection, set, unset, clearAll)
	})
}
func (b *Binding) ResetConnectionSettings(ctx context.Context, pluginID string) ConnectionResult {
	return b.Service.connection(pluginID, true, func(p Plugins) ConnectionResult { return p.ResetConnections(ctx, pluginID) })
}
