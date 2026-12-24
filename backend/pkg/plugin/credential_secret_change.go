package plugin

import (
	"context"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/credentialhost"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
)

// What OnBoundSecretChange is told besides the changes of bindings. What reads a credential is told of no name of it.

// secretChanged tells of everything that is bound to the credential, or to one that is issued from it, after its secret was
// replaced or it was removed.
func (s *CredentialService) secretChanged(ctx context.Context, id credentialhost.CredentialID) {
	pm := s.toldOfSecrets()
	if pm == nil {
		return
	}
	inputs, err := s.inputUses(ctx, id, noStatus)
	if err != nil {
		pm.anySecretMayHaveChanged(ctx, err)
		return
	}
	changed := []credentialhost.CredentialID{id}
	for _, use := range inputs {
		changed = append(changed, use.Recipe)
	}
	s.boundTo(ctx, pm, changed)
}

// connectionSignedIn tells of the connection of an issuer that a person signed in, and of everything that is bound to a
// credential that is issued for it.
func (s *CredentialService) connectionSignedIn(ctx context.Context, pluginID, connectionID string) {
	pm := s.toldOfSecrets()
	if pm == nil {
		return
	}
	var recipes []IssuedCredentialInfo
	if issued := s.manager.IssuedCredentials(); issued != nil {
		var err error
		if recipes, err = issued.List(ctx); err != nil {
			pm.anySecretMayHaveChanged(ctx, err)
			return
		}
	}
	pm.secretBoundAt(pluginID, connectionID)
	var changed []credentialhost.CredentialID
	for _, recipe := range recipes {
		if recipe.IssuerPlugin == pluginID && recipe.Candidate == connectionID {
			changed = append(changed, recipe.ID)
		}
	}
	s.boundTo(ctx, pm, changed)
}

// secretStoreErased tells that every secret may be another, or gone.
func (s *CredentialService) secretStoreErased() {
	if pm := s.toldOfSecrets(); pm != nil {
		pm.boundSecretChanged("", "", "")
	}
}

// toldOfSecrets is the manager whose OnBoundSecretChange was asked to be told, and nil when none was.
func (s *CredentialService) toldOfSecrets() *pluginManager {
	if pm, ok := s.manager.(*pluginManager); ok && pm.boundSecretChanged != nil {
		return pm
	}
	return nil
}

func (s *CredentialService) boundTo(ctx context.Context, pm *pluginManager, ids []credentialhost.CredentialID) {
	stored := s.manager.StoredCredentials()
	for _, id := range ids {
		uses, err := s.bindingUses(ctx, stored, id, noStatus)
		if err != nil {
			pm.anySecretMayHaveChanged(ctx, err)
			return
		}
		for _, use := range uses {
			pm.secretBoundAt(use.Plugin, use.Connection)
		}
	}
}

func noStatus(string) CredentialStatus { return "" }

// secretBoundAt tells of one place that a secret is bound to. A built-in's connections are its datasources.
func (pm *pluginManager) secretBoundAt(pluginID, connectionID string) {
	if pm.takesBuiltinCredentials(pluginID) {
		pm.boundSecretChanged(pluginID, "", connectionID)
		return
	}
	pm.boundSecretChanged(pluginID, connectionID, "")
}

// anySecretMayHaveChanged tells that everything may have changed, for what a change is bound to cannot be listed.
func (pm *pluginManager) anySecretMayHaveChanged(ctx context.Context, err error) {
	pm.logger.Errorw(ctx, "what is bound to a changed credential could not be listed, so everything that was read is dropped",
		"errorClass", telemetryutil.ErrorClass(err))
	pm.boundSecretChanged("", "", "")
}
