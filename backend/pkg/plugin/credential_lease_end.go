package plugin

import (
	"context"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/credentialhost"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
)

// The lease of a recipe ends with the last binding that reads it.
//
// The lease cache keeps one lease for each recipe and each plugin that reads it (credentialhost.LeaseCache), and renews it, and the
// issuer keeps what it made alive, for as long as the entry lives. A binding does not reach the cache by itself: what a connection is
// bound to is the manager's table, and what a plugin reads is the references of the set that was attached to its connection. So the manager
// tells the cache when a plugin may have lost its last hold of a recipe, and the cache withdraws the entry of that plugin and no other.
//
// A plugin holds a recipe while
//   - the table binds it to a connection of the plugin (or cannot say: the plugin's bindings were not read, or a record of them could not
//     be, so that nothing is withdrawn on a guess), or
//   - a connection of the plugin that the host takes to be running holds a set that was attached with it: the references of that set are
//     live, and the connection keeps serving what it was started on until it ends, whatever was bound for the next start. A set that was
//     attached to a connection that has stopped is not held by anything: a plain stop revokes nothing, and the next start attaches a set
//     of its own.
//
// It is asked when a binding changed and the connection's set may still have held what it bound (a change, the removal of a connection),
// when a set that held a recipe was replaced or revoked, and when a connection stopped (ConnectionStopped): the stop is when the set of a
// connection whose binding was cleared for its next start stops holding what it was started on.

// connectionRuns says whether the host takes the plugin's connection to be running, by the account of the controller. A manager that has
// none takes nothing to run.
func (pm *pluginManager) connectionRuns(pluginID, connectionID string) bool {
	changes := pm.credentialBinds.changes
	return changes != nil && changes.ConnectionStarted(pluginID, connectionID)
}

// tableHolds says whether the table binds the credential to a connection of the plugin, or cannot say that it does not.
func (b *credentialBinds) tableHolds(pluginID string, id credentialhost.CredentialID) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	held, _ := b.holdersLocked(pluginID, id)
	return held
}

// holdersLocked says whether the table holds the credential for the plugin (it binds it, or cannot say that it does not), and which of
// the plugin's connections hold it in the set that was attached to them. Caller holds mu.
func (b *credentialBinds) holdersLocked(pluginID string, id credentialhost.CredentialID) (bool, []string) {
	if b.stored != nil {
		// A table that was not read, or that has a record that could not be, does not say that nothing is bound.
		if read, known := b.read[pluginID]; !known || len(read) != 0 {
			return true, nil
		}
	}
	for _, slots := range b.desired[pluginID] {
		for _, bound := range slots {
			if bound == id {
				return true, nil
			}
		}
	}
	var attached []string
	for connectionID, held := range b.processes[pluginID].attached {
		for _, bound := range held.slots {
			if bound == id {
				attached = append(attached, connectionID)
				break
			}
		}
	}
	return false, attached
}

// holdsCredential says whether the plugin still holds the credential (see above). It calls the controller with no lock of the
// credential holder held.
func (pm *pluginManager) holdsCredential(pluginID string, id credentialhost.CredentialID) bool {
	b := &pm.credentialBinds
	b.mu.Lock()
	bound, attached := b.holdersLocked(pluginID, id)
	b.mu.Unlock()
	if bound {
		return true
	}
	return slices.ContainsFunc(attached, func(connectionID string) bool { return pm.connectionRuns(pluginID, connectionID) })
}

// endLeases withdraws the lease of each of the recipes that the plugin held, and holds no more. A credential that is not a recipe has no
// lease, and one that the plugin still holds keeps it. The cache asks the table again with its own lock held, so that a binding that was
// made since the plugin was asked about is not withdrawn: it is the entry that a start of that binding may be waiting for.
func (pm *pluginManager) endLeases(pluginID string, ids ...credentialhost.CredentialID) {
	b := &pm.credentialBinds
	issued := b.issued
	if issued == nil {
		return
	}
	for _, id := range slices.Compact(slices.Sorted(slices.Values(ids))) {
		if !isIssuedID(id) || pm.holdsCredential(pluginID, id) {
			continue
		}
		issued.Cache().Withdraw(pluginID, id, func() bool { return b.tableHolds(pluginID, id) })
	}
}

// slotCredentials is the credentials that a set of slots is bound to.
func slotCredentials(slots map[string]credentialhost.CredentialID) []credentialhost.CredentialID {
	ids := make([]credentialhost.CredentialID, 0, len(slots))
	for _, id := range slots {
		ids = append(ids, id)
	}
	return ids
}

// landingOf is the change that puts into the table what a change of the connection's bindings made in the records (put), as the controller
// runs it under the registration of the connection (land), and what follows once it is made and the registration is let go (ended): the
// set of the connection is revoked when it no longer matches what the connection is bound to and the connection does not run
// (dropStaleSet), and the leases of what the connection was bound to before, which a change may have left unread, end. ended does nothing
// for a change that was not made.
func (pm *pluginManager) landingOf(pluginID, connectionID string, put func() error) (func(context.Context) error, func()) {
	var before []credentialhost.CredentialID
	land := func(context.Context) error {
		previous := slotCredentials(pm.credentialBinds.boundTo(pluginID, connectionID))
		if err := put(); err != nil {
			return err
		}
		before = previous
		return nil
	}
	return land, func() {
		revoked := pm.dropStaleSet(pluginID, connectionID)
		pm.endLeases(pluginID, append(before, revoked...)...)
	}
}

// dropStaleSet revokes the references of the set that was attached to a connection that does not run, when the set holds a credential that
// the connection is not bound to any more, and says which credentials the set held. A plain stop revokes nothing, so that a connection
// that is stopped and bound as it was keeps its set; but a person who cleared or changed a binding took the grant back, and what the
// stopped connection's plugin can still call through the old references would serve the credential's material (and make a lease anew)
// for a binding that is gone. The references answer as any that was revoked does. The connection's next start attaches a set of what it is
// bound to then. A set that was replaced while the connection was asked about is left alone.
func (pm *pluginManager) dropStaleSet(pluginID, connectionID string) []credentialhost.CredentialID {
	b := &pm.credentialBinds
	if b.changes == nil {
		// A manager with no controller does not know which connections run, and revokes nothing of what a client may be serving.
		return nil
	}
	b.mu.Lock()
	process := b.processes[pluginID]
	held, attached := process.attached[connectionID]
	stale := attached && b.staleLocked(pluginID, connectionID, held)
	b.mu.Unlock()
	if !stale || pm.connectionRuns(pluginID, connectionID) {
		return nil
	}
	b.mu.Lock()
	now, still := process.attached[connectionID]
	if !still || now.revision != held.revision || !b.staleLocked(pluginID, connectionID, now) {
		b.mu.Unlock()
		return nil
	}
	delete(process.attached, connectionID)
	b.mu.Unlock()
	process.credentials.RemoveLive(connectionID, held.revision)
	return slotCredentials(held.slots)
}

// staleLocked says whether a set holds a credential that the table does not bind to its slot of the connection. Caller holds mu.
func (b *credentialBinds) staleLocked(pluginID, connectionID string, held credentialAttachment) bool {
	desired := b.desired[pluginID][connectionID]
	for slot, id := range held.slots {
		if desired[slot] != id {
			return true
		}
	}
	return false
}

var _ resource.CredentialStops = (*pluginManager)(nil)

// ConnectionStopped is what the host does when a connection was stopped (resource.CredentialStops): the set that was attached to it holds
// nothing that a running connection serves. One that holds what the connection is not bound to any more, because its binding was cleared
// or changed for the next start, is revoked (dropStaleSet), and a recipe that only it held is read by no connection of the plugin now:
// its lease ends.
func (pm *pluginManager) ConnectionStopped(pluginID, connectionID string) {
	pm.endLeases(pluginID, pm.dropStaleSet(pluginID, connectionID)...)
}
