package plugin

import (
	"context"
	"slices"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/credentialhost"
)

// What the host knows of the credentials as a whole, which a page that is not one plugin's reads: the types that a credential can be
// entered of (ListCredentialTypes) and what uses a credential (ListCredentialUses). A credential is the host's, so neither names a plugin.

// CredentialUseKind says how a plugin uses a credential.
type CredentialUseKind string

const (
	// CredentialUseBinding: a slot of a connection of the plugin is bound to the credential.
	CredentialUseBinding CredentialUseKind = "binding"
	// CredentialUseInput: a recipe that the plugin issues reads the credential for one of the inputs of its issuer.
	CredentialUseInput CredentialUseKind = "input"
)

// CredentialUse is one place that a credential is used by a plugin, which that plugin was allowed by a person to read. There is no material in
// it.
type CredentialUse struct {
	Kind CredentialUseKind `json:"kind"`
	// Plugin is the plugin that reads the credential: the one whose connection is bound to it, or whose issuer reads it for a recipe.
	Plugin string `json:"plugin"`
	// Connection is the connection that is bound to the credential, and is empty for an input.
	Connection string `json:"connection"`
	// Slot is the slot of the binding, or the name of the input.
	Slot string `json:"slot"`
	// Recipe is the recipe that reads the credential, and is empty for a binding.
	Recipe credentialhost.CredentialID `json:"recipe"`
	// Status is "needs-attention" while a target rejected the credential for the plugin, until its material is replaced or the use is bound
	// again, and "ready" otherwise.
	Status CredentialStatus `json:"status"`
}

// ListCredentialTypes says what a credential can be entered of now, with the fields of each type, in the order of the types' IDs: the types
// that the plugins that run declare and take, whichever plugin declares each (CreateCredentialRequest names one). A type that a plugin
// declares and no slot takes is not listed, and neither is one whose declarer does not run. A host with none running has an empty list.
func (s *CredentialService) ListCredentialTypes() []CredentialTypeDeclaration {
	stored := s.manager.StoredCredentials()
	if stored == nil {
		return []CredentialTypeDeclaration{}
	}
	return stored.types().typeDeclarations()
}

// ListCredentialUses lists where the credential is used, which plugins read it and through what: the bindings of connections that name it,
// by plugin, connection and slot, and the recipes whose issuer reads it for an input, by the issuer's plugin and the name of the input. It is
// what a person is shown before the credential is deleted or its material replaced. A credential that nothing uses has an empty list, and so
// has one that is not there: a binding that names a credential that is gone is dangling, which ListCredentialBindings says.
func (s *CredentialService) ListCredentialUses(ctx context.Context, credentialID string) ([]CredentialUse, error) {
	stored, err := s.stored()
	if err != nil {
		return nil, err
	}
	uses, err := s.usesOf(ctx, stored, credentialhost.CredentialID(credentialID))
	s.refreshStatus(ctx)
	if err != nil {
		return nil, s.failure(err)
	}
	return uses, nil
}

// usesOf is the uses of the credential, or none when the host holds no such credential.
func (s *CredentialService) usesOf(ctx context.Context, stored *StoredCredentials, id credentialhost.CredentialID) ([]CredentialUse, error) {
	held, err := s.credentialsByID(ctx)
	if err != nil {
		return nil, err
	}
	if _, there := held[id]; !there {
		return []CredentialUse{}, nil
	}
	status := func(pluginID string) CredentialStatus {
		if stored.Rejected(pluginID, id) {
			return CredentialNeedsAttention
		}
		return CredentialReady
	}
	uses, err := s.bindingUses(ctx, stored, id, status)
	if err != nil {
		return nil, err
	}
	inputs, err := s.inputUses(ctx, id, status)
	if err != nil {
		return nil, err
	}
	return append(uses, inputs...), nil
}

// bindingUses is the bindings that name the credential, by the plugin and the connection that has each, in the order of the plugins' IDs.
func (s *CredentialService) bindingUses(
	ctx context.Context, stored *StoredCredentials, id credentialhost.CredentialID, status func(string) CredentialStatus,
) ([]CredentialUse, error) {
	uses := []CredentialUse{}
	for _, pluginID := range s.pluginsToAsk(stored) {
		bindings, err := s.manager.CredentialBindings(ctx, pluginID, "")
		if err != nil {
			return nil, err
		}
		for _, binding := range bindings {
			if !binding.Damaged && binding.Credential == id {
				uses = append(uses, CredentialUse{
					Kind: CredentialUseBinding, Plugin: pluginID, Connection: binding.Connection, Slot: binding.Slot, Recipe: "", Status: status(pluginID),
				})
			}
		}
	}
	return uses, nil
}

// inputUses is the recipes whose issuer reads the credential for an input, by the recipe and the name of the input.
func (s *CredentialService) inputUses(ctx context.Context, id credentialhost.CredentialID, status func(string) CredentialStatus) ([]CredentialUse, error) {
	issued := s.manager.IssuedCredentials()
	if issued == nil {
		return nil, nil
	}
	recipes, err := issued.List(ctx)
	if err != nil {
		return nil, err
	}
	var uses []CredentialUse
	for _, recipe := range recipes {
		names := make([]string, 0, len(recipe.Inputs))
		for name, input := range recipe.Inputs {
			if input == id {
				names = append(names, name)
			}
		}
		slices.Sort(names)
		for _, name := range names {
			uses = append(uses, CredentialUse{
				Kind: CredentialUseInput, Plugin: recipe.IssuerPlugin, Connection: "", Slot: name, Recipe: recipe.ID, Status: status(recipe.IssuerPlugin),
			})
		}
	}
	return uses, nil
}

// pluginsToAsk is the plugins whose bindings can name a credential, by ID: the ones that are installed and the ones that run with credential
// support.
func (s *CredentialService) pluginsToAsk(stored *StoredCredentials) []string {
	ids := stored.types().plugins()
	for _, info := range s.manager.ListPlugins() {
		ids = append(ids, info.ID)
	}
	slices.Sort(ids)
	return slices.Compact(ids)
}

// typeDeclarations is the types that a credential can be entered of now, with the fields of each, in the order of their IDs: what the running
// plugins declare and take (enterable), whichever plugin declares each.
func (r credentialRegistry) typeDeclarations() []CredentialTypeDeclaration {
	types := []CredentialTypeDeclaration{}
	seen := make(map[string]struct{})
	for _, pluginID := range r.plugins() {
		for _, declared := range enterableTypeDeclarations(pluginID, r.inventories[pluginID]) {
			if _, dup := seen[declared.ID]; dup {
				continue
			}
			seen[declared.ID] = struct{}{}
			if _, enterable := r.enterable(declared.ID); enterable {
				types = append(types, declared)
			}
		}
	}
	slices.SortFunc(types, func(a, b CredentialTypeDeclaration) int { return strings.Compare(a.ID, b.ID) })
	return types
}
