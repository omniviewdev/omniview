package resource

import (
	"context"
	"errors"
	"maps"
	"slices"
	"sync"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	resource "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

// The sources of a host profile: one that a person added, of no connection that the plugin lists, and one kept over a
// connection of the plugin's.
const (
	profileSourceManual   = "manual"
	profileSourceOverride = "override"
)

// ConnectionIdentity is a listed connection as the policy of agents decides by it (H4). It says what the connection was called
// before, so it is the host's alone: no page, agent or plugin is told it.
type ConnectionIdentity struct {
	ID string
	// Stated says that the connection is one its plugin lists itself, and that the plugin lists each of those with every id it
	// had before (connectionFormerIds). FormerIDs are those ids, also of a connection that is not stated.
	Stated    bool
	FormerIDs []string
	// Added says that the plugin does not list the connection itself, or cannot say that it does: a host profile added it, or
	// keeps it after the plugin stopped listing it. It is set only for a plugin that states its former ids. Manual says that
	// a person added it: it was never one of the plugin's.
	Added  bool
	Manual bool
}

// ListConnectionIdentities answers the connections of every plugin from what the host holds, with no call to a plugin. Where
// the last list of a plugin failed, it answers those listed before.
//
//nolint:nonamedreturns // The deferred completion observes the returned error.
func (l *connectionLife) ListConnectionIdentities(ctx context.Context) (_result map[string][]ConnectionIdentity, retErr error) {
	ctx, end := h3StartOperation(ctx, "resource.ListAllConnections")
	defer end(&retErr)
	var target invocation.Target
	ctx, err := l.generations.admit(ctx, "resource.ListAllConnections", target)
	if err != nil {
		return nil, err
	}
	defer finishResource(ctx, &retErr)
	identities := l.heldIdentities()
	for pluginID, listed := range identities {
		if slices.ContainsFunc(listed, func(identity ConnectionIdentity) bool { return identity.Added }) {
			l.markManual(ctx, pluginID, listed)
		}
	}
	return identities, nil
}

// markManual says which of the added connections of listed a person added, from the profiles the host keeps. Where they cannot
// be read, none is told apart.
func (l *connectionLife) markManual(ctx context.Context, pluginID string, listed []ConnectionIdentity) {
	root, err := l.pluginStoreFn(pluginID)
	if err == nil {
		var state desiredConnectionState
		if state, err = readDesiredConnections(root); err == nil {
			manual := map[string]bool{}
			for _, profile := range state.Profiles {
				manual[profile.Configuration.ID] = profile.Source == profileSourceManual
			}
			for i := range listed {
				listed[i].Manual = listed[i].Added && manual[listed[i].ID]
			}
			return
		}
	}
	if l.logger != nil {
		l.logger.Debugw(ctx, "connection profiles unreadable for identities", "pluginID", pluginID,
			"errorClass", telemetryutil.ErrorClass(err))
	}
}

// heldIdentities is the identities of the connections that the host holds, none of them yet told apart as a person's.
func (l *connectionLife) heldIdentities() map[string][]ConnectionIdentity {
	l.generations.pluginsMu.RLock()
	defer l.generations.pluginsMu.RUnlock()
	l.connectionBook.connsMu.RLock()
	defer l.connectionBook.connsMu.RUnlock()
	result := make(map[string][]ConnectionIdentity, len(l.connectionBook.connections))
	for pluginID, listed := range l.connectionBook.connections {
		connections := l.connectionBook.lastListedLocked(pluginID, listed)
		stated, overlaid := l.generations.statesFormerIDsLocked(pluginID)
		var native map[string]bool
		if stated && overlaid {
			own := l.connectionBook.profileNative.of(pluginID)
			native = make(map[string]bool, len(own))
			for _, connection := range own {
				native[connection.ID] = true
			}
		}
		identities := make([]ConnectionIdentity, len(connections))
		for i, connection := range connections {
			added := native != nil && !native[connection.ID]
			identity := ConnectionIdentity{ID: connection.ID, Stated: stated && !added, FormerIDs: nil, Added: added, Manual: false}
			if stated {
				identity.FormerIDs = slices.Clone(connection.FormerIDs)
			}
			identities[i] = identity
		}
		result[pluginID] = identities
	}
	return result
}

// lastListedLocked is listed, what the list of a plugin holds, with the connections that a list that failed emptied from it
// and none has listed since: a failure says nothing about which connections the plugin has. The caller holds connsMu.
func (b *connectionBook) lastListedLocked(pluginID string, listed []types.Connection) []types.Connection {
	lost := b.lostConnections[pluginID]
	if len(lost) == 0 {
		return listed
	}
	out := slices.Clone(listed)
	for _, id := range slices.Sorted(maps.Keys(lost)) {
		if held := lost[id]; len(held) > 0 && !slices.ContainsFunc(listed, hasID(id)) {
			out = append(out, held[len(held)-1])
		}
	}
	return out
}

// statesFormerIDsLocked says, from the features the plugin answered when it started, whether it states the former ids of its
// connections, and whether the host's profiles are laid over what it lists. The caller holds pluginsMu.
func (g *generations) statesFormerIDsLocked(pluginID string) (bool, bool) {
	state := g.plugins[pluginID]
	if state == nil {
		return false, false
	}
	return state.features.Has(resource.FeatureConnectionFormerIDs), state.features.Has(resource.FeatureConnectionOverlay)
}

// nativeLists is, by plugin, what each listed itself at its last publication. Its mutex is a leaf.
type nativeLists struct {
	mu sync.RWMutex
	by map[string][]types.Connection
}

func (lists *nativeLists) of(pluginID string) []types.Connection {
	lists.mu.RLock()
	defer lists.mu.RUnlock()
	return lists.by[pluginID]
}

func (lists *nativeLists) set(pluginID string, native []types.Connection) {
	lists.mu.Lock()
	defer lists.mu.Unlock()
	if lists.by == nil {
		lists.by = make(map[string][]types.Connection)
	}
	lists.by[pluginID] = native
}

// watchedNative is what the plugin lists itself, for the publication of a list that it watched and the host did not lay its
// profiles over: what the plugin listed before may no longer be its own, and a claim is of its own connections alone. Only a
// plugin that states former ids is asked. When it cannot say, nothing is its own, and no connection writes by its claim. One
// that did not answer in time said nothing: that is the only error, and the list is not to be published.
func (l *connectionLife) watchedNative(ctx context.Context, pluginID string) ([]types.Connection, error) {
	l.generations.pluginsMu.RLock()
	stated, overlaid := l.generations.statesFormerIDsLocked(pluginID)
	l.generations.pluginsMu.RUnlock()
	if !stated || !overlaid {
		return l.connectionBook.profileNative.of(pluginID), nil
	}
	var native []types.Connection
	source, _, err := l.connectionProfileSource(ctx, pluginID)
	if err == nil {
		native, err = source.NativeConnections(ctx)
	}
	switch {
	case errors.Is(err, errListingTimeout):
		return nil, err
	case err != nil:
		native = nil
	}
	return native, nil
}
