package resource

import (
	"context"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resource "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

// ConnectionIdentity is a listed connection as the policy of agents decides by it (H4). It says what the connection was called
// before, so it is the host's alone: no page, agent or plugin is told it.
type ConnectionIdentity struct {
	ID string
	// Stated says that the connection is one its plugin lists itself, and that the plugin lists each of those with every id it
	// had before (connectionFormerIds). FormerIDs are those ids.
	Stated    bool
	FormerIDs []string
	// Added says that the plugin does not list the connection itself: a host profile added it, or keeps it after the plugin
	// stopped listing it. It is set only for a plugin that states its former ids.
	Added bool
}

// ListConnectionIdentities answers the connections of every plugin from what the host holds, with no call to a plugin.
//
//nolint:nonamedreturns // The deferred completion observes the returned error.
func (c *controller) ListConnectionIdentities(ctx context.Context) (_result map[string][]ConnectionIdentity, retErr error) {
	ctx, end := h3StartOperation(ctx, "resource.ListAllConnections")
	defer end(&retErr)
	var target invocation.Target
	ctx, err := c.admit(ctx, "resource.ListAllConnections", target)
	if err != nil {
		return nil, err
	}
	defer finishResource(ctx, &retErr)
	c.pluginsMu.RLock()
	defer c.pluginsMu.RUnlock()
	c.connsMu.RLock()
	defer c.connsMu.RUnlock()
	result := make(map[string][]ConnectionIdentity, len(c.connections))
	for pluginID, connections := range c.connections {
		stated, overlaid := c.statesFormerIDsLocked(pluginID)
		var native map[string]bool
		if stated && overlaid {
			native = make(map[string]bool, len(c.profileNative[pluginID]))
			for _, connection := range c.profileNative[pluginID] {
				native[connection.ID] = true
			}
		}
		identities := make([]ConnectionIdentity, len(connections))
		for i, connection := range connections {
			identity := ConnectionIdentity{ID: connection.ID, Stated: stated, FormerIDs: nil, Added: native != nil && !native[connection.ID]}
			if identity.Added {
				identity.Stated = false
			} else if stated {
				identity.FormerIDs = slices.Clone(connection.FormerIDs)
			}
			identities[i] = identity
		}
		result[pluginID] = identities
	}
	return result, nil
}

// statesFormerIDsLocked says, from the features the plugin answered when it started, whether it states the former ids of its
// connections, and whether the host's profiles are laid over what it lists. The caller holds pluginsMu.
func (c *controller) statesFormerIDsLocked(pluginID string) (bool, bool) {
	state := c.plugins[pluginID]
	if state == nil || !state.featuresReady {
		return false, false
	}
	return state.features.Has(resource.FeatureConnectionFormerIDs), state.features.Has(resource.FeatureConnectionOverlay)
}

// watchedNative is what the plugin lists itself, for the publication of a list that it watched and the host did not lay its
// profiles over: what the plugin listed before may no longer be its own, and a claim is of its own connections alone. Only a
// plugin that states former ids is asked. When it cannot say, nothing is its own, and no connection claims anything.
func (c *controller) watchedNative(ctx context.Context, pluginID string) []types.Connection {
	c.pluginsMu.RLock()
	stated, overlaid := c.statesFormerIDsLocked(pluginID)
	c.pluginsMu.RUnlock()
	if !stated || !overlaid {
		return c.profileNative[pluginID]
	}
	source, err := c.connectionProfileSource(ctx, pluginID)
	if err != nil {
		return nil
	}
	native, err := source.NativeConnections(ctx)
	if err != nil {
		return nil
	}
	return native
}
