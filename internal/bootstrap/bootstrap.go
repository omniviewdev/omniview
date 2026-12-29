package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/derived"
	"github.com/omniviewdev/omniview/backend/pkg/plugin"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/registry"
	settingsservice "github.com/omniviewdev/omniview/backend/pkg/settings"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	"github.com/omniviewdev/omniview/internal/keymap"
	"github.com/omniviewdev/omniview/internal/netconfig"
	coresettings "github.com/omniviewdev/omniview/internal/settings"
	"github.com/omniviewdev/omniview/internal/telemetry"
	logging "github.com/omniviewdev/plugin-sdk/log"
)

// SettingsChangedEvent tells listeners that a settings scope changed.
const SettingsChangedEvent = "settings/changed"

func init() {
	// Invalidation only: the scope and the ids of the categories that changed, never a value, which can be a credential.
	application.RegisterEvent[settingsservice.Change](SettingsChangedEvent)
	application.RegisterEvent[uint64](settingsservice.AppearanceChangedEvent)
}

// Service wraps the startup/shutdown logic that was previously in the
// Wails v2 OnStartup/OnShutdown closures. It implements ServiceStartup and
// ServiceShutdown so the Wails v3 runtime calls it automatically.
type Service struct {
	Log                  logging.Logger
	Settings             *settingsservice.Service
	TelemetrySvc         *telemetry.Service
	PluginManager        plugin.Manager
	cancelPlugins        context.CancelFunc
	stopPlugins          func()
	PluginRegistryClient *registry.Client
	// ResourceVisuals receives the resourceVisuals settings before plugins load and on every commit.
	ResourceVisuals *derived.Engine
	// ArtworkHold keeps chart icons from being downloaded while the person's choice is not known; nil: it is known.
	ArtworkHold *coresettings.ArtworkHold
	// GraphHistory is told when the Resource history settings change, so that what is recorded follows them. Nil records nothing.
	GraphHistory interface{ SettingsChanged() }
	// Checks is told when the settings of the checks change, so that what they read follows them. Nil runs none.
	Checks interface{ SettingsChanged() }
	// Network is told when the proxy settings change. Nil does nothing.
	Network *netconfig.Controller
	// Keymap is told what a person bound for host commands when the keyboard bindings change, so that the native menu shows it. Nil does nothing.
	Keymap func(keymap.Selection)
	// InstalledPlugins is told which plugins are installed once the plugin system has initialized them, so that the host closes what it recorded of the connections of one that is
	// gone. Nil does nothing.
	InstalledPlugins func(ids []string)
	// PluginsSettled is called once the plugin system has loaded or failed every enabled plugin, the plugins_ready startup
	// phase (plans/06 section 2.3). It is not called when the plugin system itself fails to initialize. Nil does nothing.
	PluginsSettled func()
	// PluginsTried is called after both, also when the plugin system failed: no plugin is still to be started. Nil does nothing.
	PluginsTried func()
}

func (b *Service) ServiceStartup(ctx context.Context, _ application.ServiceOptions) error {
	startedAt := time.Now()
	// Startup consumers already have hydrated values. The settings service owns
	// committed notifications; bootstrap supplies only service-specific effects.
	b.attachSettingsEffects(ctx)
	b.applyResourceVisuals(b.Settings.CategoryValues(coresettings.ResourceVisuals.ID))

	// Apply the user-configured registry URL to the registry client.
	registryURL, urlErr := b.Settings.Provider().GetString("developer.registry_url")
	if urlErr == nil && registryURL != "" {
		b.PluginRegistryClient.SetBaseURL(registryURL)
		safeHost := registryURL
		if u, parseErr := url.Parse(registryURL); parseErr == nil {
			safeHost = u.Host
		}
		b.Log.Infow(ctx, "using custom registry URL", "host", safeHost)
	}

	// Controllers now implement ServiceStartup/ServiceShutdown and are
	// registered as Wails v3 services, so Wails calls their lifecycle
	// methods automatically.

	// Initialize the plugin system
	pluginCtx, cancel := context.WithCancel(ctx)
	b.cancelPlugins = cancel
	b.stopPlugins = sync.OnceFunc(b.PluginManager.Shutdown)
	if err := b.PluginManager.Initialize(pluginCtx); err != nil {
		// The plugins did not settle: plugins_ready is left for the startup deadline to count as incomplete.
		b.Log.Errorw(ctx, "error while initializing plugin system",
			"errorClass", telemetryutil.ErrorClass(err), "errorType", fmt.Sprintf("%T", err))
	} else {
		if b.InstalledPlugins != nil {
			installed := b.PluginManager.ListPlugins()
			ids := make([]string, len(installed))
			for i := range installed {
				ids[i] = installed[i].ID
			}
			b.InstalledPlugins(ids)
		}
		if b.PluginsSettled != nil {
			b.PluginsSettled()
		}
	}
	if b.PluginsTried != nil {
		b.PluginsTried()
	}
	b.PluginManager.Run(pluginCtx)
	b.Log.Infow(ctx, "host services started", "durationMs", time.Since(startedAt).Milliseconds())

	return nil
}

func (b *Service) attachSettingsEffects(ctx context.Context) {
	b.Settings.SetApplyHandler(func(category string, values map[string]any) error {
		if category == coresettings.Appearance.ID {
			b.Settings.ApplyAppearance(values)
			return nil
		}
		if category == coresettings.ResourceVisuals.ID {
			b.applyResourceVisuals(values)
			return nil
		}
		if category == coresettings.Network.ID {
			if b.Network != nil {
				b.Network.SetProxy(netconfig.FromValues(values))
			}
			return nil
		}
		if category == coresettings.Keymap.ID {
			if b.Keymap != nil {
				document, _ := values["bindings"].(string)
				b.Keymap(keymap.ParseSelection(document))
			}
			return nil
		}
		if category == coresettings.GraphHistory.ID {
			if b.GraphHistory != nil {
				b.GraphHistory.SettingsChanged()
			}
			return nil
		}
		if category == coresettings.Checks.ID {
			if b.Checks != nil {
				b.Checks.SettingsChanged()
			}
			return nil
		}
		if category != coresettings.Telemetry.ID {
			return nil
		}
		cfg := b.TelemetrySvc.Config().WithSettings(values)
		if err := b.TelemetrySvc.ApplyConfig(ctx, cfg); err != nil {
			// Exporter constructor errors can echo endpoint details; log only the class.
			b.Log.Errorw(ctx, "failed to apply telemetry config change",
				"errorClass", telemetryutil.ErrorClass(err), "errorType", fmt.Sprintf("%T", err))
			return errors.New("telemetry could not apply the saved settings")
		}
		b.Log.Infow(ctx, "telemetry config updated from settings")
		return nil
	})
	b.Settings.SetChangeHandler(func(change settingsservice.Change) {
		if app := application.Get(); app != nil {
			app.Event.Emit(SettingsChangedEvent, change)
		}
	})
}

// DrainPlugins starts the remote deadline before waiting for relay callers,
// just as Wails cancels the app before stopping services in reverse order.
// Keep this off the bound service's method set.
func DrainPlugins(b *Service, stopRelay func() error) {
	b.cancelPlugins()
	// The relay retains its result for Wails to collect on the final pass.
	_ = stopRelay()
	b.stopPlugins()
}

// telemetryStopLimit is how long a quit waits for telemetry to leave. What has not left by then is dropped.
const telemetryStopLimit = time.Second

// stopTelemetry waits for the telemetry service for at most telemetryStopLimit: a collector that never answers must not hold the quit. The context
// alone does not bound it, because the profiler's stop takes none.
func (b *Service) stopTelemetry() error {
	ctx, cancel := context.WithTimeout(context.Background(), telemetryStopLimit)
	defer cancel()
	stopped := make(chan error, 1)
	go func() { stopped <- b.TelemetrySvc.Shutdown(ctx) }()
	select {
	case err := <-stopped:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (b *Service) ServiceShutdown() error {
	// DevServerManager and controllers have their own ServiceShutdown
	// called by Wails v3 automatically.
	b.Log.Infow(context.Background(), "host services shutting down")
	b.cancelPlugins()
	b.stopPlugins()
	if err := b.stopTelemetry(); err != nil {
		b.Log.Errorw(context.Background(), "failed to shut down telemetry",
			"errorClass", telemetryutil.ErrorClass(err), "errorType", fmt.Sprintf("%T", err))
	}
	return nil
}

// applyResourceVisuals hands the person's rule document and chart-icon switch to
// the derived store. A build without the category applies no rules.
func (b *Service) applyResourceVisuals(values map[string]any) {
	if b.ResourceVisuals == nil {
		return
	}
	document, _ := values["configuration"].(string)
	overrides, _ := values["overrides"].(string)
	remote, _ := values["remoteArtwork"].(bool)
	b.ResourceVisuals.SettingsUnread(b.Settings.Unread(coresettings.ResourceVisualsConfiguration, coresettings.ResourceVisualsOverrides))
	if b.ArtworkHold.Release() {
		// The engine asked for nothing while it was held, so it begins again.
		b.ResourceVisuals.ApplySettings(document, overrides, false)
	}
	b.ResourceVisuals.ApplySettings(document, overrides, remote || b.ArtworkHold.Held())
}
