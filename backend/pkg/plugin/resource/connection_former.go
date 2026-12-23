package resource

import (
	"bytes"
	"encoding/json"
	"maps"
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
// what is saved for a former one. A removed id removes every claimer. A profile is read for the claimer only if no other
// claims its id.
func (claims formerClaims) resolve(stored desiredConnectionState) resolvedConnections {
	resolved := resolvedConnections{state: emptyDesiredConnections(), unclear: nil, signInAgain: map[string]bool{}}
	own := make(map[string]bool, len(stored.Profiles)+len(stored.DisabledIDs))
	moved := claims.keepOwn(stored, &resolved, own)
	claims.remove(stored, &resolved, own)
	claims.follow(moved, &resolved, own)
	claims.signIns(stored, &resolved)
	return resolved
}

// keepOwn takes the profiles that stay as they were saved, and answers those to be read for a claimer, by the id they
// were saved for. own gets every id that something is saved for.
func (claims formerClaims) keepOwn(
	stored desiredConnectionState, resolved *resolvedConnections, own map[string]bool,
) map[string]desiredConnectionProfile {
	moved := map[string]desiredConnectionProfile{}
	for _, profile := range stored.Profiles {
		id := profile.Configuration.ID
		own[id] = true
		// A connection a person added is its own, whatever claims its id.
		if profile.Source == profileSourceOverride && claims.moved(id) {
			moved[id] = profile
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
func (claims formerClaims) remove(stored desiredConnectionState, resolved *resolvedConnections, own map[string]bool) {
	for _, id := range stored.DisabledIDs {
		own[id] = true
		if !claims.moved(id) {
			resolved.state.DisabledIDs = append(resolved.state.DisabledIDs, id)
		}
	}
	for _, id := range stored.DisabledIDs {
		for _, claimer := range claims.by[id] {
			if !own[claimer] && !slices.Contains(resolved.state.DisabledIDs, claimer) {
				resolved.state.DisabledIDs = append(resolved.state.DisabledIDs, claimer)
			}
		}
	}
}

// follow reads each moved profile for the one connection that claims its id, unless that one has its own.
func (claims formerClaims) follow(moved map[string]desiredConnectionProfile, resolved *resolvedConnections, own map[string]bool) {
	for _, connection := range claims.native {
		if own[connection.ID] || slices.Contains(resolved.state.DisabledIDs, connection.ID) {
			continue
		}
		for _, former := range connection.FormerIDs {
			profile, ok := moved[former]
			if !ok || claims.sole(former) != connection.ID {
				continue
			}
			resolved.state.Profiles = append(resolved.state.Profiles, readFor(profile, connection))
			break
		}
	}
}

// signIns names the connections that have no sign-in although one is saved under an id only they claim.
func (claims formerClaims) signIns(stored desiredConnectionState, resolved *resolvedConnections) {
	for _, profile := range stored.Profiles {
		claimer := claims.sole(profile.Configuration.ID)
		if claimer == "" || profile.Source != profileSourceOverride || len(profile.credentials) == 0 ||
			slices.Contains(resolved.state.DisabledIDs, claimer) {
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

// readFor is the saved profile as the one of the connection that claims its id: the connection's data and labels with
// the saved keys over them, and everything a person chose as saved. The sign-in comes only where the connection says
// nothing that the saved configuration does not: see sameTarget.
func readFor(saved desiredConnectionProfile, connection types.Connection) desiredConnectionProfile {
	read := desiredConnectionProfile{
		Source: saved.Source, Configuration: saved.Configuration, CredentialsRef: "", credentials: nil, carried: false,
	}
	read.Configuration.ID = connection.ID
	read.Configuration.Data = overlaid(connection.Data, saved.Configuration.Data)
	read.Configuration.Labels = overlaid(connection.Labels, saved.Configuration.Labels)
	if len(saved.credentials) > 0 && sameTarget(saved.Configuration.Data, connection.Data) {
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

// release is the stored state with nothing saved under a former id left to stand for the connection id, for a reset that
// asks for the connection as the plugin lists it. A removal that other connections claim too stays theirs.
func (claims formerClaims) release(stored desiredConnectionState, id string) desiredConnectionState {
	stands := func(former string) bool { return claims.moved(former) && slices.Contains(claims.by[former], id) }
	released := emptyDesiredConnections()
	for _, profile := range stored.Profiles {
		former := profile.Configuration.ID
		if profile.Source == profileSourceOverride && claims.sole(former) == id {
			continue
		}
		released.Profiles = append(released.Profiles, profile)
	}
	var kept []string
	for _, disabled := range stored.DisabledIDs {
		if !stands(disabled) {
			released.DisabledIDs = append(released.DisabledIDs, disabled)
			continue
		}
		kept = append(kept, claims.by[disabled]...)
	}
	for _, other := range kept {
		if other != id && !slices.Contains(released.DisabledIDs, other) &&
			!slices.ContainsFunc(released.Profiles, func(profile desiredConnectionProfile) bool { return profile.Configuration.ID == other }) {
			released.DisabledIDs = append(released.DisabledIDs, other)
		}
	}
	return released
}
