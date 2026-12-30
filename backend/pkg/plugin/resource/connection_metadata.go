package resource

import (
	"context"
	"strconv"
	"sync"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	"github.com/omniviewdev/omniview/internal/telemetry"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/wailsapp/wails/v3/pkg/application"
	"go.opentelemetry.io/otel/attribute"
)

const EventConnectionMetadata = "resource/connection/metadata"

// HostConnectionMetadata adds transport identity without changing SDK-owned facts.
// A provider-wide event omits ConnectionID and Snapshot.
type HostConnectionMetadata struct {
	PluginID           string                                 `json:"pluginID"`
	RegistrationID     string                                 `json:"registrationID"`
	Supported          bool                                   `json:"supported"`
	TransportAvailable bool                                   `json:"transportAvailable"`
	ConnectionID       string                                 `json:"connectionID,omitempty"`
	Revision           string                                 `json:"revision,omitempty"`
	Snapshot           *resourcev2.ConnectionMetadataSnapshot `json:"snapshot,omitempty"`
	Removed            bool                                   `json:"removed,omitempty"`
}

func init() {
	application.RegisterEvent[HostConnectionMetadata](EventConnectionMetadata)
}

func metadataEnvelope(pluginID string, state *pluginState) HostConnectionMetadata {
	return HostConnectionMetadata{PluginID: pluginID, RegistrationID: state.generationID,
		Supported: state.features.Has(resourcev2.FeatureConnectionMetadata), TransportAvailable: state.metadataAvailable}
}

// Emission stays inside pluginsMu so retirement cannot overtake an admitted event.
func (c *controller) emitMetadata(event HostConnectionMetadata) {
	if c.emitter != nil {
		c.emitter.Emit(EventConnectionMetadata, event)
	}
}

func (c *controller) retireMetadata(pluginID string, state *pluginState) {
	c.retireMetadataAt(pluginID, state, nil)
}

func (c *controller) retireMetadataAt(pluginID string, state *pluginState, epoch *uint64) {
	c.pluginsMu.Lock()
	defer c.pluginsMu.Unlock()
	if c.plugins[pluginID] != state {
		return
	}
	if epoch != nil && state.metadataEpoch != *epoch {
		return
	}
	state.metadataEpoch++
	state.metadataAvailable = false
	for id, value := range state.metadata {
		value.TransportAvailable = false
		state.metadata[id] = value
	}
	c.emitMetadata(metadataEnvelope(pluginID, state))
}

func (c *controller) startMetadata(pluginID string, state *pluginState, provider ResourceProvider) {
	c.pluginsMu.Lock()
	if c.plugins[pluginID] != state || state.ctx.Err() != nil {
		c.pluginsMu.Unlock()
		return
	}
	supported := state.features.Has(resourcev2.FeatureConnectionMetadata)
	c.pluginsMu.Unlock()
	if !supported {
		return
	}
	metadata, ok := provider.(resourcev2.ConnectionMetadataProvider)
	if !ok {
		c.retireMetadata(pluginID, state)
		return
	}
	go func() {
		for {
			c.pluginsMu.RLock()
			epoch := state.metadataEpoch
			c.pluginsMu.RUnlock()
			var first sync.Once
			err := metadata.WatchConnectionMetadata(invocation.HostContext(state.ctx),
				func(event resourcev2.ConnectionMetadataEvent) error {
					first.Do(func() {
						if c.logger != nil {
							c.logger.Debugw(state.ctx, "connection metadata watch received first event", "pluginID", pluginID)
						}
					})
					_, err := c.admitMetadata(pluginID, state, event, true, epoch)
					return err
				})
			if state.ctx.Err() == nil {
				telemetry.RecordPluginStreamEvent(state.ctx, pluginID, "watch", "closed_error")
				if c.logger != nil {
					c.logger.Warnw(
						state.ctx,
						"connection metadata watch ended",
						"pluginID",
						pluginID,
						"errorClass",
						telemetryutil.ErrorClass(err),
					)
				}
			}
			c.retireMetadataAt(pluginID, state, &epoch)
			timer := time.NewTimer(time.Second)
			select {
			case <-state.ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
				telemetry.RecordPluginStreamEvent(state.ctx, pluginID, "watch", "reconnect")
				if c.logger != nil {
					c.logger.Debugw(state.ctx, "reconnecting connection metadata watch", "pluginID", pluginID)
				}
			}
		}
	}()
}

func cloneMetadata(value HostConnectionMetadata) HostConnectionMetadata {
	if value.Snapshot != nil {
		snapshot := resourcev2.CloneConnectionMetadataSnapshot(*value.Snapshot)
		value.Snapshot = &snapshot
	}
	return value
}

func (c *controller) acceptMetadata(pluginID string, state *pluginState, event resourcev2.ConnectionMetadataEvent) (HostConnectionMetadata, error) {
	c.pluginsMu.RLock()
	epoch := state.metadataEpoch
	c.pluginsMu.RUnlock()
	return c.admitMetadata(pluginID, state, event, false, epoch)
}

func (c *controller) admitMetadata(pluginID string, state *pluginState, event resourcev2.ConnectionMetadataEvent, stream bool, epoch uint64) (HostConnectionMetadata, error) {
	snapshot := event.Snapshot
	revision, err := strconv.ParseUint(snapshot.Revision, 10, 64)
	if err != nil || snapshot.ConnectionID == "" {
		return HostConnectionMetadata{}, resourcev2.NewError("INVALID_RESPONSE", "Connection metadata identity is invalid.")
	}
	if err := resourcev2.ValidateConnectionMetadataSnapshot(snapshot); err != nil {
		return HostConnectionMetadata{}, err
	}
	// Fence once before anything is read: a retired registration costs no read of the plugin's file, and cannot bring the entry of
	// an uninstalled plugin back to life.
	c.pluginsMu.RLock()
	admitted := c.metadataAdmittedLocked(pluginID, state, epoch)
	c.pluginsMu.RUnlock()
	if !admitted {
		return HostConnectionMetadata{}, context.Canceled
	}
	// What the host last knew of the plugin's connections is read from disk once, here, and what the snapshot would add to it is
	// prepared (encoded, redacted, sized): none of that is done under a lock. The report of what was left out of the copy is
	// deferred before the unlock, so it runs after it.
	known := c.lastKnown.warm(pluginID)
	var prepared lastKnownPrepared
	if !event.Removed {
		// A snapshot that is not newer than the mirror's is refused below, whatever it holds: it is not worth preparing.
		c.pluginsMu.RLock()
		mirrored, inMirror := state.metadata[snapshot.ConnectionID]
		c.pluginsMu.RUnlock()
		if latest, _ := strconv.ParseUint(mirrored.Revision, 10, 64); !inMirror || revision > latest {
			prepared = c.lastKnown.prepare(snapshot)
		}
	}
	var dropped lastKnownDrops
	defer func() { c.lastKnown.report(pluginID, dropped) }()
	c.pluginsMu.Lock()
	defer c.pluginsMu.Unlock()
	if !c.metadataAdmittedLocked(pluginID, state, epoch) {
		return HostConnectionMetadata{}, context.Canceled
	}
	if stream {
		state.metadataAvailable = true
	}
	// The SDK clears a connection's facts on purpose, when its endpoint or credentials change, with a snapshot that follows one of a
	// generation; the previous snapshot is read before the revision fence returns for a snapshot that is not newer.
	before, hadBefore := state.metadata[snapshot.ConnectionID]
	cleared := hadBefore && clearedBySDK(before.Snapshot, snapshot)
	if old, ok := state.metadata[snapshot.ConnectionID]; ok {
		// Stored revisions were parsed successfully before publication.
		previous, _ := strconv.ParseUint(old.Revision, 10, 64)
		if revision <= previous {
			resynchronized := !old.TransportAvailable
			old.TransportAvailable = true
			if resynchronized {
				state.metadata[snapshot.ConnectionID] = old
				published := cloneMetadata(old)
				c.emitMetadata(published)
			}
			if stream {
				return HostConnectionMetadata{}, nil
			}
			return cloneMetadata(old), nil
		}
	}
	value := metadataEnvelope(pluginID, state)
	value.ConnectionID, value.Revision, value.Removed = snapshot.ConnectionID, snapshot.Revision, event.Removed
	value.TransportAvailable = true
	if event.Removed {
		known.forget(snapshot.ConnectionID)
	} else {
		// The fences above have admitted this snapshot, in the order of admission, so what it answers is what is kept; one the SDK
		// published to clear the connection (its endpoint or credentials changed) first erases what was kept. A reader is shown the
		// plugin's own entries and, for a key the plugin has none for, the kept one, stale and with its observation time.
		snapshot, dropped = known.observe(snapshot, prepared, cleared)
		value.Snapshot = &snapshot
	}
	owned := cloneMetadata(value)
	if state.metadata == nil {
		state.metadata = make(map[string]HostConnectionMetadata)
	}
	state.metadata[snapshot.ConnectionID] = owned
	// Event subscribers and native callers must never own the mirror's maps.
	published := cloneMetadata(owned)
	c.emitMetadata(published)
	if !event.Removed {
		// A plugin publishes facts of a connection when its catalog changes too.
		go c.recheckCatalog(state.ctx, pluginID, snapshot.ConnectionID)
	}
	if stream {
		return HostConnectionMetadata{}, nil
	}
	return cloneMetadata(owned), nil
}

// metadataAdmittedLocked reports whether the registration is still the plugin's, alive, with its transport of that epoch. The
// caller holds pluginsMu.
func (c *controller) metadataAdmittedLocked(pluginID string, state *pluginState, epoch uint64) bool {
	return c.plugins[pluginID] == state && state.ctx.Err() == nil && state.provider != nil && state.metadataEpoch == epoch
}

func (c *controller) GetConnectionMetadata(ctx context.Context, pluginID, connectionID string) (result HostConnectionMetadata, retErr error) {
	return c.connectionMetadata(ctx, pluginID, connectionID, false)
}

func (c *controller) RefreshConnectionMetadata(ctx context.Context, pluginID, connectionID string) (result HostConnectionMetadata, retErr error) {
	return c.connectionMetadata(ctx, pluginID, connectionID, true)
}

func (c *controller) connectionMetadata(ctx context.Context, pluginID, connectionID string, refresh bool) (result HostConnectionMetadata, retErr error) {
	operation := "resource.GetConnectionMetadata"
	if refresh {
		operation = "resource.RefreshConnectionMetadata"
	}
	ctx, end := h3StartOperation(
		ctx,
		operation,
		attribute.String("plugin_id", pluginID),
		telemetryutil.ConnectionID(connectionID),
	)
	defer end(&retErr)
	ctx, err := c.admit(ctx, operation, invocation.Target{Provider: pluginID, Connection: connectionID})
	if err != nil {
		return result, err
	}
	defer finishResource(ctx, &retErr)
	c.pluginsMu.RLock()
	state := c.plugins[pluginID]
	if state == nil || state.provider == nil || state.ctx.Err() != nil {
		c.pluginsMu.RUnlock()
		return HostConnectionMetadata{}, apperror.PluginNotFound(pluginID)
	}
	result = metadataEnvelope(pluginID, state)
	result.ConnectionID = connectionID
	provider := state.provider
	epoch := state.metadataEpoch
	c.pluginsMu.RUnlock()
	if !result.Supported {
		found := false
		for _, connection := range c.getConnections(pluginID) {
			if connection.ID == connectionID {
				found = true
				break
			}
		}
		if !found {
			return result, apperror.ConnectionNotFound(pluginID, connectionID)
		}
		return result, nil
	}
	metadata, ok := provider.(resourcev2.ConnectionMetadataProvider)
	if !ok {
		return result, resourcev2.NewError("INVALID_RESPONSE", "Provider advertised an unavailable metadata trait.")
	}
	ctx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(state.ctx, cancel)
	defer func() { stop(); cancel() }()
	var snapshot resourcev2.ConnectionMetadataSnapshot
	if refresh {
		snapshot, err = metadata.RefreshConnectionMetadata(ctx, connectionID)
	} else {
		snapshot, err = metadata.GetConnectionMetadata(ctx, connectionID)
	}
	if err != nil {
		return result, err
	}
	if snapshot.ConnectionID != connectionID {
		return result, resourcev2.NewError("INVALID_RESPONSE", "Connection metadata identity does not match the request.")
	}
	return c.admitMetadata(pluginID, state, resourcev2.ConnectionMetadataEvent{Snapshot: snapshot}, false, epoch)
}
