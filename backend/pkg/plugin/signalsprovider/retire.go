package signalsprovider

import (
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
)

// Retiring returns the controller that the plugin manager is given in place of inner. A start, a stop and a shutdown are
// made on inner first, and then retire(pluginID, "") runs, also when inner fails: by then inner has dropped or replaced
// the provider, so a new read cannot find the one before, and what the hub kept from it is not served again. The
// manager stops the controller for a crash and for the rollback of a failed start too, so every path is seen.
func Retiring(inner plugintypes.Controller, retire func(pluginID, connectionID string)) plugintypes.Controller {
	return retiring{Controller: inner, retire: retire}
}

type retiring struct {
	plugintypes.Controller

	retire func(pluginID, connectionID string)
}

// OnPluginStart starts inner and retires what the hub kept of the plugin.
func (r retiring) OnPluginStart(pluginID string, meta config.PluginMeta, backend plugintypes.PluginBackend) error {
	err := r.Controller.OnPluginStart(pluginID, meta, backend)
	r.retire(pluginID, "")
	return err
}

// OnPluginStop stops inner and retires what the hub kept of the plugin.
func (r retiring) OnPluginStop(pluginID string, meta config.PluginMeta) error {
	err := r.Controller.OnPluginStop(pluginID, meta)
	r.retire(pluginID, "")
	return err
}

// OnPluginShutdown shuts inner down and retires what the hub kept of the plugin.
func (r retiring) OnPluginShutdown(pluginID string, meta config.PluginMeta) error {
	err := r.Controller.OnPluginShutdown(pluginID, meta)
	r.retire(pluginID, "")
	return err
}

// RetiringConnection returns the connection change hook of the resource controller: begin's own hook, with the
// connection retired when its change begins and again when it is released, so that nothing read while the connection was
// changing is served after it. The hook may be called under the resource controller's profile lock, so retire must not
// call back into it, and must run no sink of a session on its caller: see the hub's RetireOffLock.
func RetiringConnection(
	begin func(pluginID, connectionID string) func(), retire func(pluginID, connectionID string),
) func(pluginID, connectionID string) func() {
	return func(pluginID, connectionID string) func() {
		release := begin(pluginID, connectionID)
		retire(pluginID, connectionID)
		return func() {
			retire(pluginID, connectionID)
			if release != nil {
				release()
			}
		}
	}
}
