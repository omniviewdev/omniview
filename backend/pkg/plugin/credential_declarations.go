package plugin

import (
	"slices"
	"strings"

	"github.com/omniviewdev/plugin-sdk/pkg/credential"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

// The credential types that a user may enter for a plugin, and the slots of its connections, as a form needs them (the declarations
// of the credential service). They are what the plugin's bind pinned, with the schema of each type resolved by the host from the SDK's
// canonical types and the plugin's own (credential_schema.go), which is also what a credential that is entered is checked against: a form
// built from them offers what the host takes.
//
// What a form shows of each of them, its presentation, is the owner's: the words of the SDK for a canonical type, the plugin's for the rest
// (CredentialTypeDeclaration.Origin), as the bind pinned them. A plugin that did not negotiate credential.presentation.v1 declares none,
// and its types have none of their own but for the fields that they inherit from a canonical type. The SDK holds the text to one line of
// printable UTF-8 with no angle bracket and to its limits on both ends of the wire, so that nothing is checked again here; the host does
// not rely on it for what a form must not show, which is a default or a choice of a field that is secret or multiline (fieldDeclaration).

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
		if declares, recorded := pm.declaresCredentialSources(pluginID); recorded && !declares && !pm.takesBuiltinCredentials(pluginID) {
			answer.Reason = DeclarationsNone
		}
		return answer
	}
	// A type that nothing takes, a placeholder that the plugin declares and no slot accepts, is not one that a credential can be entered of:
	// the forms offer what the host takes (credentialRegistry.offeredTo).
	registry := pm.credentialTypes()
	answer.Types = slices.DeleteFunc(enterableTypeDeclarations(pluginID, inventory), func(declared CredentialTypeDeclaration) bool {
		return !registry.offeredTo(pluginID, declared.ID)
	})
	answer.Slots = slotDeclarations(inventory)
	if len(answer.Types) == 0 && len(answer.Slots) == 0 {
		answer.Reason = DeclarationsNone
	}
	return answer
}

// issuerDeclaration is what a running plugin declares of one of its issuers.
func (pm *pluginManager) issuerDeclaration(pluginID, issuer string) (credential.IssuerDeclaration, bool) {
	b := &pm.credentialBinds
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, declared := range b.processes[pluginID].declarations.Issuers {
		if declared.ID == issuer {
			return declared, true
		}
	}
	var none credential.IssuerDeclaration
	return none, false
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
			reason := process.unservedReason(declared)
			issuers = append(issuers, CredentialIssuer{
				Plugin: pluginID, Issuer: declared.ID, Produces: declared.Produces, Serving: reason == IssuerReasonNone, Reason: reason,
				Title: declared.Title, Description: declared.Description, Category: declared.Category, Icon: declared.Icon,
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
		value, choices := formHints(field)
		parameters = append(parameters, CredentialIssuerParameter{
			Name: field.Name, Required: field.Required, Format: field.Format,
			Label: field.Label, Help: field.Help, Placeholder: field.Placeholder, Default: value, Order: field.Order, Choices: choices,
		})
	}
	return parameters
}

// declaredInputs is the inputs that an issuer declares, as the service lists them, in the order in which it declares them.
func declaredInputs(slots []credential.Slot) []CredentialIssuerInput {
	inputs := make([]CredentialIssuerInput, 0, len(slots))
	for _, slot := range slots {
		inputs = append(inputs, CredentialIssuerInput{
			Name: slot.Name, Accepts: append(make([]string, 0, len(slot.Accepts)), slot.Accepts...), Title: slot.Title, Description: slot.Description,
		})
	}
	return inputs
}

// formHints is the default of a field and its choices, as the service lists them. A field that is secret or multiline has neither: a form
// shows them in a control that such a field has not, and a default beside a secret would put a value of it on a screen. The SDK refuses to
// declare one, and the host does not rely on that. The list of choices is never nil.
func formHints(field credential.Field) (string, []CredentialChoice) {
	if field.Secret || field.Multiline {
		return "", []CredentialChoice{}
	}
	choices := make([]CredentialChoice, 0, len(field.Choices))
	for _, choice := range field.Choices {
		choices = append(choices, CredentialChoice{Value: choice.Value, Label: choice.Label})
	}
	return field.Default, choices
}

// fieldDeclaration is a field of a schema as the service tells a form of it.
func fieldDeclaration(field credential.Field) CredentialFieldDeclaration {
	value, choices := formHints(field)
	return CredentialFieldDeclaration{
		Name: field.Name, Secret: field.Secret, Required: field.Required, Format: field.Format, Multiline: field.Multiline,
		MaxBytes: maxMaterialFieldBytes, Label: field.Label, Help: field.Help, Placeholder: field.Placeholder, Group: field.Group,
		Default: value, Order: field.Order, Choices: choices,
	}
}

// typeDeclaration is a type that a user may enter, as the service tells a form of it, from the type as the host merged it
// (enterableType). The words of a type that the plugin declares are the plugin's, and those of a canonical type the SDK's, which says
// whose they are.
func typeDeclaration(pluginID string, merged credential.TypeDeclaration, declared bool) CredentialTypeDeclaration {
	origin, owner := CredentialTypeOriginCore, ""
	if declared {
		origin, owner = CredentialTypeOriginPlugin, pluginID
	}
	fields := make([]CredentialFieldDeclaration, 0, len(merged.Fields))
	for _, field := range merged.Fields {
		fields = append(fields, fieldDeclaration(field))
	}
	groups := make([]CredentialFieldGroup, 0, len(merged.Groups))
	for _, group := range merged.Groups {
		groups = append(groups, CredentialFieldGroup{Name: group.Name, Title: group.Title, Collapsed: group.Collapsed})
	}
	return CredentialTypeDeclaration{
		ID: merged.ID, Fields: fields, Origin: origin, Owner: owner, Title: merged.Title, Description: merged.Description,
		Category: merged.Category, Icon: merged.Icon, Groups: groups,
	}
}

// enterableTypeDeclarations is the types that a user may enter a credential of for a plugin that pinned these declarations, in the
// order in which the plugin declares them, then the ones that a slot or an input of an issuer accepts and the plugin does not
// declare: each once, with the effective fields and groups of its schema. A type whose schema the host does not have, which one of another
// plugin's is, is not one that a credential can be checked against, and is left out (enterableType).
func enterableTypeDeclarations(pluginID string, inventory credential.Inventory) []CredentialTypeDeclaration {
	types := make([]CredentialTypeDeclaration, 0, len(inventory.Types))
	seen := make(map[string]struct{}, len(inventory.Types))
	add := func(id string) {
		if _, dup := seen[id]; dup {
			return
		}
		seen[id] = struct{}{}
		merged, ok := enterableType(inventory, id)
		if !ok {
			return
		}
		declared := slices.ContainsFunc(inventory.Types, func(t credential.TypeDeclaration) bool { return t.ID == id })
		types = append(types, typeDeclaration(pluginID, merged, declared))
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
		slots = append(slots, CredentialSlotDeclaration{Name: slot.Name, Accepts: accepts, Title: slot.Title, Description: slot.Description})
	}
	return slots
}

// VisitConnections calls visit with each connection that the plugins list, with the keys and the sign-ins that no window
// reads (resource.Controller). The credential service reads it, and it is not a Wails method.
func (pm *pluginManager) VisitConnections(visit func(pluginID string, connection *types.Connection)) {
	if listed := pm.credentialBinds.listed; listed != nil {
		listed.VisitConnections(visit)
	}
}
