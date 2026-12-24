package plugin

import (
	"context"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/credentialhost"
)

// secretChanged tells OnBoundSecretChange of everything that is bound to the credential, or to one that is issued from it,
// after its secret was replaced or it was removed. What reads a credential is told of no name of it. A list that cannot be
// read tells nobody: the change is made, and the next use of the credential reads it.
func (s *CredentialService) secretChanged(ctx context.Context, stored *StoredCredentials, id credentialhost.CredentialID) {
	pm, ok := s.manager.(*pluginManager)
	if !ok || pm.boundSecretChanged == nil {
		return
	}
	unsaid := func(string) CredentialStatus { return "" }
	changed := []credentialhost.CredentialID{id}
	inputs, err := s.inputUses(ctx, id, unsaid)
	if err != nil {
		return
	}
	for _, use := range inputs {
		changed = append(changed, credentialhost.CredentialID(use.Recipe))
	}
	for _, each := range changed {
		uses, err := s.bindingUses(ctx, stored, each, unsaid)
		if err != nil {
			return
		}
		for _, use := range uses {
			// A built-in's connections are its datasources.
			if pm.takesBuiltinCredentials(use.Plugin) {
				pm.boundSecretChanged(use.Plugin, "", use.Connection)
			} else {
				pm.boundSecretChanged(use.Plugin, use.Connection, "")
			}
		}
	}
}
