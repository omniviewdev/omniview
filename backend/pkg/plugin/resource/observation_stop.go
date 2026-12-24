package resource

import resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"

// fenceStoppedRoute prevents discovery during a native stop, including while
// it waits for durable authority removal. An admitted generation qualifies
// an internal stop of a start; it cannot stop the generation replacing it.
func (c *controller) fenceStoppedRoute(admitted *pluginState, pluginID, connection string, releaseProfiles func()) (func(), error) {
	c.pluginsMu.Lock()
	generation := c.plugins[pluginID]
	if admitted != nil && generation != admitted {
		c.pluginsMu.Unlock()
		return nil, resourcev2.NewError("RESET_REQUIRED", "Connection generation changed during startup.")
	}
	if releaseProfiles != nil {
		// The registered stop already excludes profile changes of its own
		// plugin. Never make another route's start wait on this route's disk.
		releaseProfiles()
	}
	if err := c.invalidateStoppedSourceRoutesLocked(pluginID, connection); err != nil {
		c.pluginsMu.Unlock()
		c.queueCatalogRetirement(pluginID, connection)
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
	return func() {
		c.pluginsMu.Lock()
		delete(generation.sourceChanging, connection)
		c.pluginsMu.Unlock()
		// The stop's retirement, told once a subscriber can read the route (OnCatalogRetired).
		c.queueCatalogRetirement(pluginID, connection)
	}, nil
}
