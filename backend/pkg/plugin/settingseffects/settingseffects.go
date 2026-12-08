// Package settingseffects runs the host's reactions to plugin settings that declare an effect
// (pkgsettings.Setting.Effects). A plugin states what a setting drives; the host reacts after the new value is in
// effect in the plugin, to that plugin only, and only when a setting that declares the effect changed.
package settingseffects

import (
	"context"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/settings"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/telemetryutil"
	logging "github.com/omniviewdev/plugin-sdk/log"
	pkgsettings "github.com/omniviewdev/plugin-sdk/settings"
)

// Discovery re-runs the connection discovery of a plugin.
type Discovery interface {
	RediscoverConnections(ctx context.Context, pluginID string) error
}

// Wire connects each effect to the subsystem that runs it. The returned function ends every subscription.
func Wire(reactive settings.Reactive, discovery Discovery, log logging.Logger) func() {
	return reactive.SubscribeEffect(pkgsettings.EffectConnectionDiscovery,
		func(ctx context.Context, pluginID string, _ pkgsettings.ChangeSet) {
			// The set names the settings that moved; it is not logged, since it holds their values.
			if err := discovery.RediscoverConnections(invocation.HostContext(ctx), pluginID); err != nil && ctx.Err() == nil {
				log.Warnw(ctx, "connection discovery after a settings change failed",
					"pluginID", pluginID, "errorClass", telemetryutil.ErrorClass(err))
			}
		})
}
