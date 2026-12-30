package resource

import (
	"context"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// A profile edit is a configuration reset, not resource identity continuity.
// SDK overlay application has already canceled and drained affected clients.
// These bounded epochs fence responses and queued observations acquired before
// the reset; they are not target handles, query leases, or a live-session API.
func (c *controller) invalidateProfileRoutes(pluginID string, connections []string) error {
	c.pluginsMu.Lock()
	defer c.pluginsMu.Unlock()
	return c.invalidateProfileRoutesLocked(pluginID, connections)
}

// Caller holds pluginsMu on entry and return. The retired routes remain fenced
// while the lock is released for durable authority removal.
func (c *controller) invalidateProfileRoutesLocked(pluginID string, connections []string) error {
	return c.invalidateSourceRoutesLocked(pluginID, connections, true)
}

// Native binding changes retire source work, not configured connection metadata.
// Profile changes also remove configured connection metadata until the effective
// snapshot is published. Optional enrichment changes never enter this path.
// Caller holds pluginsMu on entry and return, not during the filesystem calls.
func (c *controller) invalidateSourceRoutesLocked(pluginID string, connections []string, removeConnections bool) error {
	return c.invalidateSourceRoutesWithRecoveryLocked(context.Background(), pluginID, connections, removeConnections, !removeConnections)
}

// A stop told the change hook before it took any resource lock (StopConnection, a credential's stop), so its retirement is not
// queued again.
func (c *controller) invalidateStoppedSourceRoutesLocked(pluginID, connection string) error {
	return c.retireSourceRoutesLocked(context.Background(), pluginID, []string{connection}, false, false, false)
}

// invalidateSourceRoutesWithRecoveryLocked retires the source of each route and tells the change hook of each, after the locks
// (queueRouteRetirement): a native rediscovery, a rebinding, a profile change and the removal of a watched connection end what
// waits on the route as a stop does.
func (c *controller) invalidateSourceRoutesWithRecoveryLocked(ctx context.Context, pluginID string, connections []string, removeConnections, recoverBinding bool) error {
	return c.retireSourceRoutesLocked(ctx, pluginID, connections, removeConnections, recoverBinding, true)
}

func (c *controller) retireSourceRoutesLocked(ctx context.Context, pluginID string, connections []string, removeConnections, recoverBinding, notify bool) error {
	generation := c.plugins[pluginID]
	routes, err := c.beginSourceRetirementLocked(pluginID, generation, connections, removeConnections, recoverBinding)
	if err != nil {
		return err
	}
	if notify {
		// The epochs advanced: what waits on the routes ends, whatever the durable removal below answers.
		for connection := range routes {
			c.queueRouteRetirement(pluginID, connection)
		}
	}
	c.finite.mu.Lock()
	resolver := c.finite.authorities[pluginID]
	c.finite.mu.Unlock()
	if resolver != nil {
		// Only the retiring routes are fenced while their durable removal
		// waits for any existing writer and reaches disk.
		c.pluginsMu.Unlock()
		err = c.retireRouteAuthorities(ctx, resolver, pluginID, generation, routes)
		c.pluginsMu.Lock()
	}
	err = c.finishSourceRetirementLocked(pluginID, generation, routes, removeConnections, recoverBinding, err)
	// Told once the retirement fence is open again, so that a subscriber does not read into it. A stop closes the route
	// again, and tells when it opens it (fenceStoppedRoute).
	if notify {
		for connection := range routes {
			c.queueCatalogRetirement(pluginID, connection)
		}
	}
	return err
}

func (c *controller) retireRouteAuthorities(ctx context.Context, resolver *AuthorityResolver, pluginID string, generation *pluginState, routes map[string]uint64) error {
	for connection, epoch := range routes {
		guard := func() error {
			c.pluginsMu.RLock()
			defer c.pluginsMu.RUnlock()
			if c.plugins[pluginID] != generation || generation.ctx.Err() != nil || generation.sourceAuthorityRetiring[connection] != epoch {
				return resourcev2.NewError(scopeCodeResetRequired, "Source retirement was superseded.")
			}
			return nil
		}
		if err := resolver.invalidateConnection(ctx, authorityConnection{pluginID, connection}, guard); err != nil {
			return err
		}
	}
	return nil
}

func (c *controller) beginSourceRetirementLocked(pluginID string, generation *pluginState, connections []string, removeConnections, recoverBinding bool) (map[string]uint64, error) {
	if generation == nil || generation.provider == nil {
		return nil, resourcev2.NewError("UNAVAILABLE", "Provider generation retired during profile apply.")
	}
	routes, err := retirementRoutes(generation, connections)
	if err != nil {
		return nil, err
	}
	if generation.sourceEpoch == nil {
		generation.sourceEpoch = make(map[string]uint64)
	}
	if generation.sourceAuthorityRetiring == nil {
		generation.sourceAuthorityRetiring = make(map[string]uint64)
	}
	if removeConnections && generation.connectionLifecycleEpoch == nil {
		generation.connectionLifecycleEpoch = make(map[string]uint64)
	}
	readErr := errSourceReadTransition
	if removeConnections {
		readErr = errSourceReadDenied
	}
	for connection, epoch := range routes {
		admission := catalogAdmission{generation: generation, epoch: sourceEpochSnapshot{Connection: connection, Epoch: epoch}}
		c.sources.retireReadRoute(admission, readErr)
		c.searchObservations.dropRoute(pluginID, connection)
		next := epoch + 1
		generation.sourceEpoch[connection], generation.sourceAuthorityRetiring[connection], routes[connection] = next, next, next
		c.Registry().Invalidate(pluginID, connection)
		parked := c.estateInventory.Load().retireRoute(pluginID, connection)
		if !recoverBinding || parked {
			delete(generation.borrowableStarts, connection)
		}
		c.dropSchemasLocked(pluginID, connection)
		if removeConnections {
			generation.connectionLifecycleEpoch[connection]++
		}
	}
	return routes, nil
}

func retirementRoutes(generation *pluginState, connections []string) (map[string]uint64, error) {
	newRoutes := 0
	routes := make(map[string]uint64, len(connections))
	for _, connection := range connections {
		if connection == "" {
			return nil, resourcev2.NewError("INVALID_REQUEST", "Empty profile route.")
		}
		if _, seen := routes[connection]; seen {
			continue
		}
		epoch, exists := generation.sourceEpoch[connection]
		if !exists {
			newRoutes++
		}
		routes[connection] = epoch
	}
	if len(generation.sourceEpoch)+newRoutes > maxAuthorityBindings {
		return nil, resourcev2.NewError("RESOURCE_LIMIT", "Source configuration generation limit reached.")
	}
	return routes, nil
}

func (c *controller) finishSourceRetirementLocked(pluginID string, generation *pluginState, routes map[string]uint64, removeConnections, recoverBinding bool, persistenceErr error) error {
	current := c.plugins[pluginID] == generation && generation.ctx.Err() == nil
	superseded := !current
	for connection, epoch := range routes {
		if generation.sourceAuthorityRetiring[connection] != epoch {
			superseded = true
			continue
		}
		delete(generation.sourceAuthorityRetiring, connection)
		if !current {
			continue
		}
		if recoverBinding && persistenceErr == nil {
			if _, carryStart := generation.borrowableStarts[connection]; carryStart {
				generation.borrowableStarts[connection] = epoch
			}
			go c.sources.recoverBinding(pluginID, connection, generation, epoch)
		} else {
			go c.sources.invalidate(pluginID, connection)
		}
		if removeConnections && persistenceErr == nil {
			c.removeRetiredConnection(pluginID, connection)
		}
	}
	if inventory := c.estateInventory.Load(); inventory != nil && current {
		// Discovery may have run while the retirement fence was closed.
		// Reconcile after restoring any starts under the new source epoch.
		signalEstateInventory(inventory.discover)
	}
	if persistenceErr == nil && superseded {
		return resourcev2.NewError(scopeCodeResetRequired, "Source retirement was superseded.")
	}
	return persistenceErr
}

func (c *controller) removeRetiredConnection(pluginID, connection string) {
	c.connsMu.Lock()
	delete(c.lostConnections[pluginID], connection)
	cached := c.connections[pluginID]
	for i := range cached {
		if cached[i].ID == connection {
			// Cap the prefix so append cannot shift a published snapshot.
			c.connections[pluginID] = append(cached[:i:i], cached[i+1:]...)
			break
		}
	}
	c.pruneStartFailuresLocked(pluginID)
	c.connsMu.Unlock()
	c.connectionListChanged(pluginID)
}

// Caller holds pluginsMu.RLock across its final mutation/delivery fence.
// This read never issues authority, performs provider IO, or normalizes identity.
func (c *controller) referenceCurrentLocked(pluginID string, route resourcev2.AccessRoute, reference resourcev2.ResourceReference) bool {
	address := reference.Address
	return c.authorityCurrentLocked(pluginID, route, address.Provider, address.Type, address.Authority)
}

func (c *controller) authorityCurrentLocked(pluginID string, route resourcev2.AccessRoute, provider, typ, authority string) bool {
	generation := c.plugins[pluginID]
	if generation == nil || generation.sourceTransitioning(route.Connection) || generation.catalogBindings[route.Connection].active == "" {
		return false
	}
	c.finite.mu.Lock()
	defer c.finite.mu.Unlock()
	return c.authorityMatchesLocked(pluginID, route, provider, typ, authority)
}

// Caller holds finite.mu while reading or committing work for this binding.
func (c *controller) authorityMatchesLocked(pluginID string, route resourcev2.AccessRoute, provider, typ, authority string) bool {
	resolver := c.finite.authorities[pluginID]
	bound, exists := resolver.Bound(pluginID, route.Connection, provider, typ)
	return exists && bound == authority
}
