package signalsprovider

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	hubsignals "github.com/omniviewdev/omniview/backend/pkg/signals"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	sdksignals "github.com/omniviewdev/plugin-sdk/pkg/signals"
	signalsplugin "github.com/omniviewdev/plugin-sdk/pkg/signals/plugin"
)

// closeTimeout bounds the wait, at a plugin's stop, for the streams of its client to end. It is a deadline for the
// host's own consumers of a stream: the client ends the stream itself at once, and waits only for a consumer that has
// not returned.
const closeTimeout = 15 * time.Second

// Controller holds the signals provider of every running plugin that has the capability. It is safe for many
// goroutines.
type Controller struct {
	logger logging.Logger

	mu        sync.RWMutex
	providers map[string]sdksignals.Provider
}

var (
	_ plugintypes.Controller = (*Controller)(nil)
	_ hubsignals.Providers   = (*Controller)(nil)
)

// NewController returns a controller that holds no provider yet.
func NewController(logger logging.Logger) *Controller {
	return &Controller{
		logger: logger.Named("SignalsController"), mu: sync.RWMutex{}, providers: map[string]sdksignals.Provider{},
	}
}

// Provider returns the provider of a plugin that is running, and false for any other.
func (c *Controller) Provider(plugin string) (sdksignals.Provider, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	provider, found := c.providers[plugin]
	return provider, found
}

// HasPlugin says whether the plugin has a provider now.
func (c *Controller) HasPlugin(pluginID string) bool {
	_, found := c.Provider(pluginID)
	return found
}

// ListPlugins returns the plugins that have a provider now, in order.
func (c *Controller) ListPlugins() ([]string, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return slices.Sorted(maps.Keys(c.providers)), nil
}

// OnPluginInit does nothing: a provider is taken from a running process.
func (c *Controller) OnPluginInit(string, config.PluginMeta) {}

// OnPluginStart takes the signals client of the plugin's process. The manager calls it only for a plugin that declared
// the capability and whose process reported it. Nothing is sent to the plugin here.
//
// The provider of the process before is retired first, so that a start that fails leaves none.
func (c *Controller) OnPluginStart(pluginID string, meta config.PluginMeta, backend plugintypes.PluginBackend) error {
	if err := c.OnPluginStop(pluginID, meta); err != nil {
		c.logger.Warnw(context.Background(), "the previous signals provider did not close",
			"pluginID", pluginID, "errorClass", telemetryutil.ErrorClass(err))
	}
	raw, err := backend.Dispense(signalsplugin.PluginID)
	if err != nil {
		return fmt.Errorf("dispense the signals provider: %w", err)
	}
	provider, ok := raw.(sdksignals.Provider)
	if !ok {
		return apperror.New(
			apperror.TypePluginLoadFailed, http.StatusInternalServerError,
			"Plugin type mismatch", fmt.Sprintf("Expected a signals provider, got %T", raw),
		)
	}
	c.mu.Lock()
	c.providers[pluginID] = provider
	c.mu.Unlock()
	return nil
}

// OnPluginStop drops the plugin's provider and closes it. A provider that is the client of a process ends every stream
// that it has open and joins its goroutines. A plugin without a provider is no error.
func (c *Controller) OnPluginStop(pluginID string, _ config.PluginMeta) error {
	c.mu.Lock()
	provider := c.providers[pluginID]
	delete(c.providers, pluginID)
	c.mu.Unlock()

	// The close waits for the streams, so it is made outside the lock that Provider takes.
	client, ok := provider.(interface{ Close(context.Context) error })
	if !ok {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), closeTimeout)
	defer cancel()
	return client.Close(ctx)
}

// OnPluginShutdown is OnPluginStop.
func (c *Controller) OnPluginShutdown(pluginID string, meta config.PluginMeta) error {
	return c.OnPluginStop(pluginID, meta)
}

// OnPluginDestroy does nothing: the controller keeps no state of a plugin that outlives its process.
func (c *Controller) OnPluginDestroy(string, config.PluginMeta) error { return nil }
