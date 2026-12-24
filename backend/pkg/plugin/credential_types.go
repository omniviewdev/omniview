package plugin

import (
	"slices"
	"strings"

	"github.com/omniviewdev/plugin-sdk/pkg/credential"
)

// The registry of the credential types that the host knows now. A credential is the host's and not a plugin's, so the type is the
// contract between whoever enters a credential and whoever reads it, and the host answers what a type is from what the plugins that run
// declared, and from nothing it keeps of its own: the registry is computed at each call from the declarations that the binds of the
// running plugins pinned (credentialProcess.declarations), so that it is never stale and needs no lock of its own.
//
//	schema   the fields of the type, as its owner declares them (the fields of its base, a canonical type or one of the owner's own, under
//	         its own: enterableFields). A canonical type (core.*) is no plugin's: any plugin that takes it gives the same schema, because the
//	         schema is the SDK's. A type that a plugin declares (the plugin's ID, a dot, a name, a version) is the owner's, and the schema is the
//	         one that the owner pinned: while the owner does not run, the host does not know it.
//	taker    a slot of a running plugin, or an input of one of its issuers, that accepts the type. A type that a plugin declares and nothing
//	         accepts, a placeholder, has none: a credential of it would be read by nobody.
//
// A credential can be entered of a type when the host knows its schema and a running plugin takes it. That is all it takes: whether
// a plugin may read a credential of the type is the person's grant (credential_grant.go), and which slot it is read through is its
// binding's (credential_binding.go).

// credentialTaker is a place that takes a credential type: a slot of a plugin, or an input of one of its issuers (Issuer says which).
type credentialTaker struct {
	Plugin string
	// Slot is the name of the slot, or of the issuer's input.
	Slot string
	// Issuer is the issuer that the input is of, and is empty for a slot.
	Issuer string
}

// credentialRegistry is the declarations of the plugins that run, by plugin, as the binds of their current processes pinned them.
type credentialRegistry struct {
	inventories map[string]credential.Inventory
}

// credentialTypes is the registry as it stands now.
func (pm *pluginManager) credentialTypes() credentialRegistry {
	b := &pm.credentialBinds
	b.mu.Lock()
	defer b.mu.Unlock()
	inventories := make(map[string]credential.Inventory, len(b.processes))
	for id, process := range b.processes {
		inventories[id] = process.declarations
	}
	return credentialRegistry{inventories: inventories}
}

// plugins is the plugins that run with credential declarations, in order of their IDs.
func (r credentialRegistry) plugins() []string {
	ids := make([]string, 0, len(r.inventories))
	for id := range r.inventories {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}

// declarerOf says which plugin declares the type, and whether a plugin does: a canonical type is no plugin's, and a declared one is
// named for its owner, the whole of the plugin's ID before the last dot (the SDK refuses a type whose namespace is not its owner's).
func declarerOf(typeID string) (string, bool) {
	if strings.HasPrefix(typeID, "core.") {
		return "", false
	}
	dot := strings.LastIndexByte(typeID, '.')
	if dot <= 0 {
		return "", false
	}
	return typeID[:dot], true
}

// fields returns the effective fields of the type, which the caller owns, and says whether the host has its schema now: the type is a
// canonical one that a running plugin takes, or one that a running plugin declares.
func (r credentialRegistry) fields(typeID string) ([]credential.Field, bool) {
	if owner, declared := declarerOf(typeID); declared {
		inventory, runs := r.inventories[owner]
		if !runs {
			return nil, false
		}
		return enterableFields(inventory, typeID)
	}
	for _, id := range r.plugins() {
		if fields, known := enterableFields(r.inventories[id], typeID); known {
			return fields, true
		}
	}
	return nil, false
}

// takers is the places that take the type, in order of the plugins and as each declares them: its slots, then the inputs of its issuers.
func (r credentialRegistry) takers(typeID string) []credentialTaker {
	var takers []credentialTaker
	for _, id := range r.plugins() {
		inventory := r.inventories[id]
		for _, slot := range inventory.Slots {
			if slices.Contains(slot.Accepts, typeID) {
				takers = append(takers, credentialTaker{Plugin: id, Slot: slot.Name, Issuer: ""})
			}
		}
		for _, issuer := range inventory.Issuers {
			for _, input := range issuer.Requires {
				if slices.Contains(input.Accepts, typeID) {
					takers = append(takers, credentialTaker{Plugin: id, Slot: input.Name, Issuer: issuer.ID})
				}
			}
		}
	}
	return takers
}

// takes says whether a slot of the plugin, or an input of one of its issuers, takes the type.
func (r credentialRegistry) takes(pluginID, typeID string) bool {
	inventory, runs := r.inventories[pluginID]
	if !runs {
		return false
	}
	return slotsAccept(inventory, typeID) || slices.ContainsFunc(inventory.Issuers, func(issuer credential.IssuerDeclaration) bool {
		return slices.ContainsFunc(issuer.Requires, func(input credential.Slot) bool { return slices.Contains(input.Accepts, typeID) })
	})
}

// enterable returns the effective fields of the type when a credential of it can be entered now: the host knows its schema and a running
// plugin takes it. It says no for a type that a plugin declares and nothing takes, and for one whose owner does not run.
func (r credentialRegistry) enterable(typeID string) ([]credential.Field, bool) {
	fields, known := r.fields(typeID)
	if !known || len(r.takers(typeID)) == 0 {
		return nil, false
	}
	return fields, true
}

// offeredTo says whether the forms of the plugin offer the type: a credential of it can be entered now (enterable) and the plugin takes it.
// It is what the per-plugin calls of the credential service stand on, which show the part of the host's credentials that a plugin's own forms
// are for.
func (r credentialRegistry) offeredTo(pluginID, typeID string) bool {
	if !r.takes(pluginID, typeID) {
		return false
	}
	_, enterable := r.enterable(typeID)
	return enterable
}

// shownTo says whether the page of the plugin lists a credential of the type: a slot of the plugin or an input of one of its issuers takes it,
// or the plugin declares it, which is what a plugin that does not run is shown of the credentials that carry its types. It is what the
// per-plugin calls of the credential service list and reach credentials by, until they are the host's.
func (r credentialRegistry) shownTo(pluginID, typeID string) bool {
	if r.takes(pluginID, typeID) {
		return true
	}
	declarer, declared := declarerOf(typeID)
	return declared && declarer == pluginID
}
