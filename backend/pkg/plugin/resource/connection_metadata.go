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
	logging "github.com/omniviewdev/plugin-sdk/log"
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

// connectionMetadata keeps what each plugin reports about its connections, such as the version of a server. What the running process
// reported is in its pluginState, under pluginsMu. What was reported last is also kept on disk, for when the plugin does not answer.
// The windows show it. No start or stop of a connection reads it.
// Its methods are in connection_metadata.go and connection_metadata_last_known.go.
type connectionMetadata struct {
	generations    *generations
	connectionBook *connectionBook
	logger         logging.Logger

	// recheckCatalog reads the catalog of a connection again if a window holds it, and stops when life, the context of the plugin's process,
	// ends. It can wait, so call it on a goroutine of its own.
	recheckCatalog func(life context.Context, pluginID, connectionID string)

	// lastKnownMetadata is the copy that is kept across restarts. Its mutex is a leaf lock: take it after pluginsMu and a profile lock, never
	// before them, and call nothing else of the host while holding it.
	lastKnownMetadata *lastKnownMetadata
}

func metadataEnvelope(pluginID string, state *pluginState) HostConnectionMetadata {
	return HostConnectionMetadata{PluginID: pluginID, RegistrationID: state.generationID,
		Supported: state.features.Has(resourcev2.FeatureConnectionMetadata), TransportAvailable: state.metadataAvailable}
}

// Emission stays inside pluginsMu so retirement cannot overtake an admitted event.
func (m *connectionMetadata) emitMetadata(event HostConnectionMetadata) {
	if m.connectionBook.emitter != nil {
		m.connectionBook.emitter.Emit(EventConnectionMetadata, event)
	}
}

func (m *connectionMetadata) retireMetadata(pluginID string, state *pluginState) {
	m.retireMetadataAt(pluginID, state, nil)
}

func (m *connectionMetadata) retireMetadataAt(pluginID string, state *pluginState, epoch *uint64) {
	m.generations.pluginsMu.Lock()
	defer m.generations.pluginsMu.Unlock()
	if m.generations.plugins[pluginID] != state {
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
	m.emitMetadata(metadataEnvelope(pluginID, state))
}

//nolint:gocognit // One subscription in its order, with what ends it.
func (m *connectionMetadata) startMetadata(pluginID string, state *pluginState, provider ResourceProvider) {
	m.generations.pluginsMu.Lock()
	if m.generations.plugins[pluginID] != state || state.ctx.Err() != nil {
		m.generations.pluginsMu.Unlock()
		return
	}
	supported := state.features.Has(resourcev2.FeatureConnectionMetadata)
	m.generations.pluginsMu.Unlock()
	if !supported {
		return
	}
	metadata, ok := provider.(resourcev2.ConnectionMetadataProvider)
	if !ok {
		m.retireMetadata(pluginID, state)
		return
	}
	go func() {
		for {
			m.generations.pluginsMu.RLock()
			epoch := state.metadataEpoch
			m.generations.pluginsMu.RUnlock()
			var first sync.Once
			err := metadata.WatchConnectionMetadata(invocation.HostContext(state.ctx),
				func(event resourcev2.ConnectionMetadataEvent) error {
					first.Do(func() {
						if m.logger != nil {
							m.logger.Debugw(state.ctx, "connection metadata watch received first event", "pluginID", pluginID)
						}
					})
					_, err := m.admitMetadata(pluginID, state, event, true, epoch)
					return err
				})
			if state.ctx.Err() == nil {
				telemetry.RecordPluginStreamEvent(state.ctx, pluginID, "watch", "closed_error")
				if m.logger != nil {
					m.logger.Warnw(
						state.ctx,
						"connection metadata watch ended",
						"pluginID",
						pluginID,
						"errorClass",
						telemetryutil.ErrorClass(err),
					)
				}
			}
			m.retireMetadataAt(pluginID, state, &epoch)
			timer := time.NewTimer(time.Second)
			select {
			case <-state.ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
				telemetry.RecordPluginStreamEvent(state.ctx, pluginID, "watch", "reconnect")
				if m.logger != nil {
					m.logger.Debugw(state.ctx, "reconnecting connection metadata watch", "pluginID", pluginID)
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

func (m *connectionMetadata) acceptMetadata(pluginID string, state *pluginState, event resourcev2.ConnectionMetadataEvent) (HostConnectionMetadata, error) {
	m.generations.pluginsMu.RLock()
	epoch := state.metadataEpoch
	m.generations.pluginsMu.RUnlock()
	return m.admitMetadata(pluginID, state, event, false, epoch)
}

//nolint:gocognit,funlen // The checks of an event, in the order they depend on, under the locks that each needs.
func (m *connectionMetadata) admitMetadata(pluginID string, state *pluginState, event resourcev2.ConnectionMetadataEvent, stream bool, epoch uint64) (HostConnectionMetadata, error) {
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
	m.generations.pluginsMu.RLock()
	admitted := m.metadataAdmittedLocked(pluginID, state, epoch)
	m.generations.pluginsMu.RUnlock()
	if !admitted {
		return HostConnectionMetadata{}, context.Canceled
	}
	// What the host last knew of the plugin's connections is read from disk once, here, and what the snapshot would add to it is
	// prepared (encoded, redacted, sized): none of that is done under a lock. The report of what was left out of the copy is
	// deferred before the unlock, so it runs after it.
	known := m.lastKnownMetadata.warm(pluginID)
	var prepared lastKnownPrepared
	if !event.Removed {
		// A snapshot that is not newer than the mirror's is refused below, whatever it holds: it is not worth preparing.
		m.generations.pluginsMu.RLock()
		mirrored, inMirror := state.metadata[snapshot.ConnectionID]
		m.generations.pluginsMu.RUnlock()
		if latest, _ := strconv.ParseUint(mirrored.Revision, 10, 64); !inMirror || revision > latest {
			prepared = m.lastKnownMetadata.prepare(snapshot)
		}
	}
	var dropped lastKnownDrops
	defer func() { m.lastKnownMetadata.report(pluginID, dropped) }()
	m.generations.pluginsMu.Lock()
	defer m.generations.pluginsMu.Unlock()
	if !m.metadataAdmittedLocked(pluginID, state, epoch) {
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
				m.emitMetadata(published)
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
	m.emitMetadata(published)
	if !event.Removed {
		// A plugin publishes facts of a connection when its catalog changes too.
		go m.recheckCatalog(state.ctx, pluginID, snapshot.ConnectionID)
	}
	if stream {
		return HostConnectionMetadata{}, nil
	}
	return cloneMetadata(owned), nil
}

// metadataAdmittedLocked reports whether the registration is still the plugin's, alive, with its transport of that epoch. The
// caller holds pluginsMu.
func (m *connectionMetadata) metadataAdmittedLocked(pluginID string, state *pluginState, epoch uint64) bool {
	return m.generations.plugins[pluginID] == state && state.ctx.Err() == nil && state.provider != nil && state.metadataEpoch == epoch
}

func (m *connectionMetadata) GetConnectionMetadata(ctx context.Context, pluginID, connectionID string) (HostConnectionMetadata, error) {
	return m.readMetadata(ctx, pluginID, connectionID, false)
}

func (m *connectionMetadata) RefreshConnectionMetadata(ctx context.Context, pluginID, connectionID string) (HostConnectionMetadata, error) {
	return m.readMetadata(ctx, pluginID, connectionID, true)
}

// readMetadata asks the plugin what it says of a connection. With refresh the plugin reads that anew.
//
//nolint:nonamedreturns // Deferred finishResource classifies the returned error.
func (m *connectionMetadata) readMetadata(ctx context.Context, pluginID, connectionID string, refresh bool) (result HostConnectionMetadata, retErr error) {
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
	ctx, err := m.generations.admit(ctx, operation, invocation.Target{
		Provider: pluginID, Connection: connectionID, ResourceType: "", Object: "", Action: "", Scope: nil,
	})
	if err != nil {
		return result, err
	}
	defer finishResource(ctx, &retErr)
	m.generations.pluginsMu.RLock()
	state := m.generations.plugins[pluginID]
	if state == nil || state.provider == nil || state.ctx.Err() != nil {
		m.generations.pluginsMu.RUnlock()
		return HostConnectionMetadata{}, apperror.PluginNotFound(pluginID)
	}
	result = metadataEnvelope(pluginID, state)
	result.ConnectionID = connectionID
	provider := state.provider
	epoch := state.metadataEpoch
	m.generations.pluginsMu.RUnlock()
	if !result.Supported {
		found := false
		for _, connection := range m.connectionBook.getConnections(pluginID) {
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
	return m.admitMetadata(pluginID, state, resourcev2.ConnectionMetadataEvent{Snapshot: snapshot, Removed: false}, false, epoch)
}
