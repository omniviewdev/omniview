package plugin

import (
	"context"
	"errors"
	"maps"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/credentialhost"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	"github.com/omniviewdev/plugin-sdk/pkg/credential"
)

// The credential sources of a connection are attached to its plugin, and acknowledged by it, before the connection is
// started: the resource controller calls AttachCredentialSources between the checks of a start and the call that starts
// the connection, for a plugin that holds sources (HoldsCredentialSources) and a connection that it lists or that the host
// holds or binds sources for, and calls RevokeCredentialSources before a profile change becomes visible to the plugin.
// Before it asks for an attach that would replace the sources a running client holds it asks what the attach would do
// (CredentialSourcesAttachment) and stops that client first. Everything a source is lives in the credential registry of
// the plugin's bind (package credentialhost); this file only sequences it with the SDK's client of that bind. Nothing a
// plugin says reaches an error, a log or an event: an attach ends in a class and in nothing else
// (resource.CredentialRefusalError).

// maxCredentialSources is how many sources one attach carries at most. It is the SDK's own limit, which the host cannot
// import: the SDK refuses a set of more, and the host must not revoke a connection's previous set to find that out.
const maxCredentialSources = 32

// credentialAttachment is what the host attached to a connection and the plugin acknowledged: the slots, each bound to a
// credential, the lifecycle epoch of the connection that they were attached under, the revision of the set and the generation of the
// host's bindings that it was made from (credentialBinds.generation), and the target that the set's source reported first for each
// slot (held), which is what a use of the set is held to after a person's change of the connection's bindings has ended it
// (credentialBinds.holdsTarget). held is a map that is made with the attachment and written under credentialBinds.mu.
type credentialAttachment struct {
	epoch      uint64
	slots      map[string]credentialhost.CredentialID
	revision   uint64
	generation uint64
	held       bindingPins
}

// current reports whether the attachment is the set that a start under epoch, bound as desired, would attach: attached under that
// epoch to those credentials, and with no change that a person made to the connection's bindings since (approved is the generation of
// the last one, credentialBinds.approvedAt). A change that binds the credential it already bound, to approve the server that the
// connection points at now, leaves the slots as they were and still ends the set: the next start attaches another. It is only asked of
// a connection that has an attachment.
func (a credentialAttachment) current(epoch uint64, desired map[string]credentialhost.CredentialID, approved uint64) bool {
	return a.epoch == epoch && maps.Equal(a.slots, desired) && approved <= a.generation
}

var _ resource.CredentialSources = (*pluginManager)(nil)

// configureCredentialSources gives the resource controller the manager's credential hook, as configureConnectionSharing
// gives it the manager's retirement of shared routes. It is installed before any plugin is loaded, and a controller with
// no such hook (a test's fake) is left alone. The manager keeps what the controller can do for a change of a binding too: it is
// ordered with the starts of its connection by the controller's registration of them, and a restart that the change asks for is a
// start of the connection that the controller makes only if the connection still runs (credential_binding.go).
func (pm *pluginManager) configureCredentialSources(resources resource.Controller) {
	if source, ok := resources.(interface {
		SetCredentialSources(resource.CredentialSources)
	}); ok {
		source.SetCredentialSources(pm)
	}
	if changes, ok := resources.(connectionCredentialChanges); ok {
		pm.credentialBinds.changes = changes
	}
	if resources != nil {
		pm.credentialBinds.listed = resources
	}
}

// declaredCredentialSlots is the names of the slots a plugin declared, as the bind pinned them.
func declaredCredentialSlots(inventory credential.Inventory) map[string]struct{} {
	slots := make(map[string]struct{}, len(inventory.Slots))
	for _, slot := range inventory.Slots {
		slots[slot.Name] = struct{}{}
	}
	return slots
}

// HoldsCredentialSources reports whether the connections of the plugin are attached credential sources. A bind in the holder
// decides when the plugin has one: the plugin is attached its sources when it declares a slot for a source to take. That
// holds before the manager has stored the record of the plugin, which it does when the load is done, after the controllers
// have started the plugin, and a start can be issued from there. A plugin that has no bind is held to its sources when its
// installed manifest declares the capability, which is also what decides whether a process of it is bound (bindCredential):
// one whose bind was lost, or has not been made again, is not started without its sources, and the attach refuses the start
// (AttachCredentialSources). It is all that a start of any other plugin asks of this file: a plugin whose record says that
// its manifest does not declare the capability has no bind to look for, the record carrying the manifest that decided the
// bind, so it is one read of its record, which calls nothing and allocates nothing.
func (pm *pluginManager) HoldsCredentialSources(pluginID string) bool {
	declares, recorded := pm.declaresCredentialSources(pluginID)
	if recorded && !declares {
		return false
	}
	pm.credentialBinds.mu.Lock()
	process, bound := pm.credentialBinds.processes[pluginID]
	pm.credentialBinds.mu.Unlock()
	if bound {
		return len(process.slots) != 0
	}
	return declares
}

// declaresCredentialSources answers whether the installed manifest of the plugin, as the manager loaded it, declares the
// credential capability, and whether the manager holds a record of the plugin to say so. It holds none while a load is
// finishing: the old record is removed before the backend is started and the new one is stored after the controllers have
// started the plugin.
func (pm *pluginManager) declaresCredentialSources(pluginID string) (bool, bool) {
	pm.recordsMu.RLock()
	defer pm.recordsMu.RUnlock()
	record := pm.records[pluginID]
	if record == nil {
		return false, false
	}
	return declaresCredential(record.Metadata), true
}

// attachWithoutBind is the answer of an attach for a plugin that has no bind. A plugin that does not declare the capability
// is attached nothing, and its start is as it was. One that declares it has lost its bind, or has not been bound again: its
// start is refused, and the provider is not asked.
func (pm *pluginManager) attachWithoutBind(pluginID string) error {
	if declares, _ := pm.declaresCredentialSources(pluginID); declares {
		return resource.ErrCredentialRequired
	}
	return nil
}

// AttachCredentialSources makes the credential sources of the connection current, and acknowledged by its plugin, before
// the connection is started. It returns nil at once for a plugin that does not declare the capability, or declares no slot:
// nothing is attached and the start is as it was. A plugin that declares it and has no bind fails the start
// (resource.ErrCredentialRequired): nothing can be attached to it, and the start must not reach the provider without.
//
// What is attached is what the connection is bound to (credentialBinds.desired, which the binding API of credential_binding.go
// writes): nothing for a connection that has no binding, which is every connection until one is made, so that the plugin is
// attached the empty set, its SourceFor answers that a credential is required, and the start of a connection that needs one fails
// through its own unauthorized path. With the host's credential records wired, the plugin's bindings were read before the start was
// registered (LoadCredentialBindings), and this makes no call to the records, which the registration must not wait for: a connection
// whose bindings the host does not know (the plugin's were not read, or its record cannot be read) is refused here too, whatever
// asked, so that no start is attached the empty set because the host could not find out what its connection is bound to. The one
// exception is a connection whose start was decided from the clear index of a store that could not be opened with its key, which lists
// no record of bindings for it (credentialBinds.provisional): it is attached the empty set, as an unbound connection is. The set is
// checked against the declarations the bind pinned before the registry is touched, so that a set the SDK would refuse never revokes
// the previous set or spends a revision. That the credentials which a connection is bound to are still the plugin's, and of the
// types that their slots take, was checked against the records at the start's own load of its bindings, at every start, the start of a
// running connection whose set is current included.
//
// A set that was attached under the epoch of this start, bound to the same credentials, is current and is left alone: a
// replacement ends the sources of a client that is running, and a start of a running connection (the agents' relay makes
// one for every call it makes) must not do that. The epoch moves when the connection is stopped or its profile is
// retired, so that the first start after either attaches a set of fresh references under a greater revision; the
// previous set is revoked in the registry before the new one is minted, and replaced in the plugin when it is
// acknowledged. A plain stop revokes nothing. The caller that asks for a replacement of sources a client of the connection
// holds has stopped that client before (CredentialSourcesAttachment): the SDK does not redirect a running client to a new
// set, it ends its sources.
//
// The attach is Prepare, AttachSources and Commit, and every other end of it is Abandon: a refusal, a context that ended,
// a deadline, a transport error and a reply that never came all leave the references revoked and the revision spent
// (the plugin may have applied the set), and fail the start. The next start prepares a greater revision, which the
// plugin takes over the one it may hold. At most one attach is in flight for a connection: the controller calls this
// under the registration of its start, which no other start or stop of the connection and no profile transaction of the
// plugin overlaps, and for any other caller the registry refuses a second prepare (credentialhost.ErrPrepareInFlight).
//
// A failed attach is a failed start and nothing more, whatever the class of the failure. The SDK answers that the caller
// is not authenticated when either side of the bind is gone, and it answers so for a plugin that closed its side, for a
// process that died and for a bind the host itself retired (a crash, a stop, a reload) alike: the host cannot tell them
// apart by the class, and each of them is dealt with where it is found, so the attach neither retires the plugin, nor
// closes the registry, nor calls off a recovery. A bind that is lost while its process lives is found by the host itself
// (watchCredential), which recovers the plugin as one that crashed. Until the recovery has replaced the process the plugin
// has no bind, and the start of a connection of it is refused here, before its provider is asked: a plugin that declares
// the capability is not started without its sources, whether or not it has a bind at the moment.
func (pm *pluginManager) AttachCredentialSources(ctx context.Context, pluginID, connectionID string, epoch uint64) error {
	b := &pm.credentialBinds
	// What the host refused of the connection before this start is not what this start meets (credential_pin.go).
	b.forgetTargetRefusal(pluginID, connectionID)
	b.forgetUnusable(pluginID, connectionID)
	b.mu.Lock()
	process, bound := b.processes[pluginID]
	if !bound {
		b.mu.Unlock()
		return pm.attachWithoutBind(pluginID)
	}
	if len(process.slots) == 0 {
		b.mu.Unlock()
		return nil
	}
	known := b.stored == nil || b.attachableLocked(pluginID, connectionID)
	desired := maps.Clone(b.desired[pluginID][connectionID])
	held, attached := process.attached[connectionID]
	generation, approved := b.generation, b.approvedAt[pluginID][connectionID]
	b.mu.Unlock()

	if !known || !credentialSetValid(process.slots, desired) {
		return resource.ErrCredentialRequired
	}
	if attached && held.current(epoch, desired, approved) {
		return nil
	}
	return pm.attachCredentialSet(ctx, pluginID, process, connectionID, epoch, desired, generation)
}

// CredentialSourcesAttachment says what AttachCredentialSources would do for the connection under epoch, and does nothing:
// one read of the holder under its mutex, no call to a plugin or to the controller. A start asks it before it asks for the
// attach, to stop a client that the attach would end the sources of.
//
//   - CredentialAttachmentCurrent: a set that binds a credential is on record, attached under this epoch to what the
//     connection is bound to now. The attach leaves it alone and the plugin is taken to hold it.
//   - CredentialAttachmentReplaced: the attach sends the plugin a set that binds a credential, or a set in place of one that
//     did, which ends the sources of a client of the connection that is running.
//   - CredentialAttachmentNone: every other case. The attach sends the empty set where the host holds none or an empty one,
//     or is refused, or has no bind to be made to, and no client that runs holds anything of it.
//
// A plugin with nothing bound is always in the last case, whatever its epochs do.
func (pm *pluginManager) CredentialSourcesAttachment(
	pluginID, connectionID string, epoch uint64,
) resource.CredentialAttachment {
	pm.credentialBinds.mu.Lock()
	defer pm.credentialBinds.mu.Unlock()
	process, bound := pm.credentialBinds.processes[pluginID]
	if !bound || len(process.slots) == 0 {
		return resource.CredentialAttachmentNone
	}
	desired := pm.credentialBinds.desired[pluginID][connectionID]
	held, attached := process.attached[connectionID]
	switch {
	case !credentialSetValid(process.slots, desired):
		return resource.CredentialAttachmentNone
	case attached && held.current(epoch, desired, pm.credentialBinds.approvedAt[pluginID][connectionID]):
		if len(desired) == 0 {
			return resource.CredentialAttachmentNone
		}
		return resource.CredentialAttachmentCurrent
	case len(desired) == 0 && (!attached || len(held.slots) == 0):
		return resource.CredentialAttachmentNone
	default:
		return resource.CredentialAttachmentReplaced
	}
}

// credentialSetValid reports whether the SDK takes desired for a plugin that declared slots: bound to declared slots
// only, and no more of them than one attach carries. (A slot is named once in a map, and the registry mints each
// reference once, which is what the SDK requires of the names and the references of a set.)
func credentialSetValid(slots map[string]struct{}, desired map[string]credentialhost.CredentialID) bool {
	if len(desired) > maxCredentialSources {
		return false
	}
	for slot := range desired {
		if _, declared := slots[slot]; !declared {
			return false
		}
	}
	return true
}

func (pm *pluginManager) attachCredentialSet(
	ctx context.Context, pluginID string, process credentialProcess, connectionID string, epoch uint64,
	desired map[string]credentialhost.CredentialID, generation uint64,
) error {
	// Preparing a set revokes the connection's previous one, whatever becomes of the attach: from here the host holds no
	// set of it that it could call current, and a recipe that only that set held is read by no connection of the plugin once this
	// attach is done, whatever it comes to: its lease ends.
	pm.credentialBinds.mu.Lock()
	replaced := process.attached[connectionID]
	delete(process.attached, connectionID)
	pm.credentialBinds.mu.Unlock()
	defer func() { pm.endLeases(pluginID, slotCredentials(replaced.slots)...) }()

	set, err := process.credentials.Prepare(connectionID, desired)
	if err != nil {
		if errors.Is(err, credentialhost.ErrConnectionLimit) {
			return resource.ErrCredentialDenied
		}
		return resource.ErrCredentialRequired
	}
	acknowledged := false
	defer func() {
		if !acknowledged {
			process.credentials.Abandon(set)
		}
	}()
	attachCtx, cancel := context.WithTimeout(ctx, pm.credentialBinds.bindTimeout())
	defer cancel()
	if err = process.client.AttachSources(attachCtx, connectionID, set.Revision(), set.Sources()); err != nil {
		return credentialAttachRefusal(err)
	}
	if err = process.credentials.Commit(set); err != nil {
		return resource.ErrCredentialRequired
	}
	acknowledged = true
	pm.credentialBinds.mu.Lock()
	process.attached[connectionID] = credentialAttachment{
		epoch: epoch, slots: desired, revision: set.Revision(), generation: generation, held: make(bindingPins),
	}
	pm.credentialBinds.mu.Unlock()
	return nil
}

// credentialAttachRefusal is the class of an attach the SDK's client failed with err: the host's refusal to bind the
// connection (the plugin answered permission denied) or, for every other end of the attach, that the connection has no
// credential the host could give it. Only the class of err is read, never its text, and nothing else is done about the
// failure: the plugin, its bind and the registry of the bind are left as they were.
func credentialAttachRefusal(err error) error {
	if attachClass(err) == codes.PermissionDenied {
		return resource.ErrCredentialDenied
	}
	return resource.ErrCredentialRequired
}

// attachClass is the gRPC class of an answer of the SDK's client, read from the status the answer carries and never from
// its text: the SDK has already reduced what a plugin said to a class, and the host does not rely on that. An answer that
// carries none is unknown.
func attachClass(err error) codes.Code {
	var carrier interface{ GRPCStatus() *status.Status }
	if errors.As(err, &carrier) {
		if answer := carrier.GRPCStatus(); answer != nil {
			return answer.Code()
		}
	}
	return codes.Unknown
}

// RevokeCredentialSources revokes in the registry every reference of the connections' sources, and forgets that they
// were attached, so that the next start of each attaches a new set under a greater revision. The resource controller
// calls it before the plugin sees what retires the connections, under its profile lock: it calls nothing but the
// registry, the lease cache and the controller's record of what runs, and waits for nothing. A recipe that only the sets it revokes
// held is read by no connection of the plugin any more: its lease ends.
func (pm *pluginManager) RevokeCredentialSources(pluginID string, connectionIDs []string) {
	var revoked []credentialhost.CredentialID
	pm.credentialBinds.mu.Lock()
	process, bound := pm.credentialBinds.processes[pluginID]
	if bound {
		for _, id := range connectionIDs {
			revoked = append(revoked, slotCredentials(process.attached[id].slots)...)
			delete(process.attached, id)
		}
	}
	pm.credentialBinds.mu.Unlock()
	if !bound {
		return
	}
	for _, id := range connectionIDs {
		process.credentials.Remove(id)
	}
	pm.endLeases(pluginID, revoked...)
}
