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
func (l *connectionLife) emitMetadata(event HostConnectionMetadata) {
	if l.connectionBook.emitter != nil {
		l.connectionBook.emitter.Emit(EventConnectionMetadata, event)
	}
}

func (l *connectionLife) retireMetadata(pluginID string, state *pluginState) {
	l.retireMetadataAt(pluginID, state, nil)
}

func (l *connectionLife) retireMetadataAt(pluginID string, state *pluginState, epoch *uint64) {
	l.generations.pluginsMu.Lock()
	defer l.generations.pluginsMu.Unlock()
	if l.generations.plugins[pluginID] != state {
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
	l.emitMetadata(metadataEnvelope(pluginID, state))
}

//nolint:gocognit // One subscription in its order, with what ends it.
func (l *connectionLife) startMetadata(pluginID string, state *pluginState, provider ResourceProvider) {
	l.generations.pluginsMu.Lock()
	if l.generations.plugins[pluginID] != state || state.ctx.Err() != nil {
		l.generations.pluginsMu.Unlock()
		return
	}
	supported := state.features.Has(resourcev2.FeatureConnectionMetadata)
	l.generations.pluginsMu.Unlock()
	if !supported {
		return
	}
	metadata, ok := provider.(resourcev2.ConnectionMetadataProvider)
	if !ok {
		l.retireMetadata(pluginID, state)
		return
	}
	go func() {
		for {
			l.generations.pluginsMu.RLock()
			epoch := state.metadataEpoch
			l.generations.pluginsMu.RUnlock()
			var first sync.Once
			err := metadata.WatchConnectionMetadata(invocation.HostContext(state.ctx),
				func(event resourcev2.ConnectionMetadataEvent) error {
					first.Do(func() {
						if l.logger != nil {
							l.logger.Debugw(state.ctx, "connection metadata watch received first event", "pluginID", pluginID)
						}
					})
					_, err := l.admitMetadata(pluginID, state, event, true, epoch)
					return err
				})
			if state.ctx.Err() == nil {
				telemetry.RecordPluginStreamEvent(state.ctx, pluginID, "watch", "closed_error")
				if l.logger != nil {
					l.logger.Warnw(
						state.ctx,
						"connection metadata watch ended",
						"pluginID",
						pluginID,
						"errorClass",
						telemetryutil.ErrorClass(err),
					)
				}
			}
			l.retireMetadataAt(pluginID, state, &epoch)
			timer := time.NewTimer(time.Second)
			select {
			case <-state.ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
				telemetry.RecordPluginStreamEvent(state.ctx, pluginID, "watch", "reconnect")
				if l.logger != nil {
					l.logger.Debugw(state.ctx, "reconnecting connection metadata watch", "pluginID", pluginID)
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

func (l *connectionLife) acceptMetadata(pluginID string, state *pluginState, event resourcev2.ConnectionMetadataEvent) (HostConnectionMetadata, error) {
	l.generations.pluginsMu.RLock()
	epoch := state.metadataEpoch
	l.generations.pluginsMu.RUnlock()
	return l.admitMetadata(pluginID, state, event, false, epoch)
}

//nolint:gocognit,funlen // The checks of an event, in the order they depend on, under the locks that each needs.
func (l *connectionLife) admitMetadata(pluginID string, state *pluginState, event resourcev2.ConnectionMetadataEvent, stream bool, epoch uint64) (HostConnectionMetadata, error) {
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
	l.generations.pluginsMu.RLock()
	admitted := l.metadataAdmittedLocked(pluginID, state, epoch)
	l.generations.pluginsMu.RUnlock()
	if !admitted {
		return HostConnectionMetadata{}, context.Canceled
	}
	// What the host last knew of the plugin's connections is read from disk once, here, and what the snapshot would add to it is
	// prepared (encoded, redacted, sized): none of that is done under a lock. The report of what was left out of the copy is
	// deferred before the unlock, so it runs after it.
	known := l.lastKnownMetadata.warm(pluginID)
	var prepared lastKnownPrepared
	if !event.Removed {
		// A snapshot that is not newer than the mirror's is refused below, whatever it holds: it is not worth preparing.
		l.generations.pluginsMu.RLock()
		mirrored, inMirror := state.metadata[snapshot.ConnectionID]
		l.generations.pluginsMu.RUnlock()
		if latest, _ := strconv.ParseUint(mirrored.Revision, 10, 64); !inMirror || revision > latest {
			prepared = l.lastKnownMetadata.prepare(snapshot)
		}
	}
	var dropped lastKnownDrops
	defer func() { l.lastKnownMetadata.report(pluginID, dropped) }()
	l.generations.pluginsMu.Lock()
	defer l.generations.pluginsMu.Unlock()
	if !l.metadataAdmittedLocked(pluginID, state, epoch) {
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
				l.emitMetadata(published)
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
	l.emitMetadata(published)
	if !event.Removed {
		// A plugin publishes facts of a connection when its catalog changes too.
		go l.catalogs.recheckCatalog(state.ctx, pluginID, snapshot.ConnectionID)
	}
	if stream {
		return HostConnectionMetadata{}, nil
	}
	return cloneMetadata(owned), nil
}

// metadataAdmittedLocked reports whether the registration is still the plugin's, alive, with its transport of that epoch. The
// caller holds pluginsMu.
func (l *connectionLife) metadataAdmittedLocked(pluginID string, state *pluginState, epoch uint64) bool {
	return l.generations.plugins[pluginID] == state && state.ctx.Err() == nil && state.provider != nil && state.metadataEpoch == epoch
}

func (l *connectionLife) GetConnectionMetadata(ctx context.Context, pluginID, connectionID string) (HostConnectionMetadata, error) {
	return l.connectionMetadata(ctx, pluginID, connectionID, false)
}

func (l *connectionLife) RefreshConnectionMetadata(ctx context.Context, pluginID, connectionID string) (HostConnectionMetadata, error) {
	return l.connectionMetadata(ctx, pluginID, connectionID, true)
}

//nolint:nonamedreturns // Deferred finishResource classifies the returned error.
func (l *connectionLife) connectionMetadata(ctx context.Context, pluginID, connectionID string, refresh bool) (result HostConnectionMetadata, retErr error) {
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
	ctx, err := l.generations.admit(ctx, operation, invocation.Target{
		Provider: pluginID, Connection: connectionID, ResourceType: "", Object: "", Action: "", Scope: nil,
	})
	if err != nil {
		return result, err
	}
	defer finishResource(ctx, &retErr)
	l.generations.pluginsMu.RLock()
	state := l.generations.plugins[pluginID]
	if state == nil || state.provider == nil || state.ctx.Err() != nil {
		l.generations.pluginsMu.RUnlock()
		return HostConnectionMetadata{}, apperror.PluginNotFound(pluginID)
	}
	result = metadataEnvelope(pluginID, state)
	result.ConnectionID = connectionID
	provider := state.provider
	epoch := state.metadataEpoch
	l.generations.pluginsMu.RUnlock()
	if !result.Supported {
		found := false
		for _, connection := range l.connectionBook.getConnections(pluginID) {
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
	return l.admitMetadata(pluginID, state, resourcev2.ConnectionMetadataEvent{Snapshot: snapshot, Removed: false}, false, epoch)
}
