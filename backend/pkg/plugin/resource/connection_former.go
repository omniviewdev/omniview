package resource

import (
	"bytes"
	"context"
	"encoding/json"
	"maps"
	"reflect"
	"slices"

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

// remove disables what was removed, and every connection that claims a removed id and has nothing of its own saved.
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
// labels and the rest, is as saved. The sign-in comes only where the connection says nothing that the saved
// configuration does not: see sameTarget.
func readFor(saved desiredConnectionProfile, connection types.Connection) desiredConnectionProfile {
	read := desiredConnectionProfile{
		Source: saved.Source, Configuration: saved.Configuration, CredentialsRef: "", credentials: nil, carried: false,
	}
	read.Configuration.ID = connection.ID
	read.Configuration.Data = overlaid(saved.Configuration.Data, connection.Data)
	read.Configuration.Labels = overlaid(connection.Labels, saved.Configuration.Labels)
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

// sameTarget says that a sign-in saved with the data saved may be given to a connection with the data listed. Anybody who
// writes the plugin's configuration can claim a former id, and whatever its data says beyond the saved data, a proxy or
// another server, would be where the sign-in goes: so every key it has must be saved, with the same value.
func sameTarget(saved, listed map[string]any) bool {
	for key, value := range listed {
		held, ok := saved[key]
		if !ok {
			return false
		}
		// The saved values were read from a file and keep their numbers as written; compare what each encodes to.
		a, errA := json.Marshal(value)
		b, errB := json.Marshal(held)
		if errA != nil || errB != nil || !bytes.Equal(a, b) {
			return false
		}
	}
	return true
}

// followWatchedClaims reads the saved profiles again for the connections a watched plugin lists itself now: one that
// appears, or goes, changes who claims a former id. Where that changes what is laid over the plugin's list, it is applied
// before anything of the new list is published or started, and the list is read again. The caller holds profilesMu, and
// runs the release it is given after the publication. listed is answered as it is where nothing changes.
func (c *controller) followWatchedClaims(
	ctx context.Context, pluginID string, generation *pluginState, native, listed []types.Connection,
) ([]types.Connection, func(), error) {
	c.pluginsMu.RLock()
	states, overlays := c.statesFormerIDsLocked(pluginID)
	c.pluginsMu.RUnlock()
	// A list of the plugin's own that could not be read says nothing about claims: what is in force stays.
	if !states || !overlays || native == nil {
		return listed, nil, nil
	}
	root, err := c.pluginStoreFn(pluginID)
	if err != nil {
		return nil, nil, err
	}
	state, err := readDesiredConnections(root)
	if err != nil {
		return nil, nil, err
	}
	now := claimsOfFormerIDs(native, true).resolve(state).state
	if reflect.DeepEqual(now.overlay(), claimsOfFormerIDs(c.profileNative[pluginID], true).resolve(state).state.overlay()) {
		return listed, nil, nil
	}
	source, _, err := c.connectionProfileSource(ctx, pluginID)
	if err != nil {
		return nil, nil, err
	}
	routes, retire := profileConnectionChanges(listed, native, now)
	release, err := c.beginConfigurationChanges(ctx, pluginID, generation, routes, retire)
	if err != nil {
		return nil, nil, err
	}
	applied := false
	defer func() {
		if !applied && release != nil {
			release()
		}
	}()
	if err = source.ApplyConnectionOverlay(ctx, now.overlay()); err != nil {
		return nil, nil, err
	}
	listed, err = source.ListConnections(ctx)
	if err != nil {
		return nil, nil, err
	}
	applied = true
	return listed, release, nil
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

// lift is the stored state without the removals the connection id inherits, for a change that lists it again. Each
// removal is written for every other connection that claims the removed id, so that it stays theirs.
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
