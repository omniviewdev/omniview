package resource

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"runtime"
	"slices"
	"sort"
	"unicode/utf8"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel/attribute"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/utils"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	"github.com/omniviewdev/omniview/internal/appstate"
	logging "github.com/omniviewdev/plugin-sdk/log"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

const connectionProfileStoreName = "connection-profiles-v1"
const maxConnectionProfiles = 4096
const maxConnectionProfileStoreBytes = 32 << 20

// ConnectionProfile separates source facts, explicit desired state, and passive
// legacy review candidates. Active means effective source inventory membership,
// not connected/readiness. Disabled native configurations never mutate source files.
type ConnectionProfile struct {
	ID         string            `json:"id"`
	Source     string            `json:"source"`
	Connection *types.Connection `json:"connection,omitempty"`
	Active     bool              `json:"active"`
	// SignInAgain says that a sign-in was saved for this connection under an id it had before, and was not carried to it:
	// the plugin's configuration of it is not what it was saved for. A person enters it again. A screen that asks for it
	// shows first where the connection goes, which may not be where the old sign-in went.
	SignInAgain bool `json:"signInAgain,omitempty"`
}

type ConnectionProfileResult struct {
	Applied bool              `json:"applied"`
	Profile ConnectionProfile `json:"profile"`
}

// ConnectionProfileCredentials is write-only. Omitted fields preserve existing
// values only for the same ID, UID, and canonical Data; an explicit empty string
// clears that value. Changing identity or Data does not inherit credentials.
type ConnectionProfileCredentials struct {
	Username *string `json:"username,omitempty"`
	Token    *string `json:"token,omitempty"`
}

// The disk DTO deliberately excludes clients, auth freshness and sensitive data.
// Only explicit user configuration is durable; native discovery is never saved.
type profileConfiguration struct {
	ID          string                    `json:"id"`
	UID         string                    `json:"uid"`
	Name        string                    `json:"name"`
	Description string                    `json:"description"`
	Avatar      string                    `json:"avatar"`
	Data        map[string]any            `json:"data"`
	Labels      map[string]any            `json:"labels"`
	Lifecycle   types.ConnectionLifecycle `json:"lifecycle"`
}
type desiredConnectionProfile struct {
	Source         string               `json:"source"`
	Configuration  profileConfiguration `json:"configuration"`
	CredentialsRef string               `json:"credentialsRef,omitempty"`
	credentials    map[string]any
	// carried says the credentials were read from a profile saved under a former id: they are bound to that id on disk.
	carried bool
}
type desiredConnectionState struct {
	Version     uint32                     `json:"version"`
	Profiles    []desiredConnectionProfile `json:"profiles"`
	DisabledIDs []string                   `json:"disabledIDs"`
}

type connectionProfileSource interface {
	resourcev2.ConnectionOverlayProvider
	ListConnections(context.Context) ([]types.Connection, error)
}

func profileConfig(connection types.Connection) profileConfiguration {
	return profileConfiguration{ID: connection.ID, UID: connection.UID, Name: connection.Name, Description: connection.Description, Avatar: connection.Avatar, Data: connection.Data, Labels: connection.Labels, Lifecycle: connection.Lifecycle}
}
func (config profileConfiguration) connection() types.Connection {
	return types.Connection{ID: config.ID, UID: config.UID, Name: config.Name, Description: config.Description, Avatar: config.Avatar, Data: config.Data, Labels: config.Labels, Lifecycle: config.Lifecycle}
}
func emptyDesiredConnections() desiredConnectionState {
	return desiredConnectionState{Version: 1, Profiles: []desiredConnectionProfile{}, DisabledIDs: []string{}}
}
func (state desiredConnectionState) overlay() resourcev2.ConnectionOverlay {
	overlay := resourcev2.ConnectionOverlay{Upserts: make([]types.Connection, 0, len(state.Profiles)), DisabledIDs: state.DisabledIDs}
	for _, profile := range state.Profiles {
		connection := profile.Configuration.connection()
		connection.SetSensitiveData(profile.credentials)
		overlay.Upserts = append(overlay.Upserts, connection)
	}
	return overlay
}

func validateDesiredConnections(state desiredConnectionState) error {
	if state.Version != 1 {
		return errors.New("connection profiles: unsupported store version")
	}
	if len(state.Profiles)+len(state.DisabledIDs) > maxConnectionProfiles {
		return errors.New("connection profiles: entry limit exceeded")
	}
	for _, profile := range state.Profiles {
		if profile.Source != profileSourceManual && profile.Source != profileSourceOverride {
			return errors.New("connection profiles: invalid profile origin")
		}
		if profile.Configuration.ID == "" || !utf8.ValidString(profile.Configuration.ID) {
			return errors.New("connection profiles: invalid profile ID")
		}
	}
	return resourcev2.ValidateConnectionOverlay(state.overlay())
}

func readDesiredConnections(root *appstate.ScopedRoot) (desiredConnectionState, error) {
	if err := validateProfileCredentialDirectory(root); err != nil {
		return desiredConnectionState{}, errors.New("connection profiles: profile directory permissions are unsafe")
	}
	file, err := root.OpenFile(connectionProfileStoreName, os.O_RDONLY, 0)
	if os.IsNotExist(err) {
		return emptyDesiredConnections(), nil
	}
	if err != nil {
		return desiredConnectionState{}, err
	}
	defer func() {
		if closeErr := file.Close(); closeErr != nil {
			logging.Default().Debugw(
				context.Background(),
				"connection profile read close failed",
				"errorClass",
				telemetryutil.ErrorClass(closeErr),
			)
		}
	}()
	if err := validatePublicConnectionProfileFile(file); err != nil {
		return desiredConnectionState{}, errors.New("connection profiles: public profile permissions are unsafe")
	}
	data, err := io.ReadAll(io.LimitReader(file, maxConnectionProfileStoreBytes+1))
	if err != nil {
		return desiredConnectionState{}, err
	}
	if len(data) > maxConnectionProfileStoreBytes {
		return desiredConnectionState{}, errors.New("connection profiles: store byte limit exceeded")
	}
	if err := resourcev2.ValidateJSON(data); err != nil {
		return desiredConnectionState{}, err
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	decoder.UseNumber()
	var state desiredConnectionState
	if err := decoder.Decode(&state); err != nil {
		return desiredConnectionState{}, err
	}
	if err := validateDesiredConnections(state); err != nil {
		return desiredConnectionState{}, err
	}
	if err := hydrateProfileCredentials(root, &state); err != nil {
		return desiredConnectionState{}, err
	}
	return state, nil
}

func encodeDesiredConnections(state desiredConnectionState) ([]byte, error) {
	if err := validateDesiredConnections(state); err != nil {
		return nil, err
	}
	data, err := json.Marshal(state)
	if err != nil {
		return nil, err
	}
	if len(data) > maxConnectionProfileStoreBytes {
		return nil, errors.New("connection profiles: store byte limit exceeded")
	}
	if err := resourcev2.ValidateJSON(data); err != nil {
		return nil, err
	}
	return data, nil
}

func writeDesiredConnections(root *appstate.ScopedRoot, data []byte) error {
	committed, err := writeStoreFile(root, connectionProfileStoreName, data)
	if err != nil && committed {
		return resourcev2.NewError("RESET_REQUIRED", "Connection profile commit durability is unknown. Reload before using this connection.")
	}
	return err
}

// writeStoreFile replaces the file name of a plugin's store with data through a private temporary file and a rename, so that a
// reader sees the old content or the new and never part of either, and a crash leaves at most a temporary file nothing refers
// to. The first result says whether the rename took effect: true with an error says only that the directory entry's durability
// is unknown.
func writeStoreFile(root *appstate.ScopedRoot, name string, data []byte) (bool, error) {
	return writeStoreFileUnless(root, name, data, nil)
}

// errStoreWriteCancelled is what writeStoreFileUnless answers when its caller called the write off.
var errStoreWriteCancelled = errors.New("the write was called off before it replaced the file")

// writeStoreFileUnless is writeStoreFile that asks cancelled, once the temporary file is written and before it is renamed over the
// file, whether the write is still wanted. One that is not removes its temporary file, replaces nothing and answers
// errStoreWriteCancelled: the plugin it was for stopped while the disk was slow, and its store may be moving.
func writeStoreFileUnless(root *appstate.ScopedRoot, name string, data []byte, cancelled func() bool) (bool, error) {
	if err := utils.InitializePluginStore(root); err != nil {
		return false, err
	}
	temp := name + "." + uuid.NewString() + ".tmp"
	file, err := root.OpenFile(temp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return false, err
	}
	defer func() {
		if removeErr := root.Remove(temp); removeErr != nil && !os.IsNotExist(removeErr) {
			logging.Default().Warnw(
				context.Background(),
				"plugin store temporary cleanup failed",
				"errorClass",
				telemetryutil.ErrorClass(removeErr),
			)
		}
	}()
	if _, err := file.Write(data); err != nil {
		if closeErr := file.Close(); closeErr != nil {
			logging.Default().Debugw(
				context.Background(),
				"plugin store file close failed",
				"errorClass",
				telemetryutil.ErrorClass(closeErr),
			)
		}
		return false, err
	}
	if err := file.Sync(); err != nil {
		if closeErr := file.Close(); closeErr != nil {
			logging.Default().Debugw(
				context.Background(),
				"plugin store file close failed",
				"errorClass",
				telemetryutil.ErrorClass(closeErr),
			)
		}
		return false, err
	}
	if err := file.Close(); err != nil {
		return false, err
	}
	// The last thing before the rename: a stop says so first and then waits for the change that holds the plugin's lock, so a rename that
	// starts after the stop is called off here, and one that started before it is waited for. Only a rename already running is not.
	if cancelled != nil && cancelled() {
		return false, errStoreWriteCancelled
	}
	if err = root.Rename(temp, name); err != nil {
		return false, err
	}
	return true, syncConnectionProfileDirectory(root)
}

// Windows does not support syncing a read-only directory handle. File contents
// are synced separately; directory durability there follows filesystem semantics.
func syncConnectionProfileDirectory(root *appstate.ScopedRoot) error {
	return syncStoreDirectory(root, ".")
}

func syncStoreDirectory(root interface {
	OpenFile(string, int, os.FileMode) (*os.File, error)
}, path string) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	directory, err := root.OpenFile(path, os.O_RDONLY, 0)
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := directory.Close(); closeErr != nil {
			logging.Default().Debugw(
				context.Background(),
				"plugin store directory close failed",
				"errorClass",
				telemetryutil.ErrorClass(closeErr),
			)
		}
	}()
	return directory.Sync()
}

// connectionProfileSource answers what takes the profiles of a plugin, and whether the plugin states the former ids of
// its connections.
func (l *connectionLife) connectionProfileSource(ctx context.Context, pluginID string) (connectionProfileSource, bool, error) {
	provider, err := l.generations.getProvider(pluginID)
	if err != nil {
		return nil, false, err
	}
	features, err := l.generations.providerFeatures(ctx, pluginID, provider)
	if err != nil {
		return nil, false, err
	}
	if !features.Has(resourcev2.FeatureConnectionOverlay) {
		return nil, false, resourcev2.NewError("UNSUPPORTED", "Explicit connection profiles are not supported by this provider.")
	}
	source, ok := provider.(connectionProfileSource)
	if !ok {
		return nil, false, resourcev2.NewError("UNSUPPORTED", "Explicit connection profiles are not supported by this provider.")
	}
	l.generations.pluginsMu.RLock()
	process := l.generations.plugins[pluginID]
	l.generations.pluginsMu.RUnlock()
	if process == nil {
		return nil, false, resourcev2.NewError("RESET_REQUIRED", "Provider generation retired.")
	}
	return laidSource{connectionProfileSource: source, process: process, listing: l.profileLocks.listing}, features.Has(resourcev2.FeatureConnectionFormerIDs), nil
}

// replayConnectionProfiles is called after native discovery and before host
// auto-connect. NativeConnections is authoritative; the supplied Load result may
// already contain the SDK overlay and must never be persisted as desired state.
func (l *connectionLife) replayConnectionProfiles(ctx context.Context, pluginID string, loaded []types.Connection) ([]types.Connection, error) {
	lock, err := l.lockProfilesQuiescent(ctx, pluginID)
	if err != nil {
		return nil, err
	}
	defer lock.release()
	return l.replayConnectionProfilesLocked(ctx, pluginID, loaded)
}

// Caller holds the profile lock across native discovery and overlay replay.
func (l *connectionLife) replayConnectionProfilesLocked(ctx context.Context, pluginID string, loaded []types.Connection) ([]types.Connection, error) {
	_, generation, ctx, cleanup, err := l.generations.operationGeneration(ctx, pluginID, resourcev2.AccessRoute{Connection: ""})
	if err != nil {
		return nil, err
	}
	defer cleanup()
	root, err := l.pluginStoreFn(pluginID)
	if err != nil {
		return nil, err
	}
	state, err := readDesiredConnections(root)
	if err != nil {
		return nil, err
	}
	if err := collectProfileCredentialOrphans(root, state); err != nil {
		return nil, err
	}
	source, states, err := l.connectionProfileSource(ctx, pluginID)
	if err != nil {
		if resourcev2.ErrorCode(err) == "UNSUPPORTED" && len(state.Profiles) == 0 && len(state.DisabledIDs) == 0 {
			return loaded, nil
		}
		return nil, err
	}
	native, err := source.NativeConnections(ctx)
	if err != nil {
		return nil, err
	}
	current, err := source.ListConnections(ctx)
	if err != nil {
		return nil, err
	}
	effectiveState := claimsOfFormerIDs(native, states).resolve(state).state
	routes, retire := profileConnectionChanges(current, native, effectiveState)
	release, err := l.beginConfigurationChanges(ctx, pluginID, generation, routes, retire)
	if err != nil {
		return nil, err
	}
	if release != nil {
		defer release()
	}
	if applyErr := source.ApplyConnectionOverlay(ctx, effectiveState.overlay()); applyErr != nil {
		return nil, applyErr
	}
	return l.refreshProfileConnections(ctx, pluginID, source, generation)
}

func (l *connectionLife) refreshProfileConnections(ctx context.Context, pluginID string, source connectionProfileSource, generation *pluginState) ([]types.Connection, error) {
	// What the plugin lists itself is read on both sides of the list: a list is published with the one it was made of.
	before, err := source.NativeConnections(ctx)
	if err != nil {
		return nil, err
	}
	effective, err := source.ListConnections(ctx)
	if err != nil {
		return nil, err
	}
	native, err := source.NativeConnections(ctx)
	if err != nil {
		return nil, err
	}
	if !sameOwnConnections(before, native) {
		return nil, changedWhileRead()
	}
	// The overlay was judged on an earlier read of the list: what the plugin lists now is judged before it is published.
	judged, err := l.followWatchedClaims(ctx, pluginID, generation, native, effective)
	if err != nil {
		return nil, err
	}
	defer judged.release()
	if err = l.publishListedConnections(ctx, pluginID, generation, judged.native, judged.listed); err != nil {
		return nil, err
	}
	return judged.listed, nil
}

// legacyConnectionCandidates reads the existing mixed cache only for explicit
// review/import. Fresh matching native discoveries always suppress cached facts.
// The old cache remains byte-for-byte untouched; it is never replayed as desired.
func legacyConnectionCandidates(root *appstate.ScopedRoot, pluginID string) ([]types.Connection, error) {
	info, err := root.Stat(storeName)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if info.Size() > maxConnectionProfileStoreBytes {
		return nil, errors.New("connection profiles: legacy review cache exceeds byte limit")
	}
	state, err := loadFromLocalStore(root)
	if err != nil {
		return nil, err
	}
	return state[pluginID], nil
}

func listConnectionProfiles(claims formerClaims, stored desiredConnectionState, effective, candidates []types.Connection) []ConnectionProfile {
	resolved := claims.resolve(stored)
	state, native := resolved.state, claims.native
	profiles := make(map[string]ConnectionProfile)
	active := make(map[string]types.Connection, len(effective))
	for _, connection := range effective {
		active[connection.ID] = connection
	}
	for _, connection := range candidates {
		// What a connection claims is shown as that connection.
		if claims.moved(connection.ID) {
			continue
		}
		copy := profileConfig(connection).connection()
		profiles[connection.ID] = ConnectionProfile{ID: connection.ID, Source: "review", Connection: &copy}
	}
	for _, connection := range native {
		copy := connection
		copy.SetSensitiveData(nil)
		forWindow(&copy)
		_, exists := active[connection.ID]
		profiles[connection.ID] = ConnectionProfile{ID: connection.ID, Source: "native", Connection: &copy, Active: exists}
	}
	for _, desired := range state.Profiles {
		connection := desired.Configuration.connection()
		_, exists := active[connection.ID]
		if current, ok := active[connection.ID]; ok {
			connection = current
		}
		forWindow(&connection)
		connection.SetSensitiveData(nil)
		profiles[connection.ID] = ConnectionProfile{ID: connection.ID, Source: desired.Source, Connection: &connection, Active: exists}
	}
	for _, unclear := range resolved.unclear {
		connection := unclear.Configuration.connection()
		profiles[connection.ID] = ConnectionProfile{
			ID: connection.ID, Source: "review", Connection: &connection, Active: false, SignInAgain: false,
		}
	}
	for _, id := range state.DisabledIDs {
		profile := profiles[id]
		profile.ID = id
		profile.Source = "disabled"
		profile.Active = false
		profiles[id] = profile
	}
	result := make([]ConnectionProfile, 0, len(profiles))
	for id, profile := range profiles {
		profile.SignInAgain = resolved.signInAgain[id]
		result = append(result, profile)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].ID < result[j].ID })
	return result
}

//nolint:nonamedreturns // Deferred finishResource classifies the returned error.
func (l *connectionLife) ListConnectionProfiles(ctx context.Context, pluginID string) (_result []ConnectionProfile, retErr error) {
	ctx, end := h3StartOperation(ctx, "resource.ListConnectionProfiles", attribute.String("plugin_id", pluginID))
	defer end(&retErr)
	ctx, err := l.generations.admit(ctx, "resource.ListConnectionProfiles", invocation.Target{Provider: pluginID, Connection: "", ResourceType: "", Object: "", Action: "", Scope: nil})
	if err != nil {
		return nil, err
	}
	defer finishResource(ctx, &retErr)
	lock, err := l.profileLocks.take(ctx, pluginID)
	if err != nil {
		return nil, err
	}
	defer lock.release()
	// Listing review data must work even when initial source discovery fails.
	// It must not publish a source snapshot as effective configuration.
	root, err := l.pluginStoreFn(pluginID)
	if err != nil {
		return nil, err
	}
	state, err := readDesiredConnections(root)
	if err != nil {
		return nil, err
	}
	var native []types.Connection
	source, states, sourceErr := l.connectionProfileSource(ctx, pluginID)
	if sourceErr == nil {
		var nativeErr error
		native, nativeErr = source.NativeConnections(ctx)
		if nativeErr != nil && l.logger != nil {
			l.logger.Debugw(
				ctx,
				"native connection profiles unavailable",
				"pluginID",
				pluginID,
				"errorClass",
				telemetryutil.ErrorClass(nativeErr),
			)
		}
	} else if l.logger != nil {
		l.logger.Debugw(
			ctx,
			"connection profile source unavailable",
			"pluginID",
			pluginID,
			"errorClass",
			telemetryutil.ErrorClass(sourceErr),
		)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	l.connectionBook.connsMu.RLock()
	effective := append([]types.Connection(nil), l.connectionBook.connections[pluginID]...)
	l.connectionBook.connsMu.RUnlock()
	candidates, err := legacyConnectionCandidates(root, pluginID)
	if err != nil {
		return nil, err
	}
	return listConnectionProfiles(claimsOfFormerIDs(native, states), state, effective, candidates), nil
}

// applyDesiredConnections reports success only after both source application and
// durable host save. A failed second phase reapplies the previous desired state.
// Rollback failure is explicit unknown source state, never endpoint success.
func applyDesiredConnections(ctx context.Context, source connectionProfileSource, root *appstate.ScopedRoot, claims formerClaims, previous, next desiredConnectionState) ([]types.Connection, error) {
	data, err := encodeDesiredConnections(next)
	if err != nil {
		return nil, err
	}
	if applyErr := source.ApplyConnectionOverlay(ctx, claims.resolve(next).state.overlay()); applyErr != nil {
		if errors.Is(applyErr, context.Canceled) || errors.Is(applyErr, context.DeadlineExceeded) {
			return nil, applyErr
		}
		return nil, resourcev2.NewError("CONFLICT", "Connection profile was not applied; the source rejected the configuration.")
	}
	effective, err := source.ListConnections(ctx)
	listed := err == nil
	if listed {
		// A nonnil empty snapshot distinguishes known-empty from unknown state.
		if effective == nil {
			effective = []types.Connection{}
		}
		err = writeDesiredConnections(root, data)
	}
	if err == nil {
		return effective, nil
	}
	if listed && resourcev2.ErrorCode(err) == "RESET_REQUIRED" {
		// The pointer may already be durable. Keep both immutable credential
		// files and publish only the successfully listed source snapshot.
		return effective, err
	}
	// An owning cancellation must not prevent compensating an already-applied
	// source change. It is bounded, as the plugin's profile lock is held meanwhile.
	bound := listingTimeout
	if budget, ok := ctx.Value(listingBudgetKey{}).(*listingBudget); ok {
		bound = budget.whole
	}
	undoing, cancel := context.WithTimeout(context.WithoutCancel(ctx), bound)
	defer cancel()
	if rollback := source.ApplyConnectionOverlay(undoing, claims.resolve(previous).state.overlay()); rollback != nil {
		return nil, resourcev2.NewError("RESET_REQUIRED", "Connection profile was not applied durably and source rollback failed; actual source state is unknown. Reload before using this connection.")
	}
	return nil, resourcev2.NewError("CONFLICT", "Connection profile was not applied; the previous source configuration was restored after a host commit failure.")
}

func withoutDesiredConnection(state desiredConnectionState, id string) desiredConnectionState {
	result := emptyDesiredConnections()
	for _, profile := range state.Profiles {
		if profile.Configuration.ID != id {
			result.Profiles = append(result.Profiles, profile)
		}
	}
	for _, disabled := range state.DisabledIDs {
		if disabled != id {
			result.DisabledIDs = append(result.DisabledIDs, disabled)
		}
	}
	return result
}

//nolint:gocognit,funlen,gocyclo,cyclop,nonamedreturns // One change in its order, under the profile lock; its deferred steps observe the returned error.
func (l *connectionLife) changeConnectionProfile(ctx context.Context, pluginID, id, operation string, connection *types.Connection, credentials *ConnectionProfileCredentials) (_result ConnectionProfileResult, retErr error) {
	// Every change of a connection's profile (a save, an import, a reset, a removal) drops what the host last knew of it: that is
	// about a connection that was configured otherwise, or is gone. The plugin's file is read before any lock is taken.
	lastKnown := l.connectionMetadata.lastKnownOf(pluginID)
	defer l.inventorySubscriptions.notifyInventory()
	// The name and the look of a connection that is removed go once the profile lock is let go (deferred calls run in reverse order), so that a disk
	// that is slow does not hold up the profile changes of the plugin. The removal is recorded before, under the lock, in no time.
	flushNames := false
	defer func() {
		if flushNames {
			l.connectionBook.identities.flush(pluginID)
		}
	}()
	// The credentials a removed connection was bound to are let go the same way, for the same reason: the host's credential records
	// are a store of their own, and the removal is made whatever becomes of them.
	var forgetBindings func()
	defer func() {
		if forgetBindings != nil {
			forgetBindings()
		}
	}()
	// What others in the host keep of a removed connection is written once the lock is let go, and before the credential cleanup, which may wait for a person.
	var writeRemoval func() error
	defer func() {
		if writeRemoval == nil {
			return
		}
		if err := writeRemoval(); err != nil && retErr == nil {
			retErr = resourcev2.NewError("RESET_REQUIRED", "Connection profile changed but what was shared about it could not be removed from the disk. The host tries again.")
		}
	}()
	if id == "" || !utf8.ValidString(id) {
		return ConnectionProfileResult{}, resourcev2.NewError("INVALID_REQUEST", "An explicit UTF-8 connection ID is required.")
	}
	l.catalogs.retireConnectionCalls(pluginID, id)
	lock, err := l.lockProfilesQuiescent(ctx, pluginID)
	if err != nil {
		return ConnectionProfileResult{}, err
	}
	defer lock.release()
	ctx = l.profileLocks.budgeted(ctx)
	_, generation, ctx, cleanup, err := l.generations.operationGeneration(ctx, pluginID, resourcev2.AccessRoute{Connection: id})
	if err != nil {
		return ConnectionProfileResult{}, err
	}
	defer cleanup()
	source, states, err := l.connectionProfileSource(ctx, pluginID)
	if err != nil {
		return ConnectionProfileResult{}, err
	}
	root, err := l.pluginStoreFn(pluginID)
	if err != nil {
		return ConnectionProfileResult{}, err
	}
	previous, err := readDesiredConnections(root)
	if err != nil {
		return ConnectionProfileResult{}, err
	}
	native, err := source.NativeConnections(ctx)
	if err != nil {
		return ConnectionProfileResult{}, err
	}
	claims := claimsOfFormerIDs(native, states)
	resolved := claims.resolve(previous)
	next := withoutDesiredConnection(previous, id)
	origin := profileSourceManual
	known := false
	for _, item := range native {
		if item.ID == id {
			origin = profileSourceOverride
			known = true
			break
		}
	}
	for _, profile := range previous.Profiles {
		if profile.Configuration.ID == id {
			origin = profile.Source
			known = true
			break
		}
	}
	for _, disabled := range previous.DisabledIDs {
		if disabled == id {
			origin = profileSourceOverride
			known = true
			break
		}
	}
	if operation == "import" {
		if claims.moved(id) {
			return ConnectionProfileResult{}, resourcev2.NewError("INVALID_REQUEST", "A listed connection was called this before; review that connection instead.")
		}
		for _, profile := range previous.Profiles {
			if profile.Configuration.ID == id {
				return ConnectionProfileResult{}, resourcev2.NewError("INVALID_REQUEST", "This connection already has explicit desired configuration.")
			}
		}
		for _, disabled := range previous.DisabledIDs {
			if disabled == id {
				return ConnectionProfileResult{}, resourcev2.NewError("INVALID_REQUEST", "Restore this disabled connection instead of importing cached configuration.")
			}
		}
		candidates, err := legacyConnectionCandidates(root, pluginID)
		if err != nil {
			return ConnectionProfileResult{}, err
		}
		for _, candidate := range candidates {
			if candidate.ID == id {
				copy := candidate
				connection = &copy
				break
			}
		}
		if connection == nil {
			return ConnectionProfileResult{}, resourcev2.NewError("NOT_FOUND", "No inactive connection review candidate has this ID.")
		}
		for _, current := range native {
			if current.ID == id {
				return ConnectionProfileResult{}, resourcev2.NewError("INVALID_REQUEST", "Fresh native discovery already owns this connection ID; review the native configuration instead.")
			}
		}
	}
	committed := false
	switch operation {
	case "save", "import":
		if connection == nil {
			return ConnectionProfileResult{}, resourcev2.NewError("INVALID_REQUEST", "Connection configuration is required.")
		}
		// A removed connection is laid over nothing, and its own entry still holds its sign-in: that entry is looked at first.
		priors := resolved.state
		priors.Profiles = nil
		for _, profile := range previous.Profiles {
			if profile.Configuration.ID == id {
				priors.Profiles = append(priors.Profiles, profile)
			}
		}
		priors.Profiles = append(priors.Profiles, resolved.state.Profiles...)
		profile, prepareErr := prepareProfileCredentials(root, priors, origin, *connection, credentials)
		if prepareErr != nil {
			if errors.Is(prepareErr, errPrivateFileLeft) && l.logger != nil {
				l.logger.Warnw(ctx, "connection profile save left a private file behind", "pluginID", pluginID)
			}
			return ConnectionProfileResult{}, prepareErr
		}
		next = claims.lift(next, id)
		next.Profiles = append(next.Profiles, profile)
		if profile.CredentialsRef != "" {
			defer func() {
				if !committed && resourcev2.ErrorCode(retErr) != "RESET_REQUIRED" {
					if cleanupErr := removeUnreferencedProfileCredentials(root, previous, next); cleanupErr != nil {
						retErr = cleanupErr
					}
				}
			}()
		}
	case "remove":
		if origin == profileSourceOverride {
			next.DisabledIDs = append(next.DisabledIDs, id)
		} else {
			found := false
			for _, profile := range previous.Profiles {
				if profile.Configuration.ID == id {
					found = true
					break
				}
			}
			if !found {
				return ConnectionProfileResult{}, resourcev2.NewError("NOT_FOUND", "No native or owned connection profile has this ID.")
			}
		}
	case "reset":
		if !known {
			return ConnectionProfileResult{}, resourcev2.NewError("NOT_FOUND", "No native or desired connection profile has this ID.")
		}
		next = claims.release(next, id)
	default:
		return ConnectionProfileResult{}, resourcev2.NewError("INVALID_REQUEST", "Unknown connection profile operation.")
	}
	current, err := source.ListConnections(ctx)
	if err != nil {
		return ConnectionProfileResult{}, err
	}
	routes, retire := profileConnectionChanges(current, native, claims.resolve(next).state)
	held := slices.Clone(l.connectionBook.getConnections(pluginID))
	// The change takes them out of the list, which forgets why.
	refused, removals := l.refusedOf(pluginID, retire), l.comebacks.removalsOf(pluginID)
	release, err := l.beginConfigurationChanges(ctx, pluginID, generation, routes, retire)
	if err != nil {
		return ConnectionProfileResult{}, err
	}
	if release != nil {
		defer release()
	}
	effective, err := applyDesiredConnections(ctx, source, root, claims, previous, next)
	if err != nil {
		// Whatever became of the change: nobody signed in, and the plugin may list the connection now or later.
		l.comebacks.unlessRemoved(pluginID, removals, func() {
			for _, connection := range held {
				if was, isRefused := refused[connection.ID]; isRefused {
					l.connectionBook.setRefusal(pluginID, connection, was.failure)
				}
			}
		})
		// The plugin has the configuration it had, so the host lists what it listed. A caller that gave up while the plugin
		// did not answer heard nothing: what the change retired is put back too.
		if resourcev2.ErrorCode(err) == applyConflictCode || ctx.Err() != nil {
			l.settleFailedList(pluginID, generation, true, held, current)
			for id, was := range refused {
				l.connectionBook.healthPutBack(pluginID, id, was.checks)
			}
			defer l.connectionBook.emitConnectionSync(pluginID)
		}
		if effective != nil && resourcev2.ErrorCode(err) == "RESET_REQUIRED" {
			// Host durability is uncertain, but the listed source state is known.
			// Preserve the original reset error even if publication also fails.
			if publishErr := l.publishListedConnections(
				context.WithoutCancel(ctx),
				pluginID,
				generation,
				native,
				effective,
			); publishErr != nil && l.logger != nil {
				l.logger.Warnw(
					ctx,
					"connection profile publication failed after reset",
					"pluginID",
					pluginID,
					"errorClass",
					telemetryutil.ErrorClass(publishErr),
				)
			}
		}
		return ConnectionProfileResult{}, err
	}
	committed = true
	lastKnown.forget(id)
	if slices.Contains(retire, id) {
		// What was refused is what it connected with before. The list does not show a new token: a plugin keeps private data to itself.
		l.connectionBook.forgetRefusal(pluginID, id)
	}
	if operation == "remove" {
		// The removal is recorded for the connection's name and look now, whatever becomes of the publication and of the credential cleanup below.
		// A rename of the connection once it is back does the removal first and keeps its own name; one that looked at the list before
		// the change began does not outrank the removal.
		l.connectionBook.identities.forget(pluginID, id, claims)
		flushNames = true
		forgetBindings = l.forgettingCredentialBindings(ctx, pluginID, id)
	}
	listedUnder := func(connections []types.Connection) bool {
		return slices.ContainsFunc(connections, func(connection types.Connection) bool { return connection.ID == id })
	}
	// Told under the lock: a connection that is made under the id from here on is another one.
	if operation == "remove" || operation == "reset" && !listedUnder(native) && !listedUnder(effective) {
		writes := make([]func() error, len(l.connectionRemovedHooks))
		for i, removed := range l.connectionRemovedHooks {
			writes[i] = removed(pluginID, id)
		}
		eraseChecks := l.checks().connectionRemoved(pluginID, id)
		writeRemoval = func() error {
			eraseChecks()
			var failed error
			for _, write := range writes {
				failed = errors.Join(failed, write())
			}
			return failed
		}
	}
	if err = l.publishListedConnections(context.WithoutCancel(ctx), pluginID, generation, native, effective); err != nil {
		return ConnectionProfileResult{}, err
	}
	if err := removeUnreferencedProfileCredentials(root, next, previous); err != nil {
		return ConnectionProfileResult{}, err
	}
	result := ConnectionProfile{ID: id, Source: "absent", Active: false}
	for _, profile := range listConnectionProfiles(claims, next, effective, nil) {
		if profile.ID == id {
			result = profile
			break
		}
	}
	return ConnectionProfileResult{Applied: true, Profile: result}, nil
}

//nolint:nonamedreturns // Deferred finishResource classifies the returned error.
func (l *connectionLife) SaveConnectionProfile(ctx context.Context, pluginID string, connection types.Connection, credentials *ConnectionProfileCredentials) (_result ConnectionProfileResult, retErr error) {
	ctx, end := h3StartOperation(
		ctx,
		"resource.SaveConnectionProfile",
		attribute.String("plugin_id", pluginID),
		telemetryutil.ConnectionID(connection.ID),
	)
	defer end(&retErr)
	ctx, err := l.generations.admit(ctx, "resource.SaveConnectionProfile", invocation.Target{Provider: pluginID, Connection: connection.ID, ResourceType: "", Object: "", Action: "", Scope: nil})
	if err != nil {
		return _result, err
	}
	defer finishResource(ctx, &retErr)
	return l.changeConnectionProfile(ctx, pluginID, connection.ID, "save", &connection, credentials)
}

//nolint:nonamedreturns // Deferred finishResource classifies the returned error.
func (l *connectionLife) ImportConnectionProfile(ctx context.Context, pluginID, connectionID string) (_result ConnectionProfileResult, retErr error) {
	ctx, end := h3StartOperation(
		ctx,
		"resource.ImportConnectionProfile",
		attribute.String("plugin_id", pluginID),
		telemetryutil.ConnectionID(connectionID),
	)
	defer end(&retErr)
	ctx, err := l.generations.admit(ctx, "resource.ImportConnectionProfile", invocation.Target{Provider: pluginID, Connection: connectionID, ResourceType: "", Object: "", Action: "", Scope: nil})
	if err != nil {
		return _result, err
	}
	defer finishResource(ctx, &retErr)
	return l.changeConnectionProfile(ctx, pluginID, connectionID, "import", nil, nil)
}

//nolint:nonamedreturns // Deferred finishResource classifies the returned error.
func (l *connectionLife) ResetConnectionProfile(ctx context.Context, pluginID, connectionID string) (_result ConnectionProfileResult, retErr error) {
	ctx, end := h3StartOperation(
		ctx,
		"resource.ResetConnectionProfile",
		attribute.String("plugin_id", pluginID),
		telemetryutil.ConnectionID(connectionID),
	)
	defer end(&retErr)
	ctx, err := l.generations.admit(ctx, "resource.ResetConnectionProfile", invocation.Target{Provider: pluginID, Connection: connectionID, ResourceType: "", Object: "", Action: "", Scope: nil})
	if err != nil {
		return _result, err
	}
	defer finishResource(ctx, &retErr)
	return l.changeConnectionProfile(ctx, pluginID, connectionID, "reset", nil, nil)
}

//nolint:nonamedreturns // Deferred finishResource classifies the returned error.
func (l *connectionLife) RemoveConnection(ctx context.Context, pluginID, connectionID string) (retErr error) {
	ctx, end := h3StartOperation(
		ctx,
		"resource.RemoveConnection",
		attribute.String("plugin_id", pluginID),
		telemetryutil.ConnectionID(connectionID),
	)
	defer end(&retErr)
	ctx, err := l.generations.admit(ctx, "resource.RemoveConnection", invocation.Target{Provider: pluginID, Connection: connectionID, ResourceType: "", Object: "", Action: "", Scope: nil})
	if err != nil {
		return err
	}
	defer finishResource(ctx, &retErr)
	// The name a window says of the connection is read before the removal takes it out of the list: the record keeps it for the history the connection leaves.
	recording, name := l.recording(), l.connectionBook.connectionNameOf(pluginID, connectionID)
	recording.connectionRemoving(pluginID, connectionID)
	result, err := l.changeConnectionProfile(ctx, pluginID, connectionID, "remove", nil, nil)
	// An error beside a removal that was made says what of its cleanup is left.
	if err != nil && !result.Applied {
		recording.connectionKept(pluginID, connectionID)
		return err
	}
	l.ReleaseConnection(pluginID, connectionID)
	l.connectionBook.forgetRefusal(pluginID, connectionID)
	l.cameBack(pluginID, connectionID)
	recording.connectionRemoved(pluginID, connectionID, name)
	return err
}
