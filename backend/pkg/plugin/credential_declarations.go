package plugin

import (
	"slices"
	"strings"

	"github.com/omniviewdev/plugin-sdk/pkg/credential"
)

// The credential types that a user may enter for a plugin, and the slots of its connections, as a form needs them (the declarations
// of the credential service). They are what the plugin's bind pinned, with the schema of each type resolved by the host's copy of the
// SDK's schemas (credential_schema.go), which is also what a credential that is entered is checked against: a form built from them
// offers what the host takes.

// CredentialDeclarations says what the plugin declares of the credentials that a user enters for it and of the slots of its
// connections, from what its bind pinned. A plugin that has no bind, because it is not loaded or declares nothing, has none, and says
// why in the answer: that is not an error.
func (pm *pluginManager) CredentialDeclarations(pluginID string) CredentialDeclarations {
	answer := CredentialDeclarations{
		Plugin: pluginID, Reason: DeclarationsKnown, MaxLabelBytes: maxStoredLabelBytes,
		Types: []CredentialTypeDeclaration{}, Slots: []CredentialSlotDeclaration{},
	}
	inventory, bound := pm.pinnedCredentialDeclarations(pluginID)
	if !bound {
		// A plugin whose manifest does not declare the capability is never bound, and declares nothing. One that does has no bind
		// because it is not loaded, or its bind was lost and it is being recovered.
		answer.Reason = DeclarationsNotLoaded
		if declares, recorded := pm.declaresCredentialSources(pluginID); recorded && !declares {
			answer.Reason = DeclarationsNone
		}
		return answer
	}
	answer.Types = enterableTypeDeclarations(inventory)
	answer.Slots = slotDeclarations(inventory)
	if len(answer.Types) == 0 && len(answer.Slots) == 0 {
		answer.Reason = DeclarationsNone
	}
	return answer
}

// CredentialIssuers says what the plugins that run declare of issuers, by plugin and issuer: what each makes, and whether this host
// serves it (unservedReason). It is what the plugins' binds pinned, so that a plugin that is not running, whose declarations are not
// known, has none listed. The answer is never nil.
func (pm *pluginManager) CredentialIssuers() []CredentialIssuer {
	b := &pm.credentialBinds
	b.mu.Lock()
	issuers := make([]CredentialIssuer, 0)
	for pluginID, process := range b.processes {
		for _, declared := range process.declarations.Issuers {
			reason := unservedReason(declared)
			issuers = append(issuers, CredentialIssuer{
				Plugin: pluginID, Issuer: declared.ID, Produces: declared.Produces, Serving: reason == IssuerReasonNone, Reason: reason,
				Parameters: declaredParameters(declared.Parameters), Inputs: declaredInputs(declared.Requires),
			})
		}
	}
	b.mu.Unlock()
	slices.SortFunc(issuers, func(left, right CredentialIssuer) int {
		if c := strings.Compare(left.Plugin, right.Plugin); c != 0 {
			return c
		}
		return strings.Compare(left.Issuer, right.Issuer)
	})
	return issuers
}

// declaredParameters is the typed parameters that an issuer declares, as the service lists them, in the order in which it declares them.
func declaredParameters(fields []credential.Field) []CredentialIssuerParameter {
	parameters := make([]CredentialIssuerParameter, 0, len(fields))
	for _, field := range fields {
		parameters = append(parameters, CredentialIssuerParameter{Name: field.Name, Required: field.Required, Format: field.Format})
	}
	return parameters
}

// declaredInputs is the inputs that an issuer declares, as the service lists them, in the order in which it declares them.
func declaredInputs(slots []credential.Slot) []CredentialIssuerInput {
	inputs := make([]CredentialIssuerInput, 0, len(slots))
	for _, slot := range slots {
		inputs = append(inputs, CredentialIssuerInput{Name: slot.Name, Accepts: append(make([]string, 0, len(slot.Accepts)), slot.Accepts...)})
	}
	return inputs
}

// enterableTypeDeclarations is the types that a user may enter a credential of for a plugin that pinned these declarations, in the
// order in which the plugin declares them, then the ones that a slot or an input of an issuer accepts and the plugin does not
// declare: each once, with the effective fields of its schema. A type whose schema the host does not have, which one of another
// plugin's is, is not one that a credential can be checked against, and is left out (enterableFields).
func enterableTypeDeclarations(inventory credential.Inventory) []CredentialTypeDeclaration {
	types := make([]CredentialTypeDeclaration, 0, len(inventory.Types))
	seen := make(map[string]struct{}, len(inventory.Types))
	add := func(id string) {
		if _, dup := seen[id]; dup {
			return
		}
		seen[id] = struct{}{}
		fields, ok := enterableFields(inventory, id)
		if !ok {
			return
		}
		declared := make([]CredentialFieldDeclaration, 0, len(fields))
		for _, field := range fields {
			declared = append(declared, CredentialFieldDeclaration{
				Name: field.Name, Secret: field.Secret, Required: field.Required, Format: field.Format,
				Multiline: field.Multiline, MaxBytes: maxMaterialFieldBytes,
			})
		}
		types = append(types, CredentialTypeDeclaration{ID: id, Fields: declared})
	}
	for _, declared := range inventory.Types {
		add(declared.ID)
	}
	for _, slot := range inventory.Slots {
		for _, id := range slot.Accepts {
			add(id)
		}
	}
	for _, issuer := range inventory.Issuers {
		for _, slot := range issuer.Requires {
			for _, id := range slot.Accepts {
				add(id)
			}
		}
	}
	return types
}

// slotDeclarations is the slots that the plugin defines for its connections to be bound to a credential, in the order in which it
// declares them. The slots that an issuer takes its inputs by are not among them: a connection is not bound to those.
func slotDeclarations(inventory credential.Inventory) []CredentialSlotDeclaration {
	slots := make([]CredentialSlotDeclaration, 0, len(inventory.Slots))
	for _, slot := range inventory.Slots {
		accepts := make([]string, len(slot.Accepts))
		copy(accepts, slot.Accepts)
		slots = append(slots, CredentialSlotDeclaration{Name: slot.Name, Accepts: accepts})
	}
	return slots
}
