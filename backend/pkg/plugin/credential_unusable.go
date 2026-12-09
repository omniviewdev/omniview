package plugin

import (
	"errors"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/credentialhost"
)

// A credential that cannot be served. A plugin that is refused a credential at a use of it is told that one is required, or that access is
// to be granted, which is all that the SDK lets a host say to it, and it fails its start as unauthorized: "Needs sign-in", with a button to
// sign in, for a connection whose cause is a credential that no sign-in to the connection ends. The host knows better, so it notes the
// refusal, as it notes a refusal of the target (credential_pin.go), and the controller tells the start that the plugin failed as
// apperror.CodeCredentialUnusable (resource.CredentialRefusals), which sends the person to the credential.
//
// What is noted is a failure of the lease source that is neither the context's nor one that ends by itself: an issuer that refused for good
// (credentialhost.ErrPermanent: the input of its operation is gone or was rejected, or what it made does not conform), one that needs a
// sign-in or access of its own (ErrSignInRequired, ErrAccessRequired: the keychain that holds a stored credential, when it is locked, says
// the first), and a credential that is not configured under the id that the connection is bound to (ErrNotConfigured). An issuer that is not
// answering now (ErrUnavailable) is tried again by the host, and is told as the plugin tells it.

// unusableLeaseFailure says whether err is a failure of a lease source that is a credential that cannot be served as it is.
func unusableLeaseFailure(err error) bool {
	return errors.Is(err, credentialhost.ErrSignInRequired) || errors.Is(err, credentialhost.ErrAccessRequired) ||
		errors.Is(err, credentialhost.ErrNotConfigured) || errors.Is(err, credentialhost.ErrPermanent)
}

// noteUnusable notes that the use could not be served, for the start of the connection that it fails to say so. A use of no set that is
// attached now (a call that began under a set that a new attach replaced, or through the bind of a process that was replaced) is no
// refusal of the start that is running, and is not noted (attachedSetLocked).
func (b *credentialBinds) noteUnusable(who credentialhost.Requester) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.attachedSetLocked(who) == nil {
		return
	}
	if b.unusable == nil {
		b.unusable = make(map[string]map[string]struct{})
	}
	if b.unusable[who.Plugin] == nil {
		b.unusable[who.Plugin] = make(map[string]struct{})
	}
	b.unusable[who.Plugin][who.Connection] = struct{}{}
}

// forgetUnusable forgets what was noted for the connection, because a start of it begins and what could not be served before it is not
// what that start meets.
func (b *credentialBinds) forgetUnusable(pluginID, connectionID string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.unusable[pluginID], connectionID)
}

// TakeUnusableCredential says whether a credential of the connection could not be served, since the attach of the start that is ending, for
// a reason that no start of the plugin ends, and forgets it (resource.CredentialRefusals). The controller asks it of a start that the
// plugin failed as unauthorized or forbidden. It reads the host's own table, and makes no call to the plugin or to the controller.
func (pm *pluginManager) TakeUnusableCredential(pluginID, connectionID string) bool {
	b := &pm.credentialBinds
	b.mu.Lock()
	defer b.mu.Unlock()
	_, noted := b.unusable[pluginID][connectionID]
	delete(b.unusable[pluginID], connectionID)
	return noted
}
