package resource

import (
	"bytes"
	"context"
	"encoding/json"
	"maps"
	"reflect"
	"slices"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

// A plugin that gives a connection another id says what it was called before. What a person saved stays in the file
// under the id it was saved for, where an earlier release reads it, and is read as that of the one connection that claims
// the id. Nothing is written for it until the person changes that connection.

// formerClaims is which of the connections a plugin lists itself claim which former ids.
type formerClaims struct {
	native []types.Connection
	// by holds, for each former id, the connections that claim it, each once. A connection's own id is no claim.
	by     map[string][]string
	listed map[string]bool
}

// claimsOfFormerIDs reads the claims of the plugin's own connections. A plugin that does not state its former ids has none.
func claimsOfFormerIDs(native []types.Connection, states bool) formerClaims {
	claims := formerClaims{native: native, by: map[string][]string{}, listed: make(map[string]bool, len(native))}
	for _, connection := range native {
		claims.listed[connection.ID] = true
	}
	if !states {
		return claims
	}
	for _, connection := range native {
		for _, former := range connection.FormerIDs {
			if former != connection.ID && !slices.Contains(claims.by[former], connection.ID) {
				claims.by[former] = append(claims.by[former], connection.ID)
			}
		}
	}
	return claims
}

// moved says that id is one that no connection has now and that some connection claims: what is saved under it is read as
// that connection's. An id that is listed now stays its own.
func (claims formerClaims) moved(id string) bool { return !claims.listed[id] && len(claims.by[id]) > 0 }

// sole is the connection that alone claims the id that moved, or "".
func (claims formerClaims) sole(id string) string {
	if claims.listed[id] || len(claims.by[id]) != 1 {
		return ""
	}
	return claims.by[id][0]
}

// resolvedConnections is what the saved profiles of a plugin say of the connections it lists now.
type resolvedConnections struct {
	// state is what is laid over the plugin's list. It is never written.
	state desiredConnectionState
	// unclear are the saved profiles that more than one connection claims: none gets them.
	unclear []desiredConnectionProfile
	// signInAgain are the connections that a saved sign-in was not carried to.
	signInAgain map[string]bool
}

// resolve reads the saved state for the connections that are listed. What is saved for a connection's own id wins over
// what is saved for a former one, but for a removal: a removed former id removes every claimer, also one that has its own
// entry, because a change that is saved under an id takes the removal of its former ids with it (lift), so a removal
// beside such an entry was made later, by an earlier release. A profile is read for the claimer only if no other claims
// its id.
func (claims formerClaims) resolve(stored desiredConnectionState) resolvedConnections {
	resolved := resolvedConnections{state: emptyDesiredConnections(), unclear: nil, signInAgain: map[string]bool{}}
	own := make(map[string]bool, len(stored.Profiles)+len(stored.DisabledIDs))
	moved := claims.keepOwn(stored, &resolved, own)
	claims.remove(stored, &resolved)
	claims.follow(moved, &resolved, own)
	claims.signIns(stored, &resolved)
	return resolved
}

// keepOwn takes the profiles that stay as they were saved, and answers those to be read for a claimer, by the id they
// were saved for. own gets every id that something is saved for.
func (claims formerClaims) keepOwn(
	stored desiredConnectionState, resolved *resolvedConnections, own map[string]bool,
) []desiredConnectionProfile {
	var moved []desiredConnectionProfile
	for _, profile := range stored.Profiles {
		id := profile.Configuration.ID
		own[id] = true
		// A connection a person added is its own, whatever claims its id.
		if profile.Source == profileSourceOverride && claims.moved(id) {
			moved = append(moved, profile)
			if len(claims.by[id]) > 1 {
				resolved.unclear = append(resolved.unclear, profile)
			}
			continue
		}
		resolved.state.Profiles = append(resolved.state.Profiles, profile)
	}
	return moved
}

// remove disables what was removed, and every connection that claims a removed id, and lays nothing saved over either.
func (claims formerClaims) remove(stored desiredConnectionState, resolved *resolvedConnections) {
	for _, id := range stored.DisabledIDs {
		if !claims.moved(id) {
			resolved.state.DisabledIDs = append(resolved.state.DisabledIDs, id)
		}
	}
	for _, id := range stored.DisabledIDs {
		if !claims.moved(id) {
			continue
		}
		for _, claimer := range claims.by[id] {
			if !slices.Contains(resolved.state.DisabledIDs, claimer) {
				resolved.state.DisabledIDs = append(resolved.state.DisabledIDs, claimer)
			}
		}
	}
	// What is saved for a removed connection is not laid over the list: an entry laid over it would list it.
	resolved.state.Profiles = slices.DeleteFunc(resolved.state.Profiles, func(profile desiredConnectionProfile) bool {
		return slices.Contains(resolved.state.DisabledIDs, profile.Configuration.ID)
	})
}

// follow reads each moved profile for the one connection that claims its id, unless that one has its own. Of two that one
// connection claims, the one saved last is read: a change appends its entry.
func (claims formerClaims) follow(moved []desiredConnectionProfile, resolved *resolvedConnections, own map[string]bool) {
	for _, connection := range claims.native {
		if own[connection.ID] || slices.Contains(resolved.state.DisabledIDs, connection.ID) {
			continue
		}
		for _, profile := range slices.Backward(moved) {
			if claims.sole(profile.Configuration.ID) == connection.ID {
				resolved.state.Profiles = append(resolved.state.Profiles, readFor(profile, connection))
				break
			}
		}
	}
}

// signIns names the connections that have no sign-in and no entry of their own although a sign-in is saved under an id
// only they claim.
func (claims formerClaims) signIns(stored desiredConnectionState, resolved *resolvedConnections) {
	for _, profile := range stored.Profiles {
		claimer := claims.sole(profile.Configuration.ID)
		if claimer == "" || profile.Source != profileSourceOverride || len(profile.credentials) == 0 ||
			slices.Contains(resolved.state.DisabledIDs, claimer) ||
			slices.ContainsFunc(stored.Profiles, func(own desiredConnectionProfile) bool { return own.Configuration.ID == claimer }) {
			continue
		}
		has := slices.ContainsFunc(resolved.state.Profiles, func(effective desiredConnectionProfile) bool {
			return effective.Configuration.ID == claimer && len(effective.credentials) > 0
		})
		if !has {
			resolved.signInAgain[claimer] = true
		}
	}
}

// readFor is the saved profile as the one of the connection that claims its id. The data says where the connection goes,
// so what the claimer says stays and the saved data only adds what it does not say; what a person chose, the name, the
// labels and the rest, is as saved. Two things act without a person and come only with their target: auto-connect, where
// no data that both say differs (see agrees), and the sign-in, where the connection says nothing that the saved
// configuration does not (see sameTarget). Anybody who writes the plugin's configuration can claim a former id.
func readFor(saved desiredConnectionProfile, connection types.Connection) desiredConnectionProfile {
	read := desiredConnectionProfile{
		Source: saved.Source, Configuration: saved.Configuration, CredentialsRef: "", credentials: nil, carried: false,
	}
	read.Configuration.ID = connection.ID
	read.Configuration.Data = overlaid(saved.Configuration.Data, connection.Data)
	read.Configuration.Labels = overlaid(connection.Labels, saved.Configuration.Labels)
	if !agrees(saved.Configuration.Data, connection.Data) {
		read.Configuration.Lifecycle = connection.Lifecycle
	}
	// A sign-in that a person cleared is saved as an empty one, which keeps the plugin's own from being used: it goes
	// with the entry wherever that is read.
	cleared := saved.credentials != nil && len(saved.credentials) == 0
	if cleared || len(saved.credentials) > 0 && sameTarget(saved.Configuration.Data, connection.Data) {
		read.credentials, read.carried = saved.credentials, true
	}
	return read
}

func overlaid(under, over map[string]any) map[string]any {
	if under == nil {
		return over
	}
	merged := maps.Clone(under)
	maps.Copy(merged, over)
	return merged
}

// sameTarget says that a sign-in saved with the data saved may be given to a connection with the data listed: whatever
// the listed data says beyond the saved data, a proxy or another server, would be where the sign-in goes, so every key it
// has must be saved, with the same value.
func sameTarget(saved, listed map[string]any) bool {
	for key, value := range listed {
		held, ok := saved[key]
		if !ok || !sameValue(value, held) {
			return false
		}
	}
	return true
}

// agrees says that no key which both the saved data and the listed data have differs, and that listed data which says
// anything shares a key with the saved data. A plugin update that only adds to what it says of a connection keeps
// agreeing with what was saved for it.
func agrees(saved, listed map[string]any) bool {
	shared := false
	for key, value := range listed {
		held, ok := saved[key]
		if ok && !sameValue(value, held) {
			return false
		}
		shared = shared || ok
	}
	return shared || len(listed) == 0
}

// sameValue compares a listed value with a saved one by what each encodes to: a saved value was read from a file and
// keeps its numbers as written.
func sameValue(listed, saved any) bool {
	a, errA := json.Marshal(listed)
	b, errB := json.Marshal(saved)
	return errA == nil && errB == nil && bytes.Equal(a, b)
}

// laidSource is the source of a plugin's profiles that keeps the overlay last applied to it: what the plugin's list holds
// now, whatever was read of the list since. The caller of an apply holds the plugin's profile lock. What the plugin lists is
// waited for as every listing is (profileLocks.listing).
type laidSource struct {
	connectionProfileSource
	process *pluginState
	listing func(context.Context, func(context.Context) ([]types.Connection, error)) ([]types.Connection, error)
}

func (s laidSource) ListConnections(ctx context.Context) ([]types.Connection, error) {
	return s.listing(ctx, s.connectionProfileSource.ListConnections)
}

func (s laidSource) NativeConnections(ctx context.Context) ([]types.Connection, error) {
	return s.listing(ctx, s.connectionProfileSource.NativeConnections)
}

func (s laidSource) ApplyConnectionOverlay(ctx context.Context, overlay resourcev2.ConnectionOverlay) error {
	// Taken first: a source may write into what it is given.
	asked := resourcev2.ConnectionOverlay{Upserts: slices.Clone(overlay.Upserts), DisabledIDs: slices.Clone(overlay.DisabledIDs)}
	err := s.connectionProfileSource.ApplyConnectionOverlay(ctx, overlay)
	if err != nil {
		// What the source holds now is not known.
		s.process.laid = nil
		return err
	}
	s.process.laid = &asked
	return nil
}

// maxJudgements is how often the saved profiles are laid over a list that changes while they are, before the list is
// left for the next change.
const maxJudgements = 4

// judgedConnections is what a plugin lists once its saved profiles are laid over it: what it lists itself, by whose claims
// they were read, the list with them on it, and what to let go once both are published.
type judgedConnections struct {
	native, listed []types.Connection
	releases       []func()
}

func (j *judgedConnections) release() {
	for _, one := range slices.Backward(j.releases) {
		one()
	}
}

// followWatchedClaims reads the saved profiles again for the connections a plugin lists itself now: one that appears, or
// goes, changes who claims a former id. Where that is not what was last laid over the plugin's list, it is applied before
// anything of the new list is published or started, and both lists are read again until the one that was judged is the
// one the plugin lists. The caller holds the profile lock, and releases what it is given after the publication of the lists.
// Where nothing changes they are answered as they are.
func (l *connectionLife) followWatchedClaims(
	ctx context.Context, pluginID string, generation *pluginState, native, listed []types.Connection,
) (judgedConnections, error) {
	judged := judgedConnections{native: native, listed: listed, releases: nil}
	l.generations.pluginsMu.RLock()
	states, overlays := l.generations.statesFormerIDsLocked(pluginID)
	l.generations.pluginsMu.RUnlock()
	// A list of the plugin's own that could not be read says nothing about claims: what is in force stays.
	if !states || !overlays || native == nil {
		return judged, nil
	}
	root, err := l.pluginStoreFn(pluginID)
	if err != nil {
		return judged, err
	}
	state, err := readDesiredConnections(root)
	if err != nil {
		return judged, err
	}
	for range maxJudgements {
		now := claimsOfFormerIDs(judged.native, true).resolve(state).state
		if generation.laid != nil && reflect.DeepEqual(now.overlay(), *generation.laid) {
			return judged, nil
		}
		if layErr := l.layOverList(ctx, pluginID, generation, &judged, now); layErr != nil {
			judged.release()
			return judgedConnections{native: nil, listed: nil, releases: nil}, layErr
		}
	}
	judged.release()
	return judgedConnections{native: nil, listed: nil, releases: nil},
		resourcev2.NewError("RESET_REQUIRED", "The connections changed while their saved settings were applied.")
}

// sameOwnConnections says that two reads of what a plugin lists itself say the same of what the host judges: the
// connections, what each was called before and where each goes. The order a plugin lists them in is its own.
func sameOwnConnections(a, b []types.Connection) bool {
	if len(a) != len(b) {
		return false
	}
	byID := make(map[string]types.Connection, len(a))
	for _, connection := range a {
		byID[connection.ID] = connection
	}
	for _, connection := range b {
		other, listed := byID[connection.ID]
		if !listed || !slices.Equal(other.FormerIDs, connection.FormerIDs) || !reflect.DeepEqual(other.Data, connection.Data) {
			return false
		}
	}
	return true
}

// changedWhileRead is the failure of a list that the plugin changed while the host read it: the next change is judged.
func changedWhileRead() error {
	return resourcev2.NewError("RESET_REQUIRED", "The connections changed while they were read.")
}

// layOverList applies the state now to the plugin's list and reads it again, between two reads of what the plugin lists
// itself. Where those cannot be read, or differ, what it lists now was judged by nobody: that fails, and what is
// published stays.
func (l *connectionLife) layOverList(
	ctx context.Context, pluginID string, generation *pluginState, judged *judgedConnections, now desiredConnectionState,
) error {
	source, _, err := l.connectionProfileSource(ctx, pluginID)
	if err != nil {
		return err
	}
	routes, retire := profileConnectionChanges(judged.listed, judged.native, now)
	release, err := l.beginConfigurationChanges(ctx, pluginID, generation, routes, retire)
	if err != nil {
		return err
	}
	if release != nil {
		judged.releases = append(judged.releases, release)
	}
	if err = source.ApplyConnectionOverlay(ctx, now.overlay()); err != nil {
		return err
	}
	before, err := source.NativeConnections(ctx)
	if err != nil {
		return err
	}
	if judged.listed, err = source.ListConnections(ctx); err != nil {
		return err
	}
	if judged.native, err = source.NativeConnections(ctx); err != nil {
		return err
	}
	if !sameOwnConnections(before, judged.native) {
		return changedWhileRead()
	}
	return nil
}

// release is the stored state with nothing saved under a former id left to stand for the connection id, for a reset that
// asks for the connection as the plugin lists it. It drops the entry, and with it the private file, of an id that only
// this connection claims, also where that other connection is only absent for now.
func (claims formerClaims) release(stored desiredConnectionState, id string) desiredConnectionState {
	released := claims.lift(stored, id)
	released.Profiles = slices.DeleteFunc(released.Profiles, func(profile desiredConnectionProfile) bool {
		return profile.Source == profileSourceOverride && claims.sole(profile.Configuration.ID) == id
	})
	return released
}

// lift is the stored state without the removals the connection id inherits, for a change that lists it again, a reset or
// a save that restores it. Each removal is written for every other connection that claims the removed id, so that it
// stays theirs. The removed id itself keeps none: a connection that is only absent for now under that id is listed again
// when it returns.
func (claims formerClaims) lift(stored desiredConnectionState, id string) desiredConnectionState {
	lifted := emptyDesiredConnections()
	lifted.Profiles = append(lifted.Profiles, stored.Profiles...)
	var others []string
	for _, disabled := range stored.DisabledIDs {
		if !claims.moved(disabled) || !slices.Contains(claims.by[disabled], id) {
			lifted.DisabledIDs = append(lifted.DisabledIDs, disabled)
			continue
		}
		others = append(others, claims.by[disabled]...)
	}
	for _, other := range others {
		if other != id && !slices.Contains(lifted.DisabledIDs, other) {
			lifted.DisabledIDs = append(lifted.DisabledIDs, other)
		}
	}
	return lifted
}
