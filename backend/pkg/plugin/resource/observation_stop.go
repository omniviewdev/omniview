package resource

import resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"

// fenceStoppedRoute runs under profilesMu and prevents discovery during native
// stop. Retirement precedes source IO, so failed stop cannot revive old ads.
func (c *controller) fenceStoppedRoute(pluginID, connection string) (func(), error) {
	return c.fenceStoppedRouteOf(nil, pluginID, connection)
}

// fenceStoppedRouteOf is fenceStoppedRoute for the stop of a start that was admitted under a generation of the plugin (nil: for
// the generation the plugin has now). The generation is compared with the plugin's under the same lock as the fence, so a start
// that the plugin's reload replaced fences nothing of the generation that replaced it: it fails as RESET_REQUIRED, as a start
// does at every other check of its generation.
func (c *controller) fenceStoppedRouteOf(admitted *pluginState, pluginID, connection string) (func(), error) {
	c.pluginsMu.Lock()
	generation := c.plugins[pluginID]
	if admitted != nil && generation != admitted {
		c.pluginsMu.Unlock()
		return nil, resourcev2.NewError("RESET_REQUIRED", "Connection generation changed during startup.")
	}
	if err := c.invalidateStoppedSourceRoutesLocked(pluginID, connection); err != nil {
		c.pluginsMu.Unlock()
		return nil, err
	}
	if generation.connectionLifecycleEpoch == nil {
		generation.connectionLifecycleEpoch = make(map[string]uint64)
	}
	generation.connectionLifecycleEpoch[connection]++
	if generation.sourceChanging == nil {
		generation.sourceChanging = make(map[string]bool)
	}
	generation.sourceChanging[connection] = true
	c.pluginsMu.Unlock()
	return func() { c.pluginsMu.Lock(); delete(generation.sourceChanging, connection); c.pluginsMu.Unlock() }, nil
}
