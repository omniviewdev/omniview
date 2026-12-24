package plugin

import (
	"net/http"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
)

// SetSafeStart makes the manager's Initialize load no plugin and start no dev server: the launch the person chose after a crash
// loop (plans/05 section 2.5). Installed plugins, their state and their enabled flags are left as they are, so the next launch
// starts them again. Call it before Initialize.
func SetSafeStart(manager Manager, on bool) {
	if pm, ok := manager.(*pluginManager); ok {
		pm.safeStart.Store(on)
	}
}

// WindowLoadRefusal refuses the load that a window asks for by itself in a safe start, so that nothing of a plugin runs in
// that launch unless a person starts it (ReloadPlugin, RetryFailedPlugin).
func (pm *pluginManager) WindowLoadRefusal(id string) error {
	if !pm.safeStart.Load() {
		return nil
	}
	return apperror.New(apperror.TypePluginLoadFailed, http.StatusConflict, "Started without plugins",
		"Omniview was started without plugins. Start the plugin on the Plugins page.").WithInstance(id)
}

// OnBoundSecretChange has changed told of each place whose bound secret is another now, so that what was read with the one
// before is not shown again: a binding of a built-in's credential slot that was saved or cleared, and a credential whose secret was
// replaced or removed, for everything that is bound to it. A built-in's datasource is named, with no connection; a
// connection of a plugin's process is, with no datasource. It must be called before plugin operations begin; the manager
// holds no lock of its own while it calls changed.
func OnBoundSecretChange(manager Manager, changed func(pluginID, connectionID, datasource string)) {
	if pm, ok := manager.(*pluginManager); ok {
		pm.boundSecretChanged = changed
	}
}
